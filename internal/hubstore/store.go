package hubstore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	tempPrefix                 = ".tmp-"
	defaultHeartbeatFlushEvery = 10 * time.Minute
)

// Store owns the persisted and in-memory state of all nodes in a Hub.
type Store struct {
	mu                  sync.Mutex
	hubID               string
	host                Host
	nodesDir            string
	nodes               map[string]NodeSnapshot
	lastPersisted       map[string]time.Time
	dirtyDisk           map[string]bool
	heartbeatFlushEvery time.Duration
	now                 func() time.Time
	subs                map[chan StreamUpdate]struct{}
}

// Open initializes the Hub store and restores every saved node file from <dataDir>/hub/nodes/*.json.
// Any leftover temp file is removed; any corrupted node JSON file fails startup.
func Open(dataDir, hubID string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("dataDir is required")
	}
	if hubID != "" {
		if err := ValidateID(hubID); err != nil {
			return nil, fmt.Errorf("invalid hubId: %w", err)
		}
	}
	nodesDir := filepath.Join(dataDir, "hub", "nodes")
	if err := os.MkdirAll(nodesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create hub nodes directory: %w", err)
	}
	entries, err := os.ReadDir(nodesDir)
	if err != nil {
		return nil, fmt.Errorf("read hub nodes directory: %w", err)
	}
	nodes := make(map[string]NodeSnapshot)
	for _, entry := range entries {
		name := entry.Name()
		fullPath := filepath.Join(nodesDir, name)
		if strings.HasPrefix(name, tempPrefix) {
			_ = os.Remove(fullPath)
			continue
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		expectedID := strings.TrimSuffix(name, ".json")
		snap, err := readNodeFile(fullPath, expectedID)
		if err != nil {
			return nil, fmt.Errorf("restore node file %s: %w", name, err)
		}
		nodes[snap.NodeID] = snap
	}
	lastPersisted := make(map[string]time.Time, len(nodes))
	for id, snap := range nodes {
		lastPersisted[id] = snap.SeenAt().UTC()
	}
	return &Store{
		hubID:               hubID,
		nodesDir:            nodesDir,
		nodes:               nodes,
		lastPersisted:       lastPersisted,
		dirtyDisk:           make(map[string]bool),
		heartbeatFlushEvery: defaultHeartbeatFlushEvery,
		now:                 func() time.Time { return time.Now().UTC() },
		subs:                make(map[chan StreamUpdate]struct{}),
	}, nil
}

// DeviceCounts reads committed snapshots only. Opening a second Store would
// remove temporary files that the running daemon may still be writing.
func DeviceCounts(dataDir string, now time.Time) (online, total int, err error) {
	dir := filepath.Join(dataDir, "hub", "nodes")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasPrefix(name, tempPrefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		node, err := readNodeFile(filepath.Join(dir, name), strings.TrimSuffix(name, ".json"))
		if err != nil {
			return 0, 0, err
		}
		total++
		if now.Sub(node.SeenAt()) <= OnlineWindow {
			online++
		}
	}
	return online, total, nil
}

// HubID returns the Hub's identifier.
func (s *Store) HubID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hubID
}

func (s *Store) SetHubID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hubID = id
}

func (s *Store) SetHost(host Host) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.host = host
}

// Host reads the current identity without copying the usage history.
func (s *Store) Host() Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.host
}

// Snapshot returns a full copy of all stored nodes and merged limits.
func (s *Store) Snapshot() StreamSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// Subscribe atomically registers a subscriber and returns the current snapshot without missing updates.
func (s *Store) Subscribe() (StreamSnapshot, <-chan StreamUpdate, func()) {
	s.mu.Lock()
	ch := make(chan StreamUpdate, 64)
	s.subs[ch] = struct{}{}
	snap := s.snapshotLocked()
	s.mu.Unlock()

	unsubscribe := func() {
		s.mu.Lock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
	return snap, ch, unsubscribe
}

// Flush persists any nodes whose in-memory LastSeenAt advanced via heartbeat
// without triggering an immediate disk rewrite.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dirtyDisk) == 0 {
		return nil
	}
	now := s.now().UTC()
	var firstErr error
	for _, id := range sortedKeys(s.nodes) {
		if !s.dirtyDisk[id] {
			continue
		}
		encoded, err := json.Marshal(s.nodes[id])
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		encoded = append(encoded, '\n')
		tmp, err := writeTempFile(s.nodesDir, id, encoded)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		dst := filepath.Join(s.nodesDir, id+".json")
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		s.lastPersisted[id] = now
		delete(s.dirtyDisk, id)
	}
	return firstErr
}

