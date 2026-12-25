package analytics

import (
	"reflect"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/usage"
)

func TestDashboardDropsInitialLocalDataOnSourceChange(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	state.SetInitial(&usage.Stats{}, "limits")
	if got := api.GetDashboard(); !got.Ready || got.Pending != "limits" || api.Get().Ready {
		t.Fatal("only Dashboard should see the initial periods")
	}
	state.SetSource("Hub")
	if got := api.GetDashboard(); got.Ready || got.Pending != "" || got.Source != "Hub" {
		t.Fatal("local data persisted after switching to Hub")
	}
}

func TestDashboardSendsAStableHistoryOfEveryDevice(t *testing.T) {
	now := time.Now()
	date := now.Format(time.DateOnly)
	b := hubstore.Breakdown{Tokens: hubstore.TokenCounts{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, Reasoning: 5, Unclassified: 6}, CostUSD: 7}
	node := func(id string) hubstore.NodeSnapshot {
		return hubstore.NodeSnapshot{NodeID: id, LastSeenAt: now, BurnRate: &hubstore.BurnRate{TokensPerMin: 9}, Days: map[string]hubstore.DailyUsage{date: {
			Tokens: b.Tokens, CostUSD: b.CostUSD,
			Clients: map[string]hubstore.Breakdown{"codex": b}, Models: map[string]hubstore.Breakdown{"gpt": b},
		}}}
	}
	nodes := []hubstore.NodeSnapshot{node("b"), node("a")}
	state := usage.NewState()
	api := New(state, nil)
	if got := api.GetDashboard(); got.Ready || got.History != nil {
		t.Fatal("waiting for data showed a result")
	}
	state.SetSource("Hub")
	state.Set(usage.BuildStatsFromSnapshot(hubstore.StreamSnapshot{HubID: "root", Host: hubstore.Host{HubName: "Home", NodeName: "PC"}, Nodes: nodes}, now))
	// The next receiver update must not mutate the previous snapshot.
	nodes[0].Days[date] = hubstore.DailyUsage{}
	// The desktop receives the records from the background service separately from the stats.
	sent, connection := state.Publish(), state.Connection()
	received := usage.NewState()
	received.Receive(&sent, &connection)
	for _, api := range []*Service{api, New(received, nil)} {
		got := api.GetDashboard()
		want := [][]float64{{0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7}, {0, 1, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7}}
		if got.HubID != "root" || got.HubNames["root"] != "Home" || len(got.Devices) != 2 || got.Devices[0].BurnRate.TokensPerMin != 9 ||
			!reflect.DeepEqual(got.History.Devices, []string{"a", "b"}) || !reflect.DeepEqual(got.History.Rows, want) {
			t.Fatalf("unexpected history: %+v", got)
		}
	}
}

func TestWidgetShowsOneCardPerContractAndOneRowPerLimit(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	api.WidgetHiddenLimits = func() ([]string, error) {
		return []string{"Cursor\x1fTeam\x1fCursor Models"}, nil
	}
	reset := time.Now().Add(9 * 24 * time.Hour)
	window := func(label string, percent float64) usage.Window {
		return usage.Window{Label: label, ShowMeter: true, RemainingPercent: &percent}
	}
	lowest := window("Other Models", 0)
	lowest.ResetsAt = &reset
	state.Set(&usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{
		{Provider: "Cursor", PlanLabel: "Team", AccountLabel: "a", Windows: []usage.Window{window("Other Models", 25), window("Cursor Models", 99)}},
		{Provider: "Cursor", PlanLabel: "Team", AccountLabel: "b", Windows: []usage.Window{lowest, window("Extra", 60)}},
		{Provider: "Cursor", PlanLabel: "Pro", Windows: []usage.Window{window("Other Models", 50)}},
		{Provider: "Grok Bot", PlanLabel: "Grok Bot Plan", Windows: []usage.Window{window("Weekly", 100)}},
		{Provider: "Grok Bot", PlanLabel: "Grok Bot Plan", Windows: []usage.Window{window("Weekly", 100)}},
	}}})
	view := api.GetWidget()
	if len(view.Contracts) != 3 || len(view.Plans) != 3 {
		t.Fatalf("General has %d contracts, widget has %d cards, want 3 each", len(view.Contracts), len(view.Plans))
	}
	team, pro, grok := view.Plans[0], view.Plans[1], view.Plans[2]
	if team.Plan != "Team" || len(team.Windows) != 2 || team.Windows[0].Label != "Other Models" ||
		team.Windows[0].PercentText != "0%" || team.Windows[0].ResetText == "—" || team.Windows[1].Label != "Extra" {
		t.Fatalf("unexpected merged Team limits: %+v", team)
	}
	if pro.Plan != "Pro" || len(pro.Windows) != 1 || grok.Provider != "Grok Bot" || len(grok.Windows) != 1 {
		t.Fatalf("unexpected remaining contracts: %+v", view.Plans[1:])
	}
}

func TestWidgetHidesMergedLimitAcrossAccounts(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	api.WidgetHiddenLimits = func() ([]string, error) {
		return []string{"Cursor\x1fPro\x1fMonthly"}, nil
	}
	provider := func(account string, remaining float64) usage.Provider {
		return usage.Provider{Provider: "Cursor", PlanLabel: "Pro", AccountLabel: account,
			Windows: []usage.Window{{Label: "Monthly", ShowMeter: true, RemainingPercent: &remaining}}}
	}
	for _, remaining := range []float64{10, 90} {
		state.Set(&usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{
			provider("first", remaining), provider("second", 50),
		}}})
		view := api.GetWidget()
		if len(view.Plans) != 0 || len(view.Contracts) != 1 || len(view.Contracts[0].Windows) != 1 || view.Contracts[0].Windows[0].Shown {
			t.Fatalf("unexpected widget selection: %+v", view)
		}
		if len(state.Latest().Limits.Providers[0].Windows) != 1 {
			t.Fatal("widget selection changed the shared limits")
		}
	}
}

func TestWidgetColorsLimitsWithoutChangingSnapshot(t *testing.T) {
	state := usage.NewState()
	api := New(state, nil)
	percent := 45.0
	reset := time.Now().Add(5 * time.Hour)
	state.Set(&usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{{
		Provider: "Codex",
		Windows:  []usage.Window{{Kind: "session", ShowMeter: true, RemainingPercent: &percent, ResetsAt: &reset}},
	}}}})

	// Even with 45% left, spending over half of a fresh window is critical.
	if tone := api.GetWidget().Plans[0].Windows[0].Tone; tone != "danger" {
		t.Fatalf("widget tone %q", tone)
	}
	if state.Latest().Limits.Providers[0].Windows[0].Tone != "" {
		t.Fatal("widget changed the shared snapshot")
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
