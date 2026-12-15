// Package hubupstream forwards stored Hub node snapshots to an upstream Hub over Outbound Push.
package hubupstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

const (
	defaultFirstDelay     = time.Second
	defaultMaxDelay       = 60 * time.Second
	defaultRequestTimeout = 15 * time.Second
)

// Config configures an upstream Hub forwarder.
type Config struct {
	BaseURL     string
	IngestToken string
	HubID       string
	FirstDelay  time.Duration
	MaxDelay    time.Duration
	Client      *http.Client
	OnResult    func(ok bool)
}

// Forwarder subscribes to a local hubstore.Store and asynchronously pushes unsynced node snapshots
// to an upstream Hub's POST /api/v1/ingest endpoint with exponential backoff.
type Forwarder struct {
	endpoint    string
	ingestToken string
	hubID       string
	host        hubstore.Host
	firstDelay  time.Duration
	maxDelay    time.Duration
	client      *http.Client
	store       *hubstore.Store
	logger      *slog.Logger
	onResult    func(ok bool)

	mu      sync.Mutex
	pending map[string]*pendingEntry
	wakeup  chan struct{}
}

type pendingEntry struct {
	node hubstore.NodeSnapshot
	gen  uint64
}

// New constructs a Forwarder for the given local store.
func New(cfg Config, store *hubstore.Store, logger *slog.Logger) (*Forwarder, error) {
	if store == nil {
		return nil, errors.New("hub store is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" || cfg.IngestToken == "" {
		return nil, errors.New("upstream url and ingestToken are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	firstDelay := cfg.FirstDelay
	if firstDelay <= 0 {
		firstDelay = defaultFirstDelay
	}
	maxDelay := cfg.MaxDelay
	if maxDelay <= 0 {
		maxDelay = defaultMaxDelay
	}
	if maxDelay < firstDelay {
		maxDelay = firstDelay
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: defaultRequestTimeout}
	}
	return &Forwarder{
		endpoint:    baseURL + "/api/v1/ingest",
		ingestToken: cfg.IngestToken,
		hubID:       cfg.HubID,
		firstDelay:  firstDelay,
		maxDelay:    maxDelay,
		client:      client,
		store:       store,
		logger:      logger,
		onResult:    cfg.OnResult,
		pending:     make(map[string]*pendingEntry),
		wakeup:      make(chan struct{}, 1),
	}, nil
}

// Run forwards the initial restored snapshot and all subsequent store updates until ctx ends.
func (f *Forwarder) Run(ctx context.Context) {
	snap, updates, unsubscribe := f.store.Subscribe()
	defer unsubscribe()
	f.host = snap.Host

	if len(snap.Nodes) > 0 {
		f.enqueue(snap.Nodes)
	}

	collectorDone := make(chan struct{})
	go func() {
		defer close(collectorDone)
		for {
			select {
			case <-ctx.Done():
				return
			case upd, ok := <-updates:
				if !ok {
					return
				}
				if len(upd.Nodes) > 0 {
					f.enqueue(upd.Nodes)
				}
			}
		}
	}()
	defer func() { <-collectorDone }()

	delay := f.firstDelay
	for {
		batch := f.snapshotPending()
		if len(batch) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-f.wakeup:
				continue
			}
		}

		outcome := f.sendBatch(ctx, batch)
		if ctx.Err() != nil {
			return
		}
		switch outcome {
		case sendOK:
			f.reportResult(ctx, true)
			f.acknowledge(batch)
			delay = f.firstDelay
		case sendPermanent:
			if len(batch) == 1 {
				f.logger.Warn("upstream_forward_rejected", "nodeId", batch[0].node.NodeID)
				f.reportResult(ctx, false)
				f.acknowledge(batch)
				delay = f.firstDelay
				continue
			}
			// Isolate permanently rejected nodes without dropping healthy nodes in the same batch.
			transient := false
			allOK := true
			for _, item := range batch {
				single := []pendingEntry{item}
				switch f.sendBatch(ctx, single) {
				case sendOK:
					f.acknowledge(single)
				case sendPermanent:
					allOK = false
					f.logger.Warn("upstream_forward_rejected", "nodeId", item.node.NodeID)
					f.acknowledge(single)
				case sendTransient:
					allOK = false
					transient = true
				}
				if ctx.Err() != nil {
					return
				}
			}
			f.reportResult(ctx, allOK)
			if transient {
				if !sleepContext(ctx, delay) {
					return
				}
				delay = min(delay*2, f.maxDelay)
			} else {
				delay = f.firstDelay
			}
		case sendTransient:
			f.reportResult(ctx, false)
			f.logger.Warn("upstream_forward_retry", "retryIn", delay.String(), "nodes", len(batch))
			if !sleepContext(ctx, delay) {
				return
			}
			delay = min(delay*2, f.maxDelay)
		}
	}
}

func (f *Forwarder) reportResult(ctx context.Context, ok bool) {
	if ctx.Err() == nil && f.onResult != nil {
		f.onResult(ok)
	}
}

type sendOutcome int

const (
	sendOK sendOutcome = iota
	sendTransient
	sendPermanent
)

func (f *Forwarder) sendBatch(ctx context.Context, batch []pendingEntry) sendOutcome {
	nodes := make([]hubstore.NodeSnapshot, 0, len(batch))
	for _, item := range batch {
		n := cloneNode(item.node)
		if n.NodeID == f.host.NodeID {
			n.NodeName = f.host.NodeName
			n.DisplaySource = f.host.DisplaySource
		}
		if f.hubID != "" {
			n.Via = append(n.Via, f.hubID)
			if n.ViaHosts == nil {
				n.ViaHosts = make(map[string]hubstore.Host)
			}
			n.ViaHosts[f.hubID] = f.host
		}
		nodes = append(nodes, n)
	}
	payload, err := json.Marshal(hubstore.IngestRequest{Nodes: nodes})
	if err != nil {
		f.logger.Error("upstream_marshal_failed", "cause", err)
		return sendPermanent
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.endpoint, bytes.NewReader(payload))
	if err != nil {
		f.logger.Error("upstream_request_invalid")
		return sendPermanent
	}
	req.Header.Set("Authorization", "Bearer "+f.ingestToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := f.client.Do(req)
	if err != nil {
		// Never log err directly because net/http errors include the target URL.
		return sendTransient
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return sendOK
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		// Retain unacknowledged dates while the upstream credentials are being
		// rotated. Later deltas need not contain those dates again.
		f.logger.Warn("upstream_transient_status", "status", resp.StatusCode)
		return sendTransient
	default:
		f.logger.Warn("upstream_permanent_status", "status", resp.StatusCode)
		return sendPermanent
	}
}

func (f *Forwarder) enqueue(nodes []hubstore.NodeSnapshot) {
	f.mu.Lock()
	for _, in := range nodes {
		// A disabled Hub must not forward its former clients' persisted histories.
		if f.hubID == "" && in.NodeID != f.host.NodeID {
			continue
		}
		entry, exists := f.pending[in.NodeID]
		if !exists {
			f.pending[in.NodeID] = &pendingEntry{
				node: cloneNode(in),
				gen:  1,
			}
			continue
		}
		entry.node = mergePendingNode(entry.node, in)
		entry.gen++
	}
	f.mu.Unlock()
	select {
	case f.wakeup <- struct{}{}:
	default:
	}
}

func (f *Forwarder) snapshotPending() []pendingEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pending) == 0 {
		return nil
	}
	ids := make([]string, 0, len(f.pending))
	for id := range f.pending {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]pendingEntry, 0, len(ids))
	for _, id := range ids {
		e := f.pending[id]
		out = append(out, pendingEntry{node: cloneNode(e.node), gen: e.gen})
	}
	return out
}

