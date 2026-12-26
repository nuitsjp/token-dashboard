package localusage

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/tokscale"
	"token-monitor-turzx/internal/usage"
)

func TestInitialDashboardDoesNotPublishPartialUsage(t *testing.T) {
	for _, first := range []string{"periods", "limits"} {
		t.Run(first, func(t *testing.T) {
			state := usage.NewState()
			events, cancel := state.Subscribe()
			defer cancel()
			l := loop{r: &Reader{state: state}}
			periods := &usage.Periods{Today: usage.Period{TotalTokens: 42}}
			limits := &usage.Limits{Providers: []usage.Provider{{Provider: "Codex"}}}
			if first == "periods" {
				l.periods = periods
			} else {
				l.limits = limits
			}
			l.publish()
			got, source, pending := state.DashboardSnapshot()
			if got == nil || source != "Local" || state.Latest() != nil || len(events) != 1 || len(state.Changed()) != 0 {
				t.Fatal("initial data must refresh only the dashboard")
			}
			if first == "periods" && (pending != "limits" || got.Periods.Today.TotalTokens != 42) ||
				first == "limits" && (pending != "periods" || len(got.Limits.Providers) != 1) {
				t.Fatalf("incorrect first result: %+v, pending %q", got, pending)
			}
			<-events
			l.periods, l.limits = periods, limits
			l.publish()
			got, _, pending = state.DashboardSnapshot()
			if pending != "" || got != state.Latest() || got.Periods.Today.TotalTokens != 42 || len(got.Limits.Providers) != 1 || len(events) != 1 {
				t.Fatal("full data did not replace the initial result")
			}
		})
	}
}

func TestDashboardPreviewIsLocalAndTemporary(t *testing.T) {
	now := time.Now()
	path := t.TempDir() + "/dashboard-summary.json"
	periods := usage.Periods{Today: usage.Period{TotalTokens: 123, CostUSD: 1, ClientBreakdown: &usage.ClientBreakdown{Clients: map[string]int64{"tool": 123}}}}
	if err := saveSummary(path, periods, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSummary(path, now.AddDate(0, 0, 1)); ok {
		t.Fatal("yesterday displayed as today")
	}
	saved, ok := readSummary(path, now)
	if !ok || saved.Today.TotalTokens != 123 || saved.Today.ClientBreakdown != nil || periods.Today.ClientBreakdown == nil {
		t.Fatal("snapshot must contain totals only")
	}
	for _, stage := range []string{"cached", "today"} {
		state := usage.NewState()
		l := loop{r: &Reader{state: state}, preview: saved, pending: stage}
		l.publish()
		l.limits = &usage.Limits{Providers: []usage.Provider{{Provider: "Codex"}}}
		l.publish()
		got, _, pending := state.DashboardSnapshot()
		if pending != stage || got.Periods.Today.TotalTokens != 123 || len(got.Limits.Providers) != 1 || state.Latest() != nil || len(state.Changed()) != 0 {
			t.Fatal("incorrect partial state", stage)
		}
		l.periods = &usage.Periods{Today: usage.Period{TotalTokens: 456}}
		l.publish()
		if got, _, pending := state.DashboardSnapshot(); pending != "" || got.Periods.Today.TotalTokens != 456 || got != state.Latest() {
			t.Fatal("preview not replaced", stage)
		}
	}
}

func TestConvertTokscalePeriods(t *testing.T) {
	const input = `{"contributions": [
  {"date": "2026-08-31", "totals": {"cost": 113.25}, "tokenBreakdown": {"input": 9000, "output": 18000, "cacheRead": 27000, "cacheWrite": 36000, "reasoning": 5}},
  {"date": "2026-09-01", "totals": {"cost": 11.25}, "tokenBreakdown": {"input": 900, "output": 1800, "cacheRead": 2700, "cacheWrite": 3600, "reasoning": 5}},
  {"date": "2026-09-28", "totals": {"cost": 1.25}, "tokenBreakdown": {"input": 101, "output": 202, "cacheRead": 303, "cacheWrite": 404, "reasoning": 5}}
]}`
	var raw tokscale.Graph
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		t.Fatal(err)
	}
	got := convertGraph(raw, time.Date(2026, 9, 28, 12, 0, 0, 0, time.Local))
	cases := []struct {
		name string
		got  usage.Period
		want int64
		cost float64
	}{
		{name: "today", got: got.Today, want: 1010, cost: 1.25},
		{name: "month", got: got.Month, want: 10010, cost: 12.5},
		{name: "all", got: got.AllTime, want: 100010, cost: 125.75},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got.TotalTokens != tc.want || tc.got.CostUSD != tc.cost {
				t.Fatalf("period = %+v, want tokens %d and cost %v", tc.got, tc.want, tc.cost)
			}
		})
	}
}

