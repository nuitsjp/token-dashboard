package display

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"token-monitor-turzx/internal/usage"
)

func themeProvider(name string, values ...float64) usage.Provider {
	p := usage.Provider{Provider: name, AccountLabel: "Account"}
	for _, value := range values {
		w := usage.Window{Kind: "daily", ShowMeter: true}
		if value >= 0 {
			w.RemainingPercent = &value
		}
		p.Windows = append(p.Windows, w)
	}
	return p
}

func TestWidgetPlansMatchGauges(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	fast := themeProvider("fast", 48)
	fast.Windows[0].ResetsAt = &reset
	plans := WidgetPlans(usage.Limits{Providers: []usage.Provider{
		themeProvider("normal", 85), fast, themeProvider("warning", 40), themeProvider("low", 24), themeProvider("unknown", -1),
	}}, now)
	var got []string
	for _, p := range plans {
		got = append(got, p.Provider+":"+p.Windows[0].Tone)
	}
	want := []string{"low:danger", "warning:warning", "fast:danger", "normal:normal", "unknown:normal"}
	if !reflect.DeepEqual(got, want) || plans[2].Windows[0].ResetText != "1d 0h" {
		t.Fatalf("plans = %+v", plans)
	}
}

// Contracts with a window displayed as 0% follow all others, on the widget and both USB layouts.
func TestDepletedContractsComeLast(t *testing.T) {
	limits := usage.Limits{Providers: []usage.Provider{
		themeProvider("depleted", 0, 90), themeProvider("unknown", -1), themeProvider("normal", 85),
		themeProvider("rounded", 0.4), themeProvider("low", 1),
	}}
	want := []string{"low", "normal", "unknown", "depleted", "rounded"}
	names := func(contracts []ThemeContract) (out []string) {
		for _, c := range contracts {
			out = append(out, c.Provider)
		}
		return out
	}
	data := themeData(&usage.Stats{Limits: limits}, time.Now(), "Hub", 0)
	if got := names(WidgetPlans(limits, time.Now())); !reflect.DeepEqual(got, want) {
		t.Fatalf("widget = %v, want %v", got, want)
	}
	if got := names(data.GaugePanels); !reflect.DeepEqual(got, want) {
		t.Fatalf("gauges = %v, want %v", got, want)
	}
	// Bars stack two contracts per column in the same order.
	var bars []string
	for _, column := range data.BarColumns {
		bars = append(bars, names(column.Contracts)...)
	}
	if !reflect.DeepEqual(bars, want) {
		t.Fatalf("bars = %v, want %v", bars, want)
	}
}

// Nil snapshots must display the selected source's waiting message, without invented statistics.
func TestThemeDataWaiting(t *testing.T) {
	for _, source := range []string{"Hub", "Local"} {
		data := themeData(nil, time.Now(), source, 0)
		want := "Waiting for Hub"
		if source == "Local" {
			want = "Waiting for local usage"
		}
		if data.Available || data.WaitingMessage != want || len(data.Tokens)+len(data.GaugePanels)+len(data.BarColumns) != 0 {
			t.Fatalf("%s: %+v", source, data)
		}
	}
}

// Sorting and packing must keep the most depleted contracts and preserve source order for ties.
func TestThemeDataOrderAndCapacity(t *testing.T) {
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{
		themeProvider("antigravity", 100, 99, 100, 100), themeProvider("claude", 48, 82), themeProvider("codex", 87),
		themeProvider("cursor", 95, 71, 100), themeProvider("unknown", -1), themeProvider("opencode", 100, 97, 89),
		themeProvider("copilot", 42), themeProvider("grok", 87),
	}}}
	data := themeData(stats, time.Now(), "Hub", 0)
	var barNames [][]string
	for _, column := range data.BarColumns {
		var names []string
		rows := 0
		for _, contract := range column.Contracts {
			names = append(names, contract.Provider)
			rows += len(contract.Windows)
		}
		if rows > 4 || len(column.Contracts) > 2 {
			t.Fatalf("overfull column: %+v", column)
		}
		barNames = append(barNames, names)
	}
	wantBars := [][]string{{"copilot", "claude"}, {"cursor", "codex"}, {"grok", "opencode"}, {"antigravity"}}
	if !reflect.DeepEqual(barNames, wantBars) {
		t.Fatalf("bars = %v, want %v", barNames, wantBars)
	}
	var panelNames []string
	for _, panel := range data.GaugePanels {
		panelNames = append(panelNames, panel.Provider)
	}
	wantPanels := []string{"copilot", "claude", "cursor", "codex", "grok", "unknown"}
	if !reflect.DeepEqual(panelNames, wantPanels) {
		t.Fatalf("gauges = %v, want %v", panelNames, wantPanels)
	}
}