// Ingest validates, cumulatively merges, atomically persists each changed node JSON file, and notifies subscribers.
func (s *Store) Ingest(req IngestRequest) (StreamUpdate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ValidateIngest(s.hubID, req); err != nil {
		return StreamUpdate{}, err
	}

	now := s.now().UTC()
	type stagedNode struct {
		merged             NodeSnapshot
		delta              NodeSnapshot
		persist            bool
		data               []byte
		path, temp, backup string
	}
	staged := make([]stagedNode, 0, len(req.Nodes))
	persistCount := 0
	for _, in := range req.Nodes {
		existing, hasExisting := s.nodes[in.NodeID]
		merged, delta, changedData := mergeNode(existing, hasExisting, in, now)
		needPersist := changedData || now.Sub(s.lastPersisted[in.NodeID]) >= s.heartbeatFlushEvery
		item := stagedNode{merged: merged, delta: delta, persist: needPersist}
		if needPersist {
			encoded, err := json.Marshal(merged)
			if err != nil {
				return StreamUpdate{}, fmt.Errorf("marshal node %s: %w", in.NodeID, err)
			}
			item.data = append(encoded, '\n')
			persistCount++
		}
		staged = append(staged, item)
	}

	if persistCount > 0 {
		// Write and sync all temp files before renaming so write errors leave existing files and memory untouched.
		defer func() {
			for _, item := range staged {
				if item.temp != "" {
					_ = os.Remove(item.temp)
				}
				if item.backup != "" {
					_ = os.Remove(item.backup)
				}
			}
		}()
		persistedSeen := 0
		for i := range staged {
			item := &staged[i]
			if !item.persist {
				continue
			}
			persistedSeen++
			id := item.merged.NodeID
			item.path = filepath.Join(s.nodesDir, id+".json")
			tmp, err := writeTempFile(s.nodesDir, id, item.data)
			if err != nil {
				return StreamUpdate{}, err
			}
			item.temp = tmp
			// Only a later replacement can require rolling this one back.
			if persistedSeen == persistCount {
				continue
			}
			previous, err := os.ReadFile(item.path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return StreamUpdate{}, fmt.Errorf("read node %s for rollback: %w", id, err)
			}
			item.backup, err = writeTempFile(s.nodesDir, "backup-"+id, previous)
			if err != nil {
				return StreamUpdate{}, err
			}
		}

		for i, item := range staged {
			if !item.persist {
				continue
			}
			if err := os.Rename(item.temp, item.path); err != nil {
				failure := fmt.Errorf("commit node file %s: %w", item.merged.NodeID, err)
				for j := i - 1; j >= 0; j-- {
					prev := &staged[j]
					if !prev.persist {
						continue
					}
					if prev.backup == "" {
						err = os.Remove(prev.path)
					} else {
						err = os.Rename(prev.backup, prev.path)
						prev.backup = "" // Keep the backup on disk if restore itself failed.
					}
					if err != nil {
						failure = errors.Join(failure, fmt.Errorf("rollback node %s: %w", prev.merged.NodeID, err))
					}
				}
				return StreamUpdate{}, failure
			}
			staged[i].temp = ""
		}
	}

	committedDeltas := make([]NodeSnapshot, 0, len(staged))
	for _, item := range staged {
		id := item.merged.NodeID
		s.nodes[id] = item.merged
		if item.persist {
			s.lastPersisted[id] = now
			delete(s.dirtyDisk, id)
		} else {
			s.dirtyDisk[id] = true
		}
		committedDeltas = append(committedDeltas, item.delta)
	}

	update := StreamUpdate{
		HubID:       s.hubID,
		GeneratedAt: now,
		Nodes:       committedDeltas,
		Limits:      MergeLimits(s.nodes),
	}
	for ch := range s.subs {
		select {
		case ch <- update:
		default:
			// The store lock excludes other writers and unsubscribe. Draining
			// the buffered channel makes room without waiting for the reader.
			ch <- coalesceUpdates(ch, update)
		}
	}
	return update, nil
}

