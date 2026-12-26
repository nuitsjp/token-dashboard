package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
	"token-monitor-turzx/internal/usage"
)

func TestReceiverSnapshotAndUpdateMerge(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.Local)
	rem := 72.0
	snap := hubstore.StreamSnapshot{
		HubID:       "home-ubuntu",
		GeneratedAt: now.UTC(),
		Nodes: []hubstore.NodeSnapshot{{
			SchemaVersion: 1,
			NodeID:        "work-win-b",
			NodeName:      "Work B",
			Via:           []string{"work-hub"},
			UpdatedAt:     now.UTC(),
			LastSeenAt:    now.UTC(),
			Days: map[string]hubstore.DailyUsage{
				"2026-12-10": {Tokens: hubstore.TokenCounts{Input: 1000, Output: 200}, CostUSD: 0.40},
				"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 300, Output: 50}, CostUSD: 0.10},
			},
		}},
		Limits: hubstore.Limits{Providers: []hubstore.ProviderLimit{{
			Provider: "claude", AccountLabel: "acct", PlanLabel: "Max",
			Windows: []hubstore.Window{{Kind: "session", Label: "5-hour", ShowMeter: true, RemainingPercent: &rem}},
		}}},
	}
	upd := hubstore.StreamUpdate{
		HubID:       "home-ubuntu",
		GeneratedAt: now.Add(time.Second).UTC(),
		Nodes: []hubstore.NodeSnapshot{{
			SchemaVersion: 1,
			NodeID:        "work-win-b",
			NodeName:      "Work B",
			Via:           []string{"work-hub"},
			UpdatedAt:     now.Add(time.Second).UTC(),
			LastSeenAt:    now.Add(time.Second).UTC(),
			Days: map[string]hubstore.DailyUsage{
				"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 700, Output: 100}, CostUSD: 0.25},
			},
		}},
		Limits: snap.Limits,
	}

	state := usage.NewState()
	r := New(state)
	r.now = func() time.Time { return now }
	for _, item := range []struct {
		kind string
		body any
	}{{hubwire.Snapshot, snap}, {hubwire.Update, upd}} {
		raw, err := json.Marshal(item.body)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Receive(hubwire.Message{Type: item.kind, Payload: raw}); err != nil {
			t.Fatal(err)
		}
	}
	latest := state.Latest()
	if latest == nil {
		t.Fatalf("expected latest stats")
	}
	if latest.Periods.Today.TotalTokens != 800 || latest.Periods.AllTime.TotalTokens != 2000 {
		t.Fatalf("unexpected periods after delta merge: %+v", latest.Periods)
	}
	if latest.Details == nil || len(latest.Details.Nodes) != 1 || latest.Details.HubID != "home-ubuntu" {
		t.Fatalf("unexpected details: %+v", latest.Details)
	}
	if !strings.EqualFold(latest.Details.Nodes[0].Status, "online") {
		t.Fatalf("expected online node status, got %q", latest.Details.Nodes[0].Status)
	}
}

func TestReceiverHistoryAcrossLimitUpdatesCorrectionsAndMidnight(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 55, 0, 0, time.FixedZone("JST", 9*3600))
	state := usage.NewState()
	r := New(state)
	r.now = func() time.Time { return now }
	send := func(kind string, body any) *usage.Stats {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Receive(hubwire.Message{Type: kind, Payload: data}); err != nil {
			t.Fatal(err)
		}
		return state.Latest()
	}
	date := now.Format(time.DateOnly)
	n := hubstore.NodeSnapshot{NodeID: "pc", LastSeenAt: now.Add(-time.Hour), Days: map[string]hubstore.DailyUsage{date: {Tokens: hubstore.TokenCounts{Input: 10}}}}
	first := send(hubwire.Snapshot, hubstore.StreamSnapshot{HubID: "home", Nodes: []hubstore.NodeSnapshot{n}})
	n.Days = nil
	n.LastSeenAt = now
	n.NodeName = "work"
	n.BurnRate = &hubstore.BurnRate{TokensPerMin: 7}
	u := hubstore.StreamUpdate{HubID: "home", Nodes: []hubstore.NodeSnapshot{n}, Limits: hubstore.Limits{Providers: []hubstore.ProviderLimit{{Provider: "codex"}}}}
	refresh := send(hubwire.Update, u)
	if first.Details.OnlineNodes != 0 || refresh.Details.OnlineNodes != 1 || refresh.Details.BurnRate.TokensPerMin != 7 ||
		refresh.Details.Nodes[0].NodeName != "work" || len(refresh.Limits.Providers) != 1 || first.Details.HistoryVersion() != refresh.Details.HistoryVersion() {
		t.Fatalf("incomplete metadata update: %+v", refresh)
	}
	u.Nodes[0].Days = map[string]hubstore.DailyUsage{date: {Tokens: hubstore.TokenCounts{Input: 11}}}
	corrected := send(hubwire.Update, u)
	if corrected.Periods.Today.TotalTokens != 11 || corrected.Details.HistoryVersion() == first.Details.HistoryVersion() ||
		first.Details.History().Rows[0][5] != 10 || corrected.Details.History().Rows[0][5] != 11 {
		t.Fatal("a correction changed an old view or retained a stale history")
	}
	if repeated := send(hubwire.Update, u); repeated != corrected {
		t.Fatal("duplicate update should preserve identical stats")
	}
	u.Nodes[0].Days = map[string]hubstore.DailyUsage{
		date:         {Tokens: hubstore.TokenCounts{Input: 12}},
		"2026-12-30": {Tokens: hubstore.TokenCounts{Input: 5}},
	}
	merged := send(hubwire.Update, u)
	u.Nodes[0].Days = map[string]hubstore.DailyUsage{date: {Tokens: hubstore.TokenCounts{Input: 14}}}
	if revised := send(hubwire.Update, u); merged.Periods.AllTime.TotalTokens != 17 || revised.Periods.AllTime.TotalTokens != 19 ||
		merged.Details.History().Rows[1][5] != 12 || revised.Details.History().Rows[0][5] != 5 {
		t.Fatal("multiple corrected dates must invalidate the base of subsequent updates")
	}
	now = now.Add(10 * time.Minute)
	u.Nodes[0].Days = nil
	newYear := send(hubwire.Update, u)
	if newYear.Periods.Today.TotalTokens != 0 || newYear.Periods.Month.TotalTokens != 0 || newYear.Periods.AllTime.TotalTokens != 19 {
		t.Fatal("local date rollover did not recompute the periods")
	}
	u.Nodes = append(u.Nodes, hubstore.NodeSnapshot{NodeID: "another", LastSeenAt: now})
	if got := send(hubwire.Update, u); got.Details.TotalNodes != 2 || got.Details.History().Devices[0] != "another" {
		t.Fatal("new device not included in history")
	}
}
