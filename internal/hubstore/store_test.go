package hubstore

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func floatPtr(v float64) *float64 { return &v }

func TestDeviceCountsReadOnly(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := DeviceCounts(dir, time.Now()); err == nil {
		t.Fatal("missing store reported as zero devices")
	}
	if _, err := os.Stat(filepath.Join(dir, "hub")); !os.IsNotExist(err) {
		t.Fatal("status created the store")
	}
	store, err := Open(dir, "private")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for id, age := range map[string]time.Duration{"fresh": 0, "edge": 5 * time.Minute, "stale": 5*time.Minute + time.Second, "old": time.Hour} {
		store.now = func() time.Time { return now.Add(-age) }
		if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{NodeID: id, UpdatedAt: now.Add(-24 * time.Hour)}}}); err != nil {
			t.Fatal(err)
		}
	}
	inFlight := filepath.Join(store.nodesDir, tempPrefix+"pc.json")
	if err := os.WriteFile(inFlight, []byte("writing"), 0600); err != nil {
		t.Fatal(err)
	}
	online, total, err := DeviceCounts(dir, now)
	if err != nil || online != 2 || total != 4 {
		t.Fatalf("online %d, total %d, err %v", online, total, err)
	}
	if data, err := os.ReadFile(inFlight); err != nil || string(data) != "writing" {
		t.Fatal("status changed an in-progress write")
	}
	if err := os.WriteFile(filepath.Join(store.nodesDir, "bad.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DeviceCounts(dir, now); err == nil {
		t.Fatal("counted a damaged store")
	}
}

func TestSlowSubscriberRetainsMissedDates(t *testing.T) {
	store, err := Open(t.TempDir(), "home")
	if err != nil {
		t.Fatal(err)
	}
	_, ch, unsubscribe := store.Subscribe()
	defer unsubscribe()
	now := time.Now()
	ingest := func(date string, tokens int64) {
		t.Helper()
		_, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
			NodeID: "pc", UpdatedAt: now, Days: map[string]DailyUsage{date: {Tokens: TokenCounts{Input: tokens}}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range cap(ch) {
		ingest("2026-05-01", int64(i+1))
	}
	ingest("2026-05-02", 123)
	ingest("2026-05-01", 456)
	seen := map[string]int64{}
	for len(ch) > 0 {
		for _, n := range (<-ch).Nodes {
			for date, day := range n.Days {
				seen[date] = day.Tokens.Input
			}
		}
	}
	if seen["2026-05-02"] != 123 || seen["2026-05-01"] != 456 {
		t.Fatalf("subscriber missed committed changes: %v", seen)
	}
}

func TestCoalesceUpdatesPreservesPendingLimitsAcrossHeartbeat(t *testing.T) {
	store, err := Open(t.TempDir(), "home")
	if err != nil {
		t.Fatal(err)
	}
	_, ch, unsubscribe := store.Subscribe()
	defer unsubscribe()
	now := time.Now().UTC()
	// Fill subscriber buffer with a limits update first, then overflow with a limits-omitted heartbeat.
	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
		NodeID: "pc", UpdatedAt: now, LimitsUpdatedAt: &now,
		Limits: &Limits{Providers: []ProviderLimit{{
			Provider: "claude", AccountLabel: "acct",
			Windows: []Window{{Kind: "session", RemainingPercent: floatPtr(65)}},
		}}},
		Days: map[string]DailyUsage{"2026-05-01": {Tokens: TokenCounts{Input: 10}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	for i := range cap(ch) {
		if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
			NodeID: "pc", UpdatedAt: now.Add(time.Duration(i+1) * time.Second),
			Days: map[string]DailyUsage{},
		}}}); err != nil {
			t.Fatal(err)
		}
	}
	var gotLimits *Limits
	for len(ch) > 0 {
		for _, n := range (<-ch).Nodes {
			if n.Limits != nil {
				gotLimits = n.Limits
			}
		}
	}
	if gotLimits == nil || len(gotLimits.Providers) != 1 || *gotLimits.Providers[0].Windows[0].RemainingPercent != 65 {
		t.Fatalf("coalesced updates lost limits: %+v", gotLimits)
	}
}