func TestServiceAttributionPreservesMissingZeroAndExcludesReasoning(t *testing.T) {
	var raw tokscale.Graph
	if err := json.Unmarshal([]byte(`{"contributions":[
 {"date":"2026-09-28","totals":{"cost":99},"clients":[{"client":"claude","tokens":{"input":10,"reasoning":999},"cost":0},{"client":"codex","cost":1.25}]},
 {"date":"2026-09-01","clients":[{"client":"claude","tokens":{"input":100},"cost":2}]},
 {"date":"2026-08-31","clients":[{"client":"claude","tokens":{"input":1000},"cost":3}]}]}`), &raw); err != nil {
		t.Fatal(err)
	}
	periods := convertGraph(raw, time.Date(2026, 9, 28, 12, 0, 0, 0, time.Local))
	for i, period := range []usage.Period{periods.Today, periods.Month, periods.AllTime} {
		if got, want := period.Clients["claude"], []int64{10, 110, 1110}[i]; got != want {
			t.Fatalf("period %d Claude tokens = %d, want %d", i, got, want)
		}
		if _, reported := period.Clients["codex"]; reported {
			t.Fatal("missing tokens became reported zero")
		}
	}
	if cost, reported := periods.Today.ClientCosts["claude"]; !reported || cost != 0 {
		t.Fatal("reported zero cost was lost")
	}
	if periods.Today.ClientCosts["codex"] != 1.25 {
		t.Fatal("cost-only attribution was lost")
	}
}

func TestModelsStayWithTheirToolAfterAMerge(t *testing.T) {
	raw := []byte(`{"contributions":[{"date":"2026-09-28","totals":{"cost":6},"tokenBreakdown":{"input":60},"clients":[
 {"client":"cursor","modelId":"shared","tokens":{"input":10},"cost":1},
 {"client":"claude","modelId":"shared","tokens":{"input":20},"cost":2},
 {"client":"claude","modelId":"own","tokens":{"input":30},"cost":3}]}]}`)
	days, byClient, _, err := parseGraphByClientBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	day := days["2026-09-28"]
	if got := day.ClientModels; got["cursor"]["shared"].CostUSD != 1 || got["claude"]["shared"].Tokens.Input != 20 || len(got["claude"]) != 2 {
		t.Fatalf("models of each tool: %+v", got)
	}
	if merged := (tokscale.ClientDays{}).Replace(map[string]hubstore.DailyUsage{}, byClient, []string{"cursor", "claude"}, "")["2026-09-28"]; !merged.Equal(day) {
		t.Fatalf("merge changed the day: %+v", merged)
	}
}

func TestConvertTokscaleQuotas(t *testing.T) {
	const input = `[
  {
    "provider": "OpenAI",
    "plan": "Plus",
    "email": "user@example.com",
    "metrics": [
      {"label": "5-hour", "used_percent": 23.5, "remaining_percent": 76.5, "resets_at": "2026-09-28T12:34:56Z"},
      {"label": "weekly", "resets_at": "2026-10-02"}
    ]
  }
]`
	var raw []provider
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		t.Fatal(err)
	}
	got, err := convertProviders(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Providers) != 1 {
		t.Fatalf("providers = %+v", got.Providers)
	}
	p := got.Providers[0]
	if p.Provider != "OpenAI" || p.PlanLabel != "Plus" || p.AccountLabel != "user@example.com" || len(p.Windows) != 2 {
		t.Fatalf("provider = %+v", p)
	}

	window := p.Windows[0]
	if !window.ShowMeter || window.UsedPercent == nil || *window.UsedPercent != 23.5 || window.RemainingPercent == nil || *window.RemainingPercent != 76.5 {
		t.Fatalf("meter window = %+v", window)
	}
	wantReset := time.Date(2026, 9, 28, 12, 34, 56, 0, time.UTC)
	if window.ResetsAt == nil || !window.ResetsAt.Equal(wantReset) {
		t.Fatalf("RFC3339 reset = %v, want %v", window.ResetsAt, wantReset)
	}

	window = p.Windows[1]
	if window.ShowMeter || window.UsedPercent != nil || window.RemainingPercent != nil {
		t.Fatalf("unmetered window = %+v", window)
	}
	wantDateOnlyReset := time.Date(2026, 10, 2, 0, 0, 0, 0, time.Local)
	if window.ResetsAt == nil || !window.ResetsAt.Equal(wantDateOnlyReset) {
		t.Fatalf("date-only reset = %v, want %v", window.ResetsAt, wantDateOnlyReset)
	}
}