// Hiding the lowest window must change both layouts without modifying the shared snapshot.
func TestThemeDataAfterHiddenSelection(t *testing.T) {
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{
		themeProvider("claude", 10, 80), themeProvider("codex", 40),
	}}}
	stats.Limits.Providers[0].Windows[0].Label = "Session"
	stats.Limits.Providers[0].Windows[1].Label = "Weekly"
	hidden := map[string]bool{windowKey(stats.Limits.Providers[0], stats.Limits.Providers[0].Windows[0]): true}
	data := themeData(withoutHidden(stats, hidden), time.Now(), "Hub", 0)
	if data.GaugePanels[0].Provider != "codex" || data.BarColumns[0].Contracts[0].Provider != "codex" {
		t.Fatalf("hidden lowest value still affects order: %+v", data)
	}
	claude := data.GaugePanels[1]
	if len(claude.Circles) != 1 || claude.Circles[0].Double || claude.Circles[0].Windows[0].Label != "Weekly" {
		t.Fatalf("hidden window still drawn: %+v", claude)
	}
	if len(stats.Limits.Providers[0].Windows) != 2 {
		t.Fatal("shared snapshot was mutated")
	}
}

// A group pairs shorter and longer windows, while distinct model groups retain their names.
func TestThemeDataDoubleWindowsAndGroups(t *testing.T) {
	p := themeProvider("Claude", 70, 60, 50, 1)
	p.PlanLabel = "Max"
	p.Windows[0].Kind, p.Windows[0].Label = "weekly", "Model A Weekly"
	p.Windows[1].Kind, p.Windows[1].Label = "session", "Model A Session"
	p.Windows[2].Kind, p.Windows[2].Label = "daily", "Model B Daily"
	p.Windows[3].ShowMeter = false
	data := themeData(&usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{p}}}, time.Now(), "Hub", 0)
	panel := data.GaugePanels[0]
	if panel.Span != 2 || panel.Plan != "Max" || panel.Icon != "/assets/agents/claude.png" {
		t.Fatalf("panel: %+v", panel)
	}
	a, b := panel.Circles[0], panel.Circles[1]
	if a.Name != "Model A" || !a.Double || !a.ShowName || a.Windows[0].DurationLabel != "5h" || a.Windows[1].DurationLabel != "7d" {
		t.Fatalf("paired windows: %+v", a)
	}
	if b.Name != "Model B" || b.Double || !b.ShowName || len(data.BarColumns[0].Contracts[0].Windows) != 3 {
		t.Fatalf("distinct group or unmetered window: %+v", data)
	}
}

// Missing reports remain unknown, and pace warnings must survive conversion into CSS tones.
func TestThemeDataUnknownAndPace(t *testing.T) {
	now := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	p := themeProvider("unknown-provider", -1, 60, 20)
	reset := now.Add(24 * time.Hour)
	p.Windows[1].ResetsAt = &reset
	data := themeData(&usage.Stats{
		Periods: usage.Periods{Today: usage.Period{TotalTokens: 1234567, CostUSD: 12.34}},
		Limits:  usage.Limits{Providers: []usage.Provider{p}},
	}, now, "Hub", 0)
	windows := data.BarColumns[0].Contracts[0].Windows
	if windows[0].HasRemaining || windows[0].RemainingPercent != nil || windows[0].PercentText != "—" || windows[0].ResetText != "—" || windows[0].BarResetText != "" || windows[0].Label != "daily" {
		t.Fatalf("unknown report: %+v", windows[0])
	}
	if windows[1].Tone != "warning" || windows[1].PercentText != "60%" || windows[1].ResetText != "1d 0h" || windows[2].Tone != "danger" {
		t.Fatalf("pace/remaining state: %+v", windows)
	}
	if data.GaugePanels[0].Icon != "" || data.GaugePanels[0].Circles[0].ShowName {
		t.Fatalf("unknown icon/single group: %+v", data.GaugePanels[0])
	}
	if data.Tokens[0].TokensText != "1,234,567" || data.Tokens[0].CostText != "$12.34" || data.Tokens[0].TokensFontSize != 42 {
		t.Fatalf("tokens: %+v", data.Tokens)
	}
}

