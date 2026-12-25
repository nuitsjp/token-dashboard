package analytics

import (
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/usage"
)

func TestDashboardDropsInitialLocalDataOnSourceChange(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	state.SetInitial(&usage.Stats{}, "limits")
	if got := api.GetDashboard("", ""); got.Stats == nil || got.Pending != "limits" || api.Get().Ready {
		t.Fatal("only Dashboard should see the initial periods")
	}
	state.SetSource("Hub")
	if got := api.GetDashboard("", ""); got.Stats != nil || got.Pending != "" || got.Source != "Hub" {
		t.Fatal("local data persisted after switching to Hub")
	}
}

func TestDashboardScopesAreIndependentAndKeepHistory(t *testing.T) {
	now := time.Now()
	date := now.Format(time.DateOnly)
	node := func(id string, input int64, via ...string) hubstore.NodeSnapshot {
		return hubstore.NodeSnapshot{
			NodeID: id, Via: via, LastSeenAt: now,
			LimitsUpdatedAt: &now, Limits: &hubstore.Limits{Providers: []hubstore.ProviderLimit{{Provider: id}}},
			BurnRate: &hubstore.BurnRate{TokensPerMin: float64(input)},
			Days: map[string]hubstore.DailyUsage{
				date: {
					Tokens: hubstore.TokenCounts{Input: input, Unclassified: 10, Reasoning: 1}, CostUSD: float64(input),
					Clients: map[string]hubstore.Breakdown{id: {Tokens: hubstore.TokenCounts{Input: input}}},
					Models:  map[string]hubstore.Breakdown{id: {Tokens: hubstore.TokenCounts{Input: input}}},
				},
			},
		}
	}
	nodes := []hubstore.NodeSnapshot{node("a", 1), node("b", 2, "main"), node("c", 3, "lab", "main")}
	state := usage.NewState()
	api := New(state, nil)
	if api.GetDashboard("", "").Stats != nil {
		t.Fatal("waiting for data showed a result")
	}
	state.Set(usage.BuildStatsFromHub("root", nodes, hubstore.Limits{}, now))
	// The next receiver update must not mutate the previous snapshot.
	nodes[2].Days[date] = hubstore.DailyUsage{}
	for _, test := range []struct {
		hub, device string
		want        int64
		count       int
	}{
		{"", "", 36, 3}, {"root", "", 11, 1}, {"main", "", 25, 2}, {"lab", "", 13, 1},
		{"", "b", 12, 1}, {"main", "c", 13, 1}, {"lab", "b", 0, 0}, {"missing", "", 0, 0},
	} {
		result := api.GetDashboard(test.hub, test.device)
		got := result.Stats
		if len(result.Devices) != 3 || result.HubID != "root" {
			t.Fatalf("scope changed the picker: %+v", result)
		}
		if test.count == 0 {
			if got != nil {
				t.Errorf("expected no data for %q / %q", test.hub, test.device)
			}
			continue
		}
		if got == nil || got.Periods.AllTime.TotalTokens != test.want || got.Details.TotalNodes != test.count ||
			len(got.Details.Models) != test.count || len(got.Details.Clients) != test.count ||
			got.Details.Daily[0].Tokens.TotalWithoutReasoning() != test.want ||
			got.Details.BurnRate.TokensPerMin != float64(test.want-int64(10*test.count)) ||
			got.Periods.AllTime.CostUSD != got.Details.BurnRate.TokensPerMin {
			t.Errorf("incorrect scope %q / %q: %+v", test.hub, test.device, got)
		}
		if test.count < 3 && (len(got.Limits.Providers) != test.count || got.Limits.Providers[0].Provider != got.Details.Nodes[0].NodeID) {
			t.Errorf("limits leaked across scopes: %+v", got.Limits)
		}
	}
}

func TestDashboardAndWidgetShareLimitColorsWithoutChangingSnapshot(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	percent := 45.0
	reset := time.Now().Add(5 * time.Hour)
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{{
		Provider: "Codex",
		Windows:  []usage.Window{{Kind: "session", ShowMeter: true, RemainingPercent: &percent, ResetsAt: &reset}},
	}}}}
	state.Set(stats)

	// Even with 45% left, spending over half of a fresh window is critical.
	window := api.GetDashboard("", "").Stats.Limits.Providers[0].Windows[0]
	widget := api.GetWidget().Plans[0].Windows[0]
	if window.Tone != "danger" || window.Tone != widget.Tone {
		t.Fatalf("dashboard %q, widget %q", window.Tone, widget.Tone)
	}
	if state.Latest().Limits.Providers[0].Windows[0].Tone != "" {
		t.Fatal("dashboard changed the shared snapshot")
	}
}

func TestWidgetShowsLimitsBeforeTheHistory(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	percent := 45.0
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{{
		Provider: "Codex", Windows: []usage.Window{{Kind: "session", ShowMeter: true, RemainingPercent: &percent}},
	}}}}
	for _, test := range []struct {
		stats   *usage.Stats
		pending string
		plans   int
	}{{nil, "periods", 0}, {stats, "periods", 1}, {stats, "cached", 0}, {&usage.Stats{}, "limits", 0}} {
		state.SetInitial(test.stats, test.pending)
		if got := api.GetWidget(); !got.Loading || len(got.Plans) != test.plans {
			t.Errorf("%s: %+v", test.pending, got)
		}
	}
	state.Set(stats)
	if got := api.GetWidget(); got.Loading || len(got.Plans) != 1 {
		t.Errorf("complete: %+v", got)
	}
}