func TestConvertTokscaleQuotasUsesAccountFallback(t *testing.T) {
	const input = `[
  {"provider": "Antigravity", "account": {"id": "gemini-models", "label": "Gemini Models"}, "email": null, "metrics": [{"label": "5h", "remaining_percent": 76.5}]},
  {"provider": "Antigravity", "account": {"id": "claude-and-gpt-models"}, "email": null, "metrics": [{"label": "5h", "remaining_percent": 100}]},
  {"provider": "Codex", "account": {"id": "acct-1", "label": "Personal"}, "email": "u@example.com", "metrics": [{"label": "5h", "remaining_percent": 80}]}
]`
	var raw []provider
	if err := json.Unmarshal([]byte(input), &raw); err != nil {
		t.Fatal(err)
	}
	got, err := convertProviders(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Gemini Models", "claude-and-gpt-models", "u@example.com"}
	if len(got.Providers) != len(want) {
		t.Fatalf("providers = %+v", got.Providers)
	}
	for i, w := range want {
		if got.Providers[i].AccountLabel != w {
			t.Fatalf("provider[%d].AccountLabel = %q, want %q", i, got.Providers[i].AccountLabel, w)
		}
	}
}

func TestCountAgainJustAfterMidnight(t *testing.T) {
	cases := []struct{ now, want time.Time }{
		{time.Date(2026, 9, 30, 23, 59, 0, 0, time.Local), time.Date(2026, 10, 1, 0, 0, 1, 0, time.Local)},
		{time.Date(2026, 12, 31, 0, 0, 0, 0, time.Local), time.Date(2027, 1, 1, 0, 0, 1, 0, time.Local)},
	}
	for _, tc := range cases {
		if got := tc.now.Add(untilMidnight(tc.now)); !got.Equal(tc.want) {
			t.Fatalf("after %v, count again at %v, want %v", tc.now, got, tc.want)
		}
	}
}

func TestMergeLimitsKeepsProvidersThatTheReadLacks(t *testing.T) {
	percent := func(v float64) *float64 { return &v }
	claude := usage.Provider{Provider: "Claude", Windows: []usage.Window{{Kind: "session", ShowMeter: true, RemainingPercent: percent(83)}}}
	codex := usage.Provider{Provider: "Codex", Windows: []usage.Window{{Kind: "weekly", ShowMeter: true, RemainingPercent: percent(95)}}}
	first := usage.Limits{Providers: []usage.Provider{claude, codex}}
	if got := mergeLimits(nil, first); !reflect.DeepEqual(got, first) {
		t.Fatalf("first read = %+v", got)
	}
	// A read that skips Claude, for example by its rate limit, keeps Claude's last values.
	skipped := usage.Limits{Providers: []usage.Provider{{Provider: "Codex", Windows: []usage.Window{{Kind: "weekly", ShowMeter: true, RemainingPercent: percent(94)}}}}}
	kept := mergeLimits(&first, skipped)
	if len(kept.Providers) != 2 || kept.Providers[0].Provider != "Codex" || *kept.Providers[0].Windows[0].RemainingPercent != 94 ||
		kept.Providers[1].Provider != "Claude" || *kept.Providers[1].Windows[0].RemainingPercent != 83 {
		t.Fatalf("after a skipped provider = %+v", kept)
	}
	// When Claude is read again, its new values replace the kept ones.
	back := usage.Limits{Providers: []usage.Provider{{Provider: "Claude", Windows: []usage.Window{{Kind: "session", ShowMeter: true, RemainingPercent: percent(80)}}}, skipped.Providers[0]}}
	again := mergeLimits(&kept, back)
	if len(again.Providers) != 2 || *again.Providers[0].Windows[0].RemainingPercent != 80 {
		t.Fatalf("after the provider returned = %+v", again)
	}
}