// A slow reader still needs every changed date. Retain the last value for
// each date and the newest metadata, without changing other readers' updates.
func coalesceUpdates(ch <-chan StreamUpdate, latest StreamUpdate) StreamUpdate {
	nodes := make(map[string]NodeSnapshot)
	merge := func(update StreamUpdate) {
		for _, n := range update.Nodes {
			prev := nodes[n.NodeID]
			days := prev.Days
			if days == nil {
				days = make(map[string]DailyUsage)
			}
			maps.Copy(days, n.Days)
			n.Days = days
			if n.Limits == nil {
				n.Limits = prev.Limits
				n.LimitsUpdatedAt = prev.LimitsUpdatedAt
			}
			nodes[n.NodeID] = n
		}
	}
	for {
		select {
		case queued := <-ch:
			merge(queued)
		default:
			merge(latest)
			latest.Nodes = make([]NodeSnapshot, 0, len(nodes))
			for _, id := range sortedKeys(nodes) {
				latest.Nodes = append(latest.Nodes, nodes[id])
			}
			return latest
		}
	}
}

func (s *Store) snapshotLocked() StreamSnapshot {
	ids := sortedKeys(s.nodes)
	nodes := make([]NodeSnapshot, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, s.nodes[id].clone())
	}
	return StreamSnapshot{
		Host:        s.host,
		HubID:       s.hubID,
		GeneratedAt: s.now().UTC(),
		Nodes:       nodes,
		Limits:      MergeLimits(s.nodes),
	}
}

func mergeNode(existing NodeSnapshot, hasExisting bool, in NodeSnapshot, now time.Time) (merged NodeSnapshot, delta NodeSnapshot, changedData bool) {
	merged = NodeSnapshot{
		Version: in.Version, DisplaySource: in.DisplaySource,
		ViaHosts:      maps.Clone(in.ViaHosts),
		SchemaVersion: SchemaVersion,
		NodeID:        in.NodeID,
		NodeName:      in.NodeName,
		Timezone:      in.Timezone,
		UpdatedAt:     in.UpdatedAt.UTC(),
		LastSeenAt:    now,
	}
	if len(in.Via) > 0 {
		merged.Via = append([]string(nil), in.Via...)
	}
	if hasExisting {
		if merged.NodeName == "" {
			merged.NodeName = existing.NodeName
		}
		if merged.Timezone == "" {
			merged.Timezone = existing.Timezone
		}
		// Stored days are immutable: only incoming days are replaced. A heartbeat
		// can reuse the entire map, while a write needs only a shallow copy.
		merged.Days = existing.Days
		if len(in.Days) != 0 {
			merged.Days = maps.Clone(existing.Days)
		}
		merged.Limits = existing.Limits.clone()
		if existing.LimitsUpdatedAt != nil {
			t := existing.LimitsUpdatedAt.UTC()
			merged.LimitsUpdatedAt = &t
		}
		merged.BurnRate = existing.BurnRate.clone()
	}

	if merged.Days == nil {
		merged.Days = make(map[string]DailyUsage, len(in.Days))
	}
	deltaDays := make(map[string]DailyUsage, len(in.Days))
	for date, day := range in.Days {
		// A rescan can lack logs or reprice the same historical usage.
		prev, existed := merged.Days[date]
		old := prev.Tokens
		if old.Unclassified > 0 && day.Tokens.totalWithoutReasoning() <= old.totalWithoutReasoning() {
			continue
		}
		cloned := day.clone()
		if existed && dailyUsageEqual(prev, cloned) {
			continue
		}
		merged.Days[date] = cloned
		deltaDays[date] = cloned.clone()
	}

	limitsUpdated := false
	if in.Limits != nil && in.LimitsUpdatedAt != nil {
		inTime := in.LimitsUpdatedAt.UTC()
		if merged.LimitsUpdatedAt == nil || !inTime.Before(*merged.LimitsUpdatedAt) {
			merged.Limits = in.Limits.clone()
			t := inTime
			merged.LimitsUpdatedAt = &t
			limitsUpdated = true
		}
	}
	if in.BurnRate != nil {
		merged.BurnRate = in.BurnRate.clone()
	}

	metaChanged := !hasExisting ||
		existing.Version != merged.Version ||
		existing.DisplaySource != merged.DisplaySource ||
		existing.NodeName != merged.NodeName ||
		existing.Timezone != merged.Timezone ||
		!slices.Equal(existing.Via, merged.Via) ||
		!maps.Equal(existing.ViaHosts, merged.ViaHosts)
	changedData = !hasExisting || len(deltaDays) > 0 || limitsUpdated || metaChanged

	delta = NodeSnapshot{
		Version:       merged.Version,
		DisplaySource: merged.DisplaySource,
		ViaHosts:      maps.Clone(merged.ViaHosts),
		SchemaVersion: SchemaVersion,
		NodeID:        merged.NodeID,
		NodeName:      merged.NodeName,
		Timezone:      merged.Timezone,
		UpdatedAt:     merged.UpdatedAt,
		LastSeenAt:    merged.LastSeenAt,
		Days:          deltaDays,
		BurnRate:      merged.BurnRate.clone(),
	}
	if limitsUpdated {
		delta.LimitsUpdatedAt = merged.LimitsUpdatedAt
		delta.Limits = merged.Limits.clone()
	}
	if len(merged.Via) > 0 {
		delta.Via = append([]string(nil), merged.Via...)
	}
	return merged, delta, changedData
}