func TestStoreCumulativeMergeAndRestartRestore(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, "home-ubuntu")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	t1 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	if _, err := store.Ingest(IngestRequest{
		Nodes: []NodeSnapshot{
			{
				NodeID:          "home-win-a",
				NodeName:        "Home Win A",
				Timezone:        "Asia/Tokyo",
				UpdatedAt:       t1,
				LimitsUpdatedAt: &t1,
				Limits: &Limits{Providers: []ProviderLimit{{
					Provider: "claude", AccountLabel: "user@example.com", PlanLabel: "Max",
					Windows: []Window{{Kind: "session", Label: "5-hour", ShowMeter: true, RemainingPercent: floatPtr(80)}},
				}}},
				Days: map[string]DailyUsage{
					"2026-12-10": {
						Tokens:  TokenCounts{Input: 100, Output: 20, CacheRead: 50, CacheWrite: 5, Reasoning: 2},
						CostUSD: 0.12,
						Clients: map[string]Breakdown{"claude-code": {Tokens: TokenCounts{Input: 100, Output: 20}, CostUSD: 0.12}},
						Models:  map[string]Breakdown{"claude-sonnet-4-5": {Tokens: TokenCounts{Input: 100, Output: 20}, CostUSD: 0.12}},
					},
					"2026-12-11": {
						Tokens:  TokenCounts{Input: 10, Output: 5},
						CostUSD: 0.02,
					},
				},
			},
		},
	}); err != nil {
		t.Fatalf("first Ingest: %v", err)
	}

	// Re-ingest omitting past day and limits; past day and limits must remain preserved.
	upd, err := store.Ingest(IngestRequest{
		Nodes: []NodeSnapshot{
			{
				NodeID:    "home-win-a",
				UpdatedAt: t2,
				Days: map[string]DailyUsage{
					"2026-12-11": {
						Tokens:  TokenCounts{Input: 250, Output: 40},
						CostUSD: 0.30,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("second Ingest: %v", err)
	}
	if len(upd.Nodes) != 1 || len(upd.Nodes[0].Days) != 1 || upd.Nodes[0].Days["2026-12-11"].Tokens.Input != 250 {
		t.Fatalf("expected delta with only updated day 2026-12-11, got %+v", upd.Nodes)
	}
	if upd.Nodes[0].Limits != nil || upd.Nodes[0].LimitsUpdatedAt != nil {
		t.Fatalf("expected unchanged node limits omitted from delta, got %+v", upd.Nodes[0])
	}
	if len(upd.Limits.Providers) != 1 || *upd.Limits.Providers[0].Windows[0].RemainingPercent != 80 {
		t.Fatalf("expected top-level merged limits preserved in update, got %+v", upd.Limits)
	}

	// Reopen from disk and verify full history and preserved limits.
	reopened, err := Open(dir, "home-ubuntu")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	snap := reopened.Snapshot()
	if len(snap.Nodes) != 1 {
		t.Fatalf("expected 1 restored node, got %d", len(snap.Nodes))
	}
	got := snap.Nodes[0]
	if got.Days["2026-12-10"].Tokens.Input != 100 {
		t.Fatalf("past day lost after partial update: %+v", got.Days)
	}
	if got.Days["2026-12-11"].Tokens.Input != 250 {
		t.Fatalf("today not updated: %+v", got.Days)
	}
	if got.NodeName != "Home Win A" || got.Timezone != "Asia/Tokyo" {
		t.Fatalf("metadata not preserved: %+v", got)
	}
	if got.Limits == nil || len(got.Limits.Providers) != 1 || *got.Limits.Providers[0].Windows[0].RemainingPercent != 80 {
		t.Fatalf("limits not preserved: %+v", got.Limits)
	}
}

func TestStoreLimitsDeduplicationAndTieBreak(t *testing.T) {
	store, err := Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	sameTime := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	laterTime := sameTime.Add(time.Minute)

	// Equal timestamps must pick ascending nodeId ("node-a" over "node-b").
	_, err = store.Ingest(IngestRequest{
		Nodes: []NodeSnapshot{
			{
				NodeID: "node-b", UpdatedAt: sameTime, LimitsUpdatedAt: &sameTime, Days: map[string]DailyUsage{},
				Limits: &Limits{Providers: []ProviderLimit{{
					Provider: "claude", AccountLabel: "acct", Windows: []Window{{Kind: "session", RemainingPercent: floatPtr(50)}},
				}}},
			},
			{
				NodeID: "node-a", UpdatedAt: sameTime, LimitsUpdatedAt: &sameTime, Days: map[string]DailyUsage{},
				Limits: &Limits{Providers: []ProviderLimit{{
					Provider: "claude", AccountLabel: "acct", Windows: []Window{{Kind: "session", RemainingPercent: floatPtr(75)}},
				}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Ingest tie-break: %v", err)
	}
	snap := store.Snapshot()
	if len(snap.Limits.Providers) != 1 || *snap.Limits.Providers[0].Windows[0].RemainingPercent != 75 {
		t.Fatalf("expected node-a (75%%) on tie-break, got %+v", snap.Limits.Providers)
	}

	// Newer timestamp from node-b overrides node-a.
	_, err = store.Ingest(IngestRequest{
		Nodes: []NodeSnapshot{
			{
				NodeID: "node-b", UpdatedAt: laterTime, LimitsUpdatedAt: &laterTime, Days: map[string]DailyUsage{},
				Limits: &Limits{Providers: []ProviderLimit{{
					Provider: "claude", AccountLabel: "acct", Windows: []Window{{Kind: "session", RemainingPercent: floatPtr(40)}},
				}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Ingest newer: %v", err)
	}
	snap = store.Snapshot()
	if len(snap.Limits.Providers) != 1 || *snap.Limits.Providers[0].Windows[0].RemainingPercent != 40 {
		t.Fatalf("expected newer node-b (40%%), got %+v", snap.Limits.Providers)
	}

	// Distinct planLabel under the same (provider, accountLabel) must remain separate.
	_, err = store.Ingest(IngestRequest{
		Nodes: []NodeSnapshot{
			{
				NodeID: "node-c", UpdatedAt: laterTime.Add(time.Minute), LimitsUpdatedAt: &laterTime, Days: map[string]DailyUsage{},
				Limits: &Limits{Providers: []ProviderLimit{{
					Provider: "claude", AccountLabel: "acct", PlanLabel: "Max", Windows: []Window{{Kind: "session", RemainingPercent: floatPtr(90)}},
				}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("Ingest distinct plan: %v", err)
	}
	snap = store.Snapshot()
	if len(snap.Limits.Providers) != 2 || snap.Limits.Providers[0].PlanLabel != "" || snap.Limits.Providers[1].PlanLabel != "Max" {
		t.Fatalf("expected distinct planLabel entries, got %+v", snap.Limits.Providers)
	}
}

func TestStoreValidationAndCycleRejection(t *testing.T) {
	store, err := Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Now().UTC()
	cases := []struct {
		name string
		req  IngestRequest
		want error
	}{
		{"empty nodes", IngestRequest{}, ErrInvalidInput},
		{"uppercase nodeId", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "HomeWin", UpdatedAt: now}}}, ErrInvalidInput},
		{"path traversal nodeId", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "../evil", UpdatedAt: now}}}, ErrInvalidInput},
		{"duplicate nodeId", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now}, {NodeID: "n1", UpdatedAt: now}}}, ErrInvalidInput},
		{"zero updatedAt", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1"}}}, ErrInvalidInput},
		{"invalid date", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now, Days: map[string]DailyUsage{"2026-02-30": {}}}}}, ErrInvalidInput},
		{"negative tokens", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now, Days: map[string]DailyUsage{"2026-12-11": {Tokens: TokenCounts{Input: -1}}}}}}, ErrInvalidInput},
		{"nan cost", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now, Days: map[string]DailyUsage{"2026-12-11": {CostUSD: math.NaN()}}}}}, ErrInvalidInput},
		{"limits without timestamp", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now, Limits: &Limits{}}}}, ErrInvalidInput},
		{"cycle in via", IngestRequest{Nodes: []NodeSnapshot{{NodeID: "n1", UpdatedAt: now, Via: []string{"work-hub", "home-ubuntu"}}}}, ErrCycleDetected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.Ingest(tc.req)
			if err == nil {
				t.Fatalf("expected error %v, got nil", tc.want)
			}
			if !errorsIs(err, tc.want) {
				t.Fatalf("expected error %v, got %v", tc.want, err)
			}
		})
	}
	if len(store.Snapshot().Nodes) != 0 {
		t.Fatalf("rejected requests must not store any nodes")
	}
}

