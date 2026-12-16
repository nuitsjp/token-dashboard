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