func dailyUsageEqual(a, b DailyUsage) bool {
	return a.Tokens == b.Tokens &&
		a.CostUSD == b.CostUSD &&
		maps.Equal(a.Clients, b.Clients) &&
		maps.Equal(a.Models, b.Models)
}

// MergeLimits selects the latest limitsUpdatedAt entry for each (provider, accountLabel, planLabel),
// breaking ties deterministically by ascending nodeId.
func MergeLimits(nodes map[string]NodeSnapshot) Limits {
	type limitKey struct {
		provider     string
		accountLabel string
		planLabel    string
	}
	type candidate struct {
		updatedAt time.Time
		limit     ProviderLimit
	}
	best := make(map[limitKey]candidate)
	for _, id := range sortedKeys(nodes) {
		node := nodes[id]
		if node.Limits == nil || node.LimitsUpdatedAt == nil {
			continue
		}
		ts := node.LimitsUpdatedAt.UTC()
		for _, provider := range node.Limits.Providers {
			key := limitKey{
				provider:     provider.Provider,
				accountLabel: provider.AccountLabel,
				planLabel:    provider.PlanLabel,
			}
			cur, exists := best[key]
			if !exists || ts.After(cur.updatedAt) {
				best[key] = candidate{updatedAt: ts, limit: provider.clone()}
			}
		}
	}
	keys := make([]limitKey, 0, len(best))
	for k := range best {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b limitKey) int {
		if c := strings.Compare(a.provider, b.provider); c != 0 {
			return c
		}
		if c := strings.Compare(a.accountLabel, b.accountLabel); c != 0 {
			return c
		}
		return strings.Compare(a.planLabel, b.planLabel)
	})
	providers := make([]ProviderLimit, 0, len(keys))
	for _, k := range keys {
		providers = append(providers, best[k].limit)
	}
	return Limits{Providers: providers}
}

func sortedKeys(nodes map[string]NodeSnapshot) []string {
	keys := make([]string, 0, len(nodes))
	for id := range nodes {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	return keys
}

func readNodeFile(path, expectedID string) (NodeSnapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return NodeSnapshot{}, err
	}
	var snap NodeSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return NodeSnapshot{}, err
	}
	if snap.SchemaVersion != SchemaVersion {
		return NodeSnapshot{}, fmt.Errorf("unsupported schemaVersion %d", snap.SchemaVersion)
	}
	if err := ValidateID(snap.NodeID); err != nil {
		return NodeSnapshot{}, err
	}
	if snap.NodeID != expectedID {
		return NodeSnapshot{}, fmt.Errorf("nodeId %q does not match filename %q", snap.NodeID, expectedID)
	}
	if snap.UpdatedAt.IsZero() {
		return NodeSnapshot{}, fmt.Errorf("updatedAt is required")
	}
	if snap.Days == nil {
		snap.Days = make(map[string]DailyUsage)
	}
	for date, day := range snap.Days {
		if err := validateDateKey(date); err != nil {
			return NodeSnapshot{}, err
		}
		if err := day.validate(); err != nil {
			return NodeSnapshot{}, err
		}
	}
	return snap, nil
}

func writeTempFile(dir, nodeID string, data []byte) (string, error) {
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("generate temp suffix: %w", err)
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf("%s%s-%s.json", tempPrefix, nodeID, hex.EncodeToString(suffix[:])))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create temp node file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write temp node file: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("sync temp node file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close temp node file: %w", err)
	}
	return tmpPath, nil
}