func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestOpenCleansTempFilesAndFailsOnCorruptNodeFile(t *testing.T) {
	dir := t.TempDir()
	nodesDir := filepath.Join(dir, "hub", "nodes")
	if err := os.MkdirAll(nodesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tmpLeftover := filepath.Join(nodesDir, ".tmp-leftover.json")
	if err := os.WriteFile(tmpLeftover, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "home-ubuntu"); err != nil {
		t.Fatalf("Open with leftover temp failed: %v", err)
	}
	if _, err := os.Stat(tmpLeftover); !os.IsNotExist(err) {
		t.Fatalf("expected temp leftover to be cleaned up")
	}

	if err := os.WriteFile(filepath.Join(nodesDir, "corrupt.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, "home-ubuntu"); err == nil {
		t.Fatalf("expected Open to fail on corrupt node JSON")
	}
}

func TestStoreIngestRollsBackWhenLaterNodeReplacementFails(t *testing.T) {
	store, err := Open(t.TempDir(), "home")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	existing := NodeSnapshot{NodeID: "existing", UpdatedAt: now, Days: map[string]DailyUsage{}}
	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{existing}}); err != nil {
		t.Fatal(err)
	}
	originalPath := filepath.Join(store.nodesDir, "existing.json")
	original, err := os.ReadFile(originalPath)
	if err != nil {
		t.Fatal(err)
	}
	before, updates, unsubscribe := store.Subscribe()
	defer unsubscribe()

	// A directory at the final destination makes the third rename fail.
	blocked := filepath.Join(store.nodesDir, "blocked.json")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	existing.NodeName = "changed"
	request := IngestRequest{Nodes: []NodeSnapshot{
		existing,
		{NodeID: "new", UpdatedAt: now, Days: map[string]DailyUsage{}},
		{NodeID: "blocked", UpdatedAt: now, Days: map[string]DailyUsage{}},
	}}
	if _, err := store.Ingest(request); err == nil {
		t.Fatal("expected replacement failure")
	}
	after := store.Snapshot()
	if len(updates) != 0 || !reflect.DeepEqual(before.Nodes, after.Nodes) || !reflect.DeepEqual(before.Limits, after.Limits) {
		t.Fatal("failed request changed memory or reached subscribers")
	}
	if data, err := os.ReadFile(originalPath); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("existing file not restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.nodesDir, "new.json")); !os.IsNotExist(err) {
		t.Fatalf("new file was not rolled back: %v", err)
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ingest(request); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || len((<-updates).Nodes) != 3 {
		t.Fatal("expected a single complete update")
	}
	if files, err := os.ReadDir(store.nodesDir); err != nil || len(files) != 3 {
		t.Fatalf("unexpected files after retry: %v, %v", files, err)
	}
}

func TestStoreConcurrentIngestAndSlowSubscriberNonBlocking(t *testing.T) {
	store, err := Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Register a subscriber that never reads to confirm Ingest never blocks.
	_, _, unsub := store.Subscribe()
	defer unsub()

	now := time.Now().UTC()
	var wg sync.WaitGroup
	for i := range 80 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, ingestErr := store.Ingest(IngestRequest{
				Nodes: []NodeSnapshot{{
					NodeID:    "concurrent-node",
					UpdatedAt: now.Add(time.Duration(idx) * time.Second),
					Days: map[string]DailyUsage{
						"2026-12-11": {Tokens: TokenCounts{Input: int64(idx + 1)}, CostUSD: 0.01},
					},
				}},
			})
			if ingestErr != nil {
				t.Errorf("concurrent Ingest %d: %v", idx, ingestErr)
			}
		}(i)
	}
	wg.Wait()
	snap := store.Snapshot()
	if len(snap.Nodes) != 1 {
		t.Fatalf("expected 1 node after concurrent ingest, got %d", len(snap.Nodes))
	}
}