func (f *Forwarder) acknowledge(batch []pendingEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range batch {
		cur, exists := f.pending[item.node.NodeID]
		if exists && cur.gen == item.gen {
			delete(f.pending, item.node.NodeID)
		}
	}
}

func mergePendingNode(cur, in hubstore.NodeSnapshot) hubstore.NodeSnapshot {
	merged := cloneNode(cur)
	if in.NodeName != "" {
		merged.NodeName = in.NodeName
	}
	if in.Timezone != "" {
		merged.Timezone = in.Timezone
	}
	merged.DisplaySource = in.DisplaySource
	merged.ViaHosts = maps.Clone(in.ViaHosts)
	merged.Via = append([]string(nil), in.Via...)
	merged.UpdatedAt = in.UpdatedAt
	merged.LastSeenAt = in.LastSeenAt
	if merged.Days == nil {
		merged.Days = make(map[string]hubstore.DailyUsage)
	}
	for date, day := range in.Days {
		merged.Days[date] = cloneDay(day)
	}
	if in.Limits != nil && in.LimitsUpdatedAt != nil {
		t := *in.LimitsUpdatedAt
		merged.LimitsUpdatedAt = &t
		merged.Limits = cloneLimits(in.Limits)
	}
	if in.BurnRate != nil {
		b := *in.BurnRate
		merged.BurnRate = &b
	}
	return merged
}

