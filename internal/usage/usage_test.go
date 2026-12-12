package usage

import (
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

func TestHubActivityAgesWithoutUpdates(t *testing.T) {
	now := time.Now()
	state := NewState()
	start := BuildStatsFromHub("office", []hubstore.NodeSnapshot{
		{NodeID: "pc", LastSeenAt: now, BurnRate: &hubstore.BurnRate{TokensPerMin: 100}},
	}, hubstore.Limits{}, now)
	state.Set(start)
	changes, unsubscribe := state.Subscribe()
	defer unsubscribe()
	state.RefreshActivity(now.Add(5 * time.Minute))
	if len(changes) != 0 {
		t.Fatal("unchanged status triggered a redraw")
	}
	state.RefreshActivity(now.Add(6 * time.Minute))
	d := state.Latest().Details
	if len(changes) != 1 || d.Nodes[0].Status != "stale" || d.OnlineNodes != 0 || d.BurnRate != nil {
		t.Fatalf("stale node still contributes to activity: %+v", d)
	}
	state.RefreshActivity(now.Add(31 * time.Minute))
	if state.Latest().Details.Nodes[0].Status != "offline" || start.Details.Nodes[0].Status != "online" {
		t.Fatal("expected an offline node without mutating the original snapshot")
	}
}

func TestHubUnclassifiedHistory(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	hist := hubstore.TokenCounts{Unclassified: 100}
	b := hubstore.Breakdown{Tokens: hist, CostUSD: 1.25}
	day := hubstore.DailyUsage{Tokens: hist, CostUSD: b.CostUSD, Clients: map[string]hubstore.Breakdown{"codex": b}, Models: map[string]hubstore.Breakdown{"model": b}}
	stats := BuildStatsFromHub("hub", []hubstore.NodeSnapshot{
		{NodeID: "a", Days: map[string]hubstore.DailyUsage{"2026-12-12": day}},
		{NodeID: "b", Days: map[string]hubstore.DailyUsage{"2026-12-12": {Tokens: hubstore.TokenCounts{Input: 5, Reasoning: 3}}}},
	}, hubstore.Limits{}, now)
	d := stats.Details
	if stats.Periods.AllTime.TotalTokens != 105 || stats.Periods.Today.CostUSD != 1.25 || d.Tokens.Total() != 108 || d.Tokens.Input != 5 || d.Tokens.Unclassified != 100 || d.Daily[0].Tokens.Unclassified != 100 || d.Models[0].TotalTokens != 100 || d.Clients[0].TotalTokens != 100 || d.Nodes[0].AllTimeTokens != 100 {
		t.Fatalf("unexpected history: %+v", d)
	}
}