func TestUnclassifiedTokens(t *testing.T) {
	if (TokenCounts{Unclassified: -1}).validate() == nil {
		t.Fatal("accepted negative unclassified tokens")
	}
	dir := t.TempDir()
	store, err := Open(dir, "hub")
	if err != nil {
		t.Fatal(err)
	}
	n := NodeSnapshot{NodeID: "pc", UpdatedAt: time.Now(), Days: map[string]DailyUsage{"2026-01-01": {Tokens: TokenCounts{Unclassified: 123}}}}
	if _, err = store.Ingest(IngestRequest{Nodes: []NodeSnapshot{n}}); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(dir, "hub")
	if err != nil {
		t.Fatal(err)
	}
	if got := restored.Snapshot().Nodes[0].Days["2026-01-01"].Tokens; got != (TokenCounts{Unclassified: 123}) {
		t.Fatalf("restore: %+v", got)
	}
}

func TestModelsOfEachClientAreStoredAndSent(t *testing.T) {
	const date = "2026-05-19"
	dir := t.TempDir()
	s, err := Open(dir, "hub")
	if err != nil {
		t.Fatal(err)
	}
	b := Breakdown{Tokens: TokenCounts{Input: 10}, CostUSD: 1}
	day := DailyUsage{Tokens: b.Tokens, CostUSD: b.CostUSD, Clients: map[string]Breakdown{"tool": b}, Models: map[string]Breakdown{"model": b}}
	ingest := func() StreamUpdate {
		t.Helper()
		update, err := s.Ingest(IngestRequest{Nodes: []NodeSnapshot{{NodeID: "pc", UpdatedAt: time.Now(), Days: map[string]DailyUsage{date: day}}}})
		if err != nil {
			t.Fatal(err)
		}
		return update
	}
	ingest()
	// An updated device adds the models to a day that is otherwise unchanged.
	day.ClientModels = map[string]map[string]Breakdown{"tool": {"model": b}}
	if got := ingest().Nodes[0].Days[date]; !got.Equal(day) {
		t.Fatalf("sent %+v", got)
	}
	if s, err = Open(dir, "hub"); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Nodes[0].Days[date]; !got.Equal(day) {
		t.Fatalf("restored %+v", got)
	}
	day.ClientModels["tool"][""] = b
	if _, err := s.Ingest(IngestRequest{Nodes: []NodeSnapshot{{NodeID: "pc", UpdatedAt: time.Now(), Days: map[string]DailyUsage{date: day}}}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("accepted an empty model name: %v", err)
	}
}

func TestMergeReplayIsolatesStoredDaysAndPublishedDelta(t *testing.T) {
	now := time.Now().UTC()
	old := NodeSnapshot{Days: map[string]DailyUsage{
		"2026-05-18": {CostUSD: 1}, "2026-05-19": {CostUSD: 2},
	}}
	in := old.clone()
	models := map[string]Breakdown{"model": {CostUSD: 3}}
	in.Days["2026-05-19"] = DailyUsage{CostUSD: 3, ClientModels: map[string]map[string]Breakdown{"tool": models}}
	in.Limits, in.LimitsUpdatedAt = &Limits{}, &now
	merged, delta, changed := mergeNode(old, true, in, now)
	if !changed || len(delta.Days) != 1 || !delta.Days["2026-05-19"].Equal(in.Days["2026-05-19"]) {
		t.Fatalf("unexpected delta: %+v", delta)
	}
	delete(models, "model")
	delete(delta.Days["2026-05-19"].ClientModels["tool"], "model")
	*delta.LimitsUpdatedAt = time.Time{}
	if old.Days["2026-05-19"].CostUSD != 2 || merged.Days["2026-05-18"].CostUSD != 1 ||
		merged.Days["2026-05-19"].ClientModels["tool"]["model"].CostUSD != 3 || !merged.LimitsUpdatedAt.Equal(now) {
		t.Fatal("merging or modifying the delta changed a stored snapshot")
	}
}

func TestImportedDaySurvivesIncompleteRescan(t *testing.T) {
	const date = "2026-05-19"
	old := NodeSnapshot{Days: map[string]DailyUsage{date: {Tokens: TokenCounts{Unclassified: 100}, CostUSD: 2}}}
	for _, n := range []int64{99, 100, 101, 70} {
		incoming := DailyUsage{Tokens: TokenCounts{Input: n, Reasoning: 9}, CostUSD: 1}
		next, delta, _ := mergeNode(old, true, NodeSnapshot{Days: map[string]DailyUsage{date: incoming}}, time.Now())
		if n <= 100 && old.Days[date].Tokens.Unclassified > 0 {
			if len(delta.Days) != 0 || !reflect.DeepEqual(next.Days, old.Days) {
				t.Fatalf("incomplete scan replaced history: %+v", next)
			}
		} else if !reflect.DeepEqual(next.Days[date], incoming) || !reflect.DeepEqual(delta.Days[date], incoming) {
			t.Fatalf("expected replacement for %d: %+v", n, next)
		}
		old = next
	}
}

func TestStoreSkipsDiskWriteForUnchangedHeartbeatAndFlushes(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return t0 }

	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
		NodeID:    "pc",
		NodeName:  "PC",
		UpdatedAt: t0,
		Days:      map[string]DailyUsage{"2026-12-11": {Tokens: TokenCounts{Input: 100}, CostUSD: 0.1}},
	}}}); err != nil {
		t.Fatal(err)
	}

	nodePath := filepath.Join(dir, "hub", "nodes", "pc.json")
	raw0, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}

	// Unchanged heartbeat within heartbeatFlushEvery must update memory/subscribers without rewriting disk.
	_, subCh, unsub := store.Subscribe()
	defer unsub()
	t1 := t0.Add(2 * time.Minute)
	store.now = func() time.Time { return t1 }
	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
		NodeID:    "pc",
		NodeName:  "PC",
		UpdatedAt: t1,
		Days:      map[string]DailyUsage{},
	}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case upd := <-subCh:
		if len(upd.Nodes) != 1 || !upd.Nodes[0].LastSeenAt.Equal(t1) {
			t.Fatalf("subscriber did not receive heartbeat lastSeenAt: %+v", upd)
		}
	default:
		t.Fatal("expected subscriber notification on heartbeat")
	}
	raw1, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw0, raw1) {
		t.Fatal("unchanged heartbeat rewrote disk file unexpectedly")
	}
	if got := store.Snapshot().Nodes[0].LastSeenAt; !got.Equal(t1) {
		t.Fatalf("in-memory LastSeenAt = %v, want %v", got, t1)
	}

	// Flush persists deferred LastSeenAt to disk.
	if err := store.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	reopened, err := Open(dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Snapshot().Nodes[0].LastSeenAt; !got.Equal(t1) {
		t.Fatalf("reopened LastSeenAt after Flush = %v, want %v", got, t1)
	}

	// A real data change must persist immediately even inside heartbeatFlushEvery.
	t2 := t1.Add(30 * time.Second)
	store.now = func() time.Time { return t2 }
	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
		NodeID:    "pc",
		NodeName:  "PC",
		UpdatedAt: t2,
		Days:      map[string]DailyUsage{"2026-12-11": {Tokens: TokenCounts{Input: 250}, CostUSD: 0.25}},
	}}}); err != nil {
		t.Fatal(err)
	}
	reopened2, err := Open(dir, "home")
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened2.Snapshot().Nodes[0].Days["2026-12-11"].Tokens.Input; got != 250 {
		t.Fatalf("data change was not persisted immediately: got %d", got)
	}

	// Re-ingesting identical Days/Limits values or transient BurnRate-only decay
	// must NOT trigger an immediate disk rewrite.
	raw2, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	t3 := t2.Add(30 * time.Second)
	store.now = func() time.Time { return t3 }
	if _, err := store.Ingest(IngestRequest{Nodes: []NodeSnapshot{{
		NodeID:    "pc",
		NodeName:  "PC",
		UpdatedAt: t3,
		Days:      map[string]DailyUsage{"2026-12-11": {Tokens: TokenCounts{Input: 250}, CostUSD: 0.25}},
		BurnRate:  &BurnRate{TokensPerMin: 10, CostUSDPerHour: 0.5, WindowMinutes: 15, ComputedAt: t3},
	}}}); err != nil {
		t.Fatal(err)
	}
	raw3, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw2, raw3) {
		t.Fatal("identical Days and transient BurnRate-only update rewrote disk unexpectedly")
	}
}
