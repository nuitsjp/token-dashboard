// Package notifications evaluates usage alert rules and delivers Windows native toast notifications.
package notifications

import (
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/usage"
)

const maxHistory = 50

// Event represents a triggered alert notification.
type Event struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // limit_warn | limit_critical | limit_reset | daily_cost | node_offline
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Severity  string    `json:"severity"` // info | warn | critical
	CreatedAt time.Time `json:"createdAt"`
}

// Engine tracks alert state transitions to prevent duplicate firing and records notification history.
type Engine struct {
	mu           sync.Mutex
	deliver      func(Event)
	logger       *slog.Logger
	history      []Event
	seq          uint64
	lastRem      map[string]float64
	warnFired    map[string]bool
	critFired    map[string]bool
	costFiredDay string
	nodeOffline  map[string]bool
}

func New(deliver func(Event), logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		deliver:     deliver,
		logger:      logger,
		lastRem:     make(map[string]float64),
		warnFired:   make(map[string]bool),
		critFired:   make(map[string]bool),
		nodeOffline: make(map[string]bool),
	}
}

// Evaluate checks all enabled rules against stats and delivers any newly triggered events.
func (e *Engine) Evaluate(stats *usage.Stats, cfg settings.NotificationConfig, now time.Time) []Event {
	if stats == nil || !cfg.Enabled {
		return nil
	}
	var fired []Event

	e.mu.Lock()
	record := func(kind, severity, title, body string) {
		e.seq++
		ev := Event{
			ID:        fmt.Sprintf("ntf-%d", e.seq),
			Kind:      kind,
			Severity:  severity,
			Title:     title,
			Body:      body,
			CreatedAt: now.UTC(),
		}
		fired = append(fired, ev)
		e.history = append([]Event{ev}, e.history...)
		if len(e.history) > maxHistory {
			e.history = e.history[:maxHistory]
		}
	}

	// 1. Usage limit threshold & 100% reset recovery rules.
	for _, p := range stats.Limits.Providers {
		for _, w := range p.Windows {
			if !w.ShowMeter {
				continue
			}
			rem, ok := remainingOf(w)
			if !ok {
				continue
			}
			key := p.Provider + "\x1f" + p.AccountLabel + "\x1f" + w.Kind + "\x1f" + w.Label
			label := formatLimitLabel(p, w)

			if prev, hadPrev := e.lastRem[key]; hadPrev {
				if cfg.NotifyReset && prev < 95.0 && rem >= 99.5 {
					record("limit_reset", "info", "Usage limit reset", fmt.Sprintf("%s is back to 100%% remaining.", label))
					e.warnFired[key] = false
					e.critFired[key] = false
				}
			}
			e.lastRem[key] = rem

			if rem <= float64(cfg.LimitCriticalPercent) {
				if !e.critFired[key] {
					record("limit_critical", "critical", "Usage limit critical", fmt.Sprintf("%s has %.0f%% remaining.", label, math.Round(rem)))
					e.critFired[key] = true
					e.warnFired[key] = true
				}
			} else if rem <= float64(cfg.LimitWarnPercent) {
				if !e.warnFired[key] {
					record("limit_warn", "warn", "Usage limit low", fmt.Sprintf("%s has %.0f%% remaining.", label, math.Round(rem)))
					e.warnFired[key] = true
				}
				if rem > float64(cfg.LimitCriticalPercent)+5 {
					e.critFired[key] = false
				}
			} else {
				if rem > float64(cfg.LimitWarnPercent)+5 {
					e.warnFired[key] = false
				}
				if rem > float64(cfg.LimitCriticalPercent)+5 {
					e.critFired[key] = false
				}
			}
		}
	}

	// 2. Daily cost budget threshold.
	today := now.Format("2006-01-02")
	if cfg.DailyCostLimitUSD > 0 && stats.Periods.Today.CostUSD >= cfg.DailyCostLimitUSD {
		if e.costFiredDay != today {
			record("daily_cost", "warn", "Daily cost budget exceeded",
				fmt.Sprintf("Today's estimated cost reached $%.2f (limit $%.2f).", stats.Periods.Today.CostUSD, cfg.DailyCostLimitUSD))
			e.costFiredDay = today
		}
	}

	// 3. Node offline detection.
	if cfg.NodeOfflineMinutes > 0 && stats.Details != nil {
		threshold := time.Duration(cfg.NodeOfflineMinutes) * time.Minute
		for _, n := range stats.Details.Nodes {
			if n.NodeID == "local" || n.LastSeenAt.IsZero() {
				continue
			}
			age := now.Sub(n.LastSeenAt)
			if age >= threshold {
				if !e.nodeOffline[n.NodeID] {
					name := n.NodeName
					if name == "" {
						name = n.NodeID
					}
					record("node_offline", "warn", "Node offline",
						fmt.Sprintf("%s has not reported for %d minutes.", name, int(age.Minutes())))
					e.nodeOffline[n.NodeID] = true
				}
			} else {
				e.nodeOffline[n.NodeID] = false
			}
		}
	}
	e.mu.Unlock()

	for _, ev := range fired {
		e.logger.Info("notification_triggered", "kind", ev.Kind, "severity", ev.Severity)
		if e.deliver != nil {
			e.deliver(ev)
		}
	}
	return fired
}

// History returns recent triggered events newest-first.
func (e *Engine) History() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Event, len(e.history))
	copy(out, e.history)
	return out
}

// Clear removes stored notification history.
func (e *Engine) Clear() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.history = nil
}

func remainingOf(w usage.Window) (float64, bool) {
	if w.RemainingPercent != nil {
		return *w.RemainingPercent, true
	}
	if w.UsedPercent != nil {
		return 100.0 - *w.UsedPercent, true
	}
	return 0, false
}

func formatLimitLabel(p usage.Provider, w usage.Window) string {
	name := p.Provider
	if p.AccountLabel != "" {
		name += " (" + p.AccountLabel + ")"
	}
	if w.Label != "" {
		name += " " + w.Label
	}
	return name
}
