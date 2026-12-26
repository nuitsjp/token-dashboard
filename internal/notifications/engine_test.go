package notifications

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/usage"
)

func fptr(v float64) *float64 { return &v }

func TestEngineLimitWarnCriticalResetCostAndOffline(t *testing.T) {
	var delivered []Event
	eng := New(func(ev Event) { delivered = append(delivered, ev) }, nil)
	cfg := settings.NotificationConfig{
		Enabled:              true,
		LimitWarnPercent:     20,
		LimitCriticalPercent: 5,
		NotifyReset:          true,
		DailyCostLimitUSD:    10.0,
		NodeOfflineMinutes:   10,
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

	makeStats := func(rem float64, cost float64, nodeLastSeen time.Time) *usage.Stats {
		return &usage.Stats{
			Periods: usage.Periods{Today: usage.Period{TotalTokens: 1000, CostUSD: cost}},
			Limits: usage.Limits{Providers: []usage.Provider{{
				Provider: "claude", AccountLabel: "u@example.com",
				Windows: []usage.Window{{Kind: "session", Label: "5-hour", ShowMeter: true, RemainingPercent: fptr(rem)}},
			}}},
			Details: &usage.Details{
				Nodes: []usage.NodeSummary{{NodeID: "work-win-b", NodeName: "Work B", LastSeenAt: nodeLastSeen}},
			},
		}
	}

	// 1. Trigger warn (18%), daily cost ($12), and node offline (15m ago).
	fired := eng.Evaluate(makeStats(18, 12.0, now.Add(-15*time.Minute)), cfg, now)
	if len(fired) != 3 {
		t.Fatalf("expected 3 events (warn, cost, offline), got %+v", fired)
	}

	// 2. Same state must not re-fire duplicates.
	if again := eng.Evaluate(makeStats(18, 13.0, now.Add(-16*time.Minute)), cfg, now.Add(time.Minute)); len(again) != 0 {
		t.Fatalf("expected 0 duplicate events, got %+v", again)
	}

	// 3. Drop to critical (4%) -> fires limit_critical.
	crit := eng.Evaluate(makeStats(4, 13.0, now.Add(-16*time.Minute)), cfg, now.Add(2*time.Minute))
	if len(crit) != 1 || crit[0].Kind != "limit_critical" {
		t.Fatalf("expected limit_critical, got %+v", crit)
	}

	// 4. Reset back to 100% -> fires limit_reset.
	reset := eng.Evaluate(makeStats(100, 13.0, now.Add(2*time.Minute)), cfg, now.Add(3*time.Minute))
	if len(reset) != 1 || reset[0].Kind != "limit_reset" {
		t.Fatalf("expected limit_reset, got %+v", reset)
	}

	if len(eng.History()) != 5 || len(delivered) != 5 {
		t.Fatalf("expected 5 total events, history=%d delivered=%d", len(eng.History()), len(delivered))
	}
}

func TestDuplicateQuotaAndRestart(t *testing.T) {
	cfg := settings.NotificationConfig{Enabled: true, LimitWarnPercent: 20, LimitCriticalPercent: 5, NotifyReset: true}
	path := filepath.Join(t.TempDir(), "state.json")
	e := Open(path, nil, nil)
	evaluate := func(want string, values ...float64) {
		t.Helper()
		stats := &usage.Stats{}
		for _, v := range values {
			stats.Limits.Providers = append(stats.Limits.Providers, usage.Provider{Provider: "Antigravity", Windows: []usage.Window{{Kind: "weekly", Label: "weekly", ShowMeter: true, RemainingPercent: fptr(v)}}})
		}
		got := e.Evaluate(stats, cfg, time.Now())
		if want == "" && len(got) == 0 {
			return
		}
		if len(got) != 1 || got[0].Kind != want || got[0].Silent == cfg.SoundEnabled {
			t.Fatalf("want %q for %v, got %+v", want, values, got)
		}
	}
	evaluate("limit_warn", 12.836, 100)
	evaluate("", 100, 12.836)
	evaluate("", 12.836, 100)
	e.Clear()
	e = Open(path, nil, nil)
	evaluate("", 13, 100)
	cfg.SoundEnabled = true
	evaluate("limit_critical", 100, 4, 13)
	e = Open(path, nil, nil)
	evaluate("", 4, 100)
	evaluate("limit_reset", 100, 100)
	evaluate("", 100)
	cfg.NotifyReset = false
	evaluate("limit_warn", 100, 13)
	evaluate("", 13, 100)
	evaluate("", 22)
	evaluate("", 13)
	evaluate("", 100)
	evaluate("limit_warn", 13)
}

func TestSuppressionDoesNotExposeIdentityOrMixAccounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	now := time.Now()
	cfg := settings.NotificationConfig{Enabled: true, LimitWarnPercent: 20, LimitCriticalPercent: 5, DailyCostLimitUSD: 1, NodeOfflineMinutes: 10}
	stats := &usage.Stats{Details: &usage.Details{Nodes: []usage.NodeSummary{{NodeID: "private-pc", LastSeenAt: now.Add(-time.Hour)}}}}
	stats.Periods.Today.CostUSD = 2
	for _, account := range []string{"personal@example.org", "work@example.org"} {
		stats.Limits.Providers = append(stats.Limits.Providers, usage.Provider{Provider: "Antigravity", AccountLabel: account, Windows: []usage.Window{{Kind: "weekly", ShowMeter: true, UsedPercent: fptr(87)}}})
	}
	if got := Open(path, nil, nil).Evaluate(stats, cfg, now); len(got) != 4 {
		t.Fatalf("got %v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "example.org") || strings.Contains(string(raw), "private-pc") {
		t.Fatalf("state leaked identity or was missing: %v", err)
	}
	e := Open(path, nil, nil)
	if len(e.History()) != 0 || len(e.Evaluate(stats, cfg, now)) != 0 {
		t.Fatal("history or events repeated")
	}
	stats.Details.Nodes[0].LastSeenAt = now
	e.Evaluate(stats, cfg, now)
	if got := Open(path, nil, nil).Evaluate(stats, cfg, now.AddDate(0, 0, 1)); len(got) != 2 {
		t.Fatalf("new day and new outage should rearm: %v", got)
	}
}

func TestResetGuardIgnoresUnscheduledRecoveryBeforeResetsAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := settings.NotificationConfig{
		Enabled:              true,
		LimitWarnPercent:     20,
		LimitCriticalPercent: 5,
		NotifyReset:          true,
	}
	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	resetsAt := now.Add(time.Hour) // 22:00:00Z

	makeStats := func(rem float64, reset *time.Time) *usage.Stats {
		return &usage.Stats{
			Limits: usage.Limits{Providers: []usage.Provider{{
				Provider: "Antigravity", AccountLabel: "",
				Windows: []usage.Window{{Kind: "session", Label: "5h", ShowMeter: true, RemainingPercent: fptr(rem), ResetsAt: reset}},
			}}},
		}
	}

	e := Open(path, nil, nil)
	// Depleted with scheduled reset time -> fires warn and records BelowReset + ResetsAt.
	if got := e.Evaluate(makeStats(15, &resetsAt), cfg, now); len(got) != 1 || got[0].Kind != "limit_warn" {
		t.Fatalf("expected limit_warn, got %+v", got)
	}

	// Reopen from disk to ensure ResetsAt persists across restarts.
	e = Open(path, nil, nil)

	// Unscheduled 100% (resetsAt == nil) 30 minutes before resetsAt must NOT fire reset or clear warn.
	if got := e.Evaluate(makeStats(100, nil), cfg, now.Add(30*time.Minute)); len(got) != 0 {
		t.Fatalf("expected spurious unscheduled 100%% to be ignored, got %+v", got)
	}
	// Returning to 15% must NOT re-fire warn because the spurious 100% did not clear state.
	if got := e.Evaluate(makeStats(15, &resetsAt), cfg, now.Add(31*time.Minute)); len(got) != 0 {
		t.Fatalf("expected warn state to remain suppressed, got %+v", got)
	}

	// Once resetsAt is reached (within 1 min skew), unscheduled 100% fires limit_reset once.
	if got := e.Evaluate(makeStats(100, nil), cfg, resetsAt); len(got) != 1 || got[0].Kind != "limit_reset" {
		t.Fatalf("expected limit_reset at resetsAt, got %+v", got)
	}
	// Subsequent 100% does not re-fire.
	if got := e.Evaluate(makeStats(100, nil), cfg, resetsAt.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("expected no duplicate reset, got %+v", got)
	}

	// A recovery carrying a new scheduled resetsAt fires even before the previous resetsAt.
	nextReset := resetsAt.Add(5 * time.Hour)
	if got := e.Evaluate(makeStats(70, &nextReset), cfg, resetsAt.Add(10*time.Minute)); len(got) != 0 {
		t.Fatalf("expected no event at 70%%, got %+v", got)
	}
	newerReset := nextReset.Add(5 * time.Hour)
	if got := e.Evaluate(makeStats(100, &newerReset), cfg, resetsAt.Add(20*time.Minute)); len(got) != 1 || got[0].Kind != "limit_reset" {
		t.Fatalf("expected limit_reset when a new resetsAt is present, got %+v", got)
	}
}

func TestQuotaIdentityAndReadingsFollowAccountChanges(t *testing.T) {
	e := New(nil, nil)
	cfg := settings.NotificationConfig{Enabled: true, LimitWarnPercent: 20, LimitCriticalPercent: 5}
	stats := &usage.Stats{Limits: usage.Limits{Providers: []usage.Provider{{
		Provider: "p", Windows: []usage.Window{{Label: "week", ShowMeter: true, RemainingPercent: fptr(15)}},
	}}}}
	for _, account := range []string{"first", "second"} {
		stats.Limits.Providers[0].AccountLabel = account
		events := e.Evaluate(stats, cfg, time.Now())
		if len(events) != 1 || !strings.Contains(events[0].Body, account) {
			t.Fatalf("expected a separate warning for %s, got %v", account, events)
		}
	}
	stats.Limits.Providers[0].Windows[0].RemainingPercent = fptr(3)
	if events := e.Evaluate(stats, cfg, time.Now()); len(events) != 1 || events[0].Kind != "limit_critical" {
		t.Fatalf("missed new reading: %v", events)
	}
}
