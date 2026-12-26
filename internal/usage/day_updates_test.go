package usage

import (
	"reflect"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

func TestDayUpdatesMatchFullSnapshots(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 50, 0, 0, time.FixedZone("JST", 9*3600))
	const today, earlier, other = "2026-12-31", "2026-12-01", "2026-11-30"
	amount := func(n int64, tool string) hubstore.DailyUsage {
		part := hubstore.Breakdown{Tokens: hubstore.TokenCounts{Input: n, Reasoning: 2, Unclassified: 4}, CostUSD: float64(n) / 4}
		return hubstore.DailyUsage{Tokens: part.Tokens, CostUSD: part.CostUSD, Clients: map[string]hubstore.Breakdown{tool: part}, Models: map[string]hubstore.Breakdown{"m": part}, ClientModels: map[string]map[string]hubstore.Breakdown{tool: {"m": part}}}
	}
	a := map[string]hubstore.DailyUsage{earlier: amount(4, "codex"), other: amount(8, "codex")}
	b := map[string]hubstore.DailyUsage{today: amount(6, "claude")}
	s := hubstore.StreamSnapshot{HubID: "root", Nodes: []hubstore.NodeSnapshot{
		{NodeID: "z", Days: b, LastSeenAt: now, BurnRate: &hubstore.BurnRate{TokensPerMin: 9}},
		{NodeID: "a", Days: a, LastSeenAt: now},
	}}
	var stream DayUpdates
	var results, expected []*Stats
	check := func(date string) {
		t.Helper()
		want := BuildStatsFromSnapshot(s, now)
		got := stream.Build(s, now, date, nil)
		results = append(results, got)
		expected = append(expected, want)
	}
	check("")
	a[today] = amount(3, "codex")
	check(today)
	a[today] = amount(7, "new")
	b[today] = hubstore.DailyUsage{}
	check(today)
	a[earlier] = amount(5, "new")
	check(earlier)
	a[earlier] = amount(11, "codex")
	check(earlier)
	a[other] = amount(12, "codex")
	check(other)
	now = now.Add(15 * time.Minute)
	a[other] = amount(9, "new")
	check(other)
	// Delay the first table read until all replacements have been applied.
	for i, got := range results {
		want := expected[i]
		if !reflect.DeepEqual(got.Periods, want.Periods) || !reflect.DeepEqual(got.Details.Daily, want.Details.Daily) ||
			!reflect.DeepEqual(got.Details.Nodes, want.Details.Nodes) || !reflect.DeepEqual(got.Details.BurnRate, want.Details.BurnRate) ||
			!reflect.DeepEqual(got.Details.History(), want.Details.History()) {
			t.Fatalf("generation %d differs from full aggregation: %+v, want %+v", i, got, want)
		}
	}
}