// The two styles retain their existing rounding, while SVG fills stay in the track.
func TestThemeDataRoundingAndFillBounds(t *testing.T) {
	p := themeProvider("claude", 72.5, 120, -1)
	data := themeData(&usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{p}}}, time.Now(), "Hub", 0)
	if got := data.GaugePanels[0].Circles[0].Windows[0].PercentText; got != "73%" {
		t.Fatalf("gauge rounding: %s", got)
	}
	if got := data.BarColumns[0].Contracts[0].Windows[0].PercentText; got != "72%" {
		t.Fatalf("bar rounding: %s", got)
	}
	if got := *data.BarColumns[0].Contracts[0].Windows[1].RemainingPercent; got != 100 {
		t.Fatalf("SVG fill outside its track: %v", got)
	}
	if got := *p.Windows[1].RemainingPercent; got != 120 {
		t.Fatalf("shared report changed: %v", got)
	}
}

// Contracts that do not fit the first page fill the later pages in order; the first page is what is
// drawn without cycling, and a page past the end falls back to the first.
func TestThemeDataPages(t *testing.T) {
	var providers []usage.Provider
	for i := range 10 { // 2 windows each: two contracts per bar column, four columns, so 8 per page
		providers = append(providers, themeProvider(fmt.Sprintf("p%d", i), float64(10+i), 50))
	}
	stats := &usage.Stats{Limits: usage.Limits{Providers: providers}}
	first := themeData(stats, time.Now(), "Hub", 0)
	second := themeData(stats, time.Now(), "Hub", 1)
	if first.BarPages != 2 || len(first.BarColumns) != 4 || first.BarColumns[0].Contracts[0].Provider != "p0" {
		t.Fatalf("first bar page: pages=%d %+v", first.BarPages, first.BarColumns)
	}
	if len(second.BarColumns) != 1 || len(second.BarColumns[0].Contracts) != 2 || second.BarColumns[0].Contracts[0].Provider != "p8" {
		t.Fatalf("second bar page: %+v", second.BarColumns)
	}
	if again := themeData(stats, time.Now(), "Hub", 2); again.BarColumns[0].Contracts[0].Provider != "p0" {
		t.Fatalf("page past the end: %+v", again.BarColumns)
	}
	if first.GaugePages < 2 || len(second.GaugePanels) == 0 || second.GaugePanels[0].Provider == first.GaugePanels[0].Provider {
		t.Fatalf("gauge pages: %d, %+v / %+v", first.GaugePages, first.GaugePanels, second.GaugePanels)
	}
}

func TestSharedLimitSelectionAcrossAccounts(t *testing.T) {
	stats := &usage.Stats{}
	for i, plan := range []string{"Team", "Team", "Pro"} {
		p := themeProvider("Cursor", float64(10+i))
		p.AccountLabel = fmt.Sprint(i)
		p.PlanLabel = plan
		p.Windows[0].Label = "Other Models"
		stats.Limits.Providers = append(stats.Limits.Providers, p)
	}
	key := "Cursor\x1fTeam\x1fOther Models"
	cards, widget := WidgetLimits(stats, []string{key})
	usb := withoutHidden(stats, map[string]bool{key: true}).Limits.Providers
	if len(cards) != 2 || cards[0].Windows[0].Shown || len(widget.Providers) != 1 || widget.Providers[0].PlanLabel != "Pro" || len(usb[0].Windows) != 0 || len(usb[1].Windows) != 0 || len(usb[2].Windows) != 1 {
		t.Fatalf("cards=%v widget=%v usb=%v", cards, widget, usb)
	}
}

func TestLimitSelectionBeforeHistory(t *testing.T) {
	state := usage.NewState()
	service := Service{State: state, Hidden: func() ([]string, error) { return nil, nil }}
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{themeProvider("Codex", 45)}}}
	for pending, want := range map[string]int{"cached": 0, "periods": 1} {
		state.SetInitial(stats, pending)
		if got, err := service.Limits(); err != nil || len(got) != want {
			t.Fatalf("%s: contracts=%v, error=%v", pending, got, err)
		}
	}
}
