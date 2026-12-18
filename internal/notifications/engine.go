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
	Silent    bool      `json:"-"`
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // limit_warn | limit_critical | limit_reset | daily_cost | node_offline
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Severity  string    `json:"severity"` // info | warn | critical
	CreatedAt time.Time `json:"createdAt"`
}

// Engine tracks alert state transitions to prevent duplicate firing and records notification history.
type Engine struct {
	mu      sync.Mutex
	deliver func(Event)
	logger  *slog.Logger
	history []Event
	seq     uint64
	path    string
	state   alertState
}

func New(deliver func(Event), logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		deliver: deliver,
		logger:  logger,
		state:   newState(),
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
			Silent:    !cfg.SoundEnabled,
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

	dirty := false
	for _, sample := range uniqueLimits(stats.Limits) {
		key, rem, label := sample.key, sample.remaining, sample.label
		prev := e.state.Limits[key]
		sampleReset := int64(0)
		if sample.resetsAt != nil {
			sampleReset = sample.resetsAt.UTC().Unix()
		}
		// Ignore an unscheduled recovery reading (resetsAt == nil) before the previously
		// observed reset time, so an unused quota from another node cannot trigger a false reset.
		if prev.ResetsAt > 0 && sampleReset == 0 && rem >= 95 && now.UTC().Unix() < prev.ResetsAt-60 {
			continue
		}
		next := prev
		if cfg.NotifyReset && prev.BelowReset && rem >= 99.5 {
			record("limit_reset", "info", "Usage limit reset", fmt.Sprintf("%s is back to 100%% remaining.", label))
		}
		next.BelowReset = rem < 95
		switch {
		case rem <= float64(cfg.LimitCriticalPercent):
			if !prev.Critical {
				record("limit_critical", "critical", "Usage limit critical", fmt.Sprintf("%s has %.0f%% remaining.", label, math.Round(rem)))
			}
			next.Critical, next.Warn = true, true
		case rem <= float64(cfg.LimitWarnPercent):
			if !prev.Warn {
				record("limit_warn", "warn", "Usage limit low", fmt.Sprintf("%s has %.0f%% remaining.", label, math.Round(rem)))
			}
			next.Warn = true
		}
		if rem > float64(cfg.LimitCriticalPercent)+5 || rem >= 99.5 {
			next.Critical = false
		}
		if (rem > float64(cfg.LimitWarnPercent)+5 && rem > float64(cfg.LimitCriticalPercent)) || rem >= 99.5 {
			next.Warn = false
		}
		if !next.BelowReset && !next.Warn && !next.Critical {
			next.ResetsAt = 0
		} else if sampleReset > 0 {
			next.ResetsAt = sampleReset
		}
		if next != prev {
			dirty = true
			if next == (limitState{}) {
				delete(e.state.Limits, key)
			} else {
				e.state.Limits[key] = next
			}
		}
	}

	// 2. Daily cost budget threshold.
	today := now.Format("2006-01-02")
	if cfg.DailyCostLimitUSD > 0 && stats.Periods.Today.CostUSD >= cfg.DailyCostLimitUSD {
		if e.state.CostDay != today {
			record("daily_cost", "warn", "Daily cost budget exceeded",
				fmt.Sprintf("Today's estimated cost reached $%.2f (limit $%.2f).", stats.Periods.Today.CostUSD, cfg.DailyCostLimitUSD))
			e.state.CostDay = today
			dirty = true
		}
	}

	// 3. Node offline detection.
	if cfg.NodeOfflineMinutes > 0 && stats.Details != nil {
		threshold := time.Duration(cfg.NodeOfflineMinutes) * time.Minute
		for _, n := range stats.Details.Nodes {
			if n.NodeID == "local" || n.LastSeenAt.IsZero() {
				continue
			}
			key := stateKey(n.NodeID)
			age := now.Sub(n.LastSeenAt)
			if age >= threshold {
				if !e.state.Offline[key] {
					name := n.NodeName
					if name == "" {
						name = n.NodeID
					}
					record("node_offline", "warn", "Node offline",
						fmt.Sprintf("%s has not reported for %d minutes.", name, int(age.Minutes())))
					e.state.Offline[key] = true
					dirty = true
				}
			} else if e.state.Offline[key] {
				delete(e.state.Offline, key)
				dirty = true
			}
		}
	}
	if dirty {
		e.saveState()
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

type limitSample struct {
	key, label string
	remaining  float64
	resetsAt   *time.Time
}

// One reading per quota per evaluation. A duplicate reporting 100% must not
// rearm an alert for a depleted window in the same snapshot.
func uniqueLimits(limits usage.Limits) []limitSample {
	var samples []limitSample
	index := make(map[string]int)
	for _, p := range limits.Providers {
		for _, w := range p.Windows {
			rem, ok := remainingOf(w)
			if !ok || !w.ShowMeter {
				continue
			}
			key := stateKey(p.Provider, p.AccountLabel, p.PlanLabel, w.Kind, w.Label)
			if i, found := index[key]; found {
				if rem < samples[i].remaining {
					samples[i].remaining = rem
					samples[i].resetsAt = w.ResetsAt
				} else if rem == samples[i].remaining && samples[i].resetsAt == nil && w.ResetsAt != nil {
					samples[i].resetsAt = w.ResetsAt
				}
				continue
			}
			index[key] = len(samples)
			samples = append(samples, limitSample{key, formatLimitLabel(p, w), rem, w.ResetsAt})
		}
	}
	return samples
}
