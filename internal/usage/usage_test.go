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
	if stats.Periods.AllTime.TotalTokens != 105 || stats.Periods.Today.CostUSD != 1.25 || d.Daily[0].Tokens.Total() != 108 || d.Daily[0].Tokens.Input != 5 || d.Daily[0].Tokens.Unclassified != 100 || d.Nodes[0].AllTimeTokens != 100 {
		t.Fatalf("unexpected history: %+v", d)
	}
}

func TestTouchHubNodesHeartbeatFastPath(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	state := NewState()
	state.Set(BuildStatsFromHub("office", []hubstore.NodeSnapshot{
		{NodeID: "pc", NodeName: "PC", UpdatedAt: t0, LastSeenAt: t0, BurnRate: &hubstore.BurnRate{TokensPerMin: 50, WindowMinutes: 15}},
	}, hubstore.Limits{}, t0))
	changes, unsub := state.Subscribe()
	defer unsub()

	t1 := t0.Add(3 * time.Minute)
	ok := state.TouchHubNodes(hubstore.StreamUpdate{
		HubID: "office",
		Nodes: []hubstore.NodeSnapshot{{
			NodeID: "pc", NodeName: "PC", UpdatedAt: t1, LastSeenAt: t1,
			BurnRate: &hubstore.BurnRate{TokensPerMin: 50, WindowMinutes: 15},
		}},
	}, t1)
	if !ok {
		t.Fatal("expected pure online heartbeat to hit fast path")
	}
	if len(changes) != 0 {
		t.Fatal("pure online heartbeat must not wake subscribers")
	}
	if got := state.Latest().Details.Nodes[0].LastSeenAt; !got.Equal(t1) {
		t.Fatalf("LastSeenAt = %v, want %v", got, t1)
	}
	// RefreshActivity 4 minutes after t1 must still see pc as online.
	state.RefreshActivity(t1.Add(4 * time.Minute))
	if state.Latest().Details.Nodes[0].Status != "online" {
		t.Fatal("touched node unexpectedly aged to stale")
	}
	// A day change must fall back to full rebuild.
	if state.TouchHubNodes(hubstore.StreamUpdate{
		HubID: "office",
		Nodes: []hubstore.NodeSnapshot{{
			NodeID: "pc", NodeName: "PC", UpdatedAt: t1, LastSeenAt: t1,
			Days: map[string]hubstore.DailyUsage{"2026-12-12": {Tokens: hubstore.TokenCounts{Input: 10}}},
		}},
	}, t1) {
		t.Fatal("day change must not take heartbeat fast path")
	}
}
func TestPublicationKeepsAllDatesButOnlySendsTheWidgetTrend(t *testing.T) {
	now := time.Now()
	days := make(map[string]hubstore.DailyUsage)
	for i := range 30 {
		days[now.AddDate(0, 0, -i).Format(time.DateOnly)] = hubstore.DailyUsage{Tokens: hubstore.TokenCounts{Input: 1}}
	}
	s := NewState()
	s.Set(BuildStatsFromHub("root", []hubstore.NodeSnapshot{{NodeID: "pc", Days: days}}, hubstore.Limits{}, now))
	first := s.Publish("")
	repeat := s.Publish(first.HistoryVersion)
	if len(first.History.Dates) != 30 || len(first.Latest.Details.Daily) != 12 || len(s.Latest().Details.Daily) != 30 ||
		repeat.History != nil || repeat.Latest.Details.Daily[11].Date != now.Format(time.DateOnly) {
		t.Fatal("publication lost history or sent a redundant table")
	}
}