func cloneNode(n hubstore.NodeSnapshot) hubstore.NodeSnapshot {
	out := hubstore.NodeSnapshot{
		DisplaySource: n.DisplaySource,
		ViaHosts:      maps.Clone(n.ViaHosts),
		SchemaVersion: n.SchemaVersion,
		NodeID:        n.NodeID,
		NodeName:      n.NodeName,
		Timezone:      n.Timezone,
		UpdatedAt:     n.UpdatedAt,
		LastSeenAt:    n.LastSeenAt,
		Days:          make(map[string]hubstore.DailyUsage, len(n.Days)),
		Limits:        cloneLimits(n.Limits),
	}
	if len(n.Via) > 0 {
		out.Via = append([]string(nil), n.Via...)
	}
	for date, day := range n.Days {
		out.Days[date] = cloneDay(day)
	}
	if n.LimitsUpdatedAt != nil {
		t := *n.LimitsUpdatedAt
		out.LimitsUpdatedAt = &t
	}
	if n.BurnRate != nil {
		b := *n.BurnRate
		out.BurnRate = &b
	}
	return out
}

func cloneDay(d hubstore.DailyUsage) hubstore.DailyUsage {
	out := hubstore.DailyUsage{Tokens: d.Tokens, CostUSD: d.CostUSD}
	if d.Clients != nil {
		out.Clients = make(map[string]hubstore.Breakdown, len(d.Clients))
		for k, v := range d.Clients {
			out.Clients[k] = v
		}
	}
	if d.Models != nil {
		out.Models = make(map[string]hubstore.Breakdown, len(d.Models))
		for k, v := range d.Models {
			out.Models[k] = v
		}
	}
	return out
}

func cloneLimits(l *hubstore.Limits) *hubstore.Limits {
	if l == nil {
		return nil
	}
	out := &hubstore.Limits{Providers: make([]hubstore.ProviderLimit, len(l.Providers))}
	for i, p := range l.Providers {
		cp := hubstore.ProviderLimit{
			Provider:     p.Provider,
			AccountLabel: p.AccountLabel,
			PlanLabel:    p.PlanLabel,
			Windows:      make([]hubstore.Window, len(p.Windows)),
		}
		for j, w := range p.Windows {
			cw := w
			if w.RemainingPercent != nil {
				v := *w.RemainingPercent
				cw.RemainingPercent = &v
			}
			if w.UsedPercent != nil {
				v := *w.UsedPercent
				cw.UsedPercent = &v
			}
			if w.ResetsAt != nil {
				v := *w.ResetsAt
				cw.ResetsAt = &v
			}
			if w.WindowMinutes != nil {
				v := *w.WindowMinutes
				cw.WindowMinutes = &v
			}
			cp.Windows[j] = cw
		}
		out.Providers[i] = cp
	}
	return out
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
