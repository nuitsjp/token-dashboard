package notifications

import (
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
