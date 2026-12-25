package display

import (
	"cmp"
	"slices"
	"strings"

	"token-monitor-turzx/internal/usage"
)

// LimitWindow is one window in the Usage Limits list of the window.
type LimitWindow struct {
	// Key identifies the window across redraws.
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	RemainingPercent *float64 `json:"remainingPercent"`
	Shown            bool     `json:"shown"`
	// Keep the selected reading's reset time and pace information for widget rendering.
	reading *usage.Window
}

// LimitContract groups windows by provider and plan. When the same provider+plan appears with
// different account labels (e.g. from different nodes), they are merged into one contract and the
// distinct labels are listed in AccountLabels.
type LimitContract struct {
	Provider      string        `json:"provider"`
	Plan          string        `json:"plan"`
	AccountLabels []string      `json:"accountLabels"`
	Windows       []LimitWindow `json:"windows"`
}

// windowKey identifies a window by provider, account, kind and label. The unit separator cannot
// appear in a label.
func windowKey(p usage.Provider, w usage.Window) string {
	return strings.Join([]string{p.Provider, p.AccountLabel, w.Kind, w.Label}, "\x1f")
}

// contractsOf groups providers by (provider, plan) so the same account reported with different
// labels appears as one card. Windows with the same name are deduplicated, keeping the lower
// remaining percent.
func contractsOf(stats *usage.Stats, hidden map[string]bool, keyOf func(usage.Provider, usage.Window) string) []LimitContract {
	if stats == nil {
		return []LimitContract{}
	}
	type groupKey struct{ provider, plan string }
	indices := map[groupKey]int{}
	out := []LimitContract{}

	for _, p := range stats.Limits.Providers {
		plan := p.PlanLabel
		if plan == "" {
			plan = p.AccountLabel
		}
		gk := groupKey{p.Provider, plan}
		idx, exists := indices[gk]
		if !exists {
			idx = len(out)
			indices[gk] = idx
			out = append(out, LimitContract{Provider: p.Provider, Plan: plan})
		}
		c := &out[idx]
		if label := p.AccountLabel; label != "" && !slices.Contains(c.AccountLabels, label) {
			c.AccountLabels = append(c.AccountLabels, label)
		}
		for i, w := range p.Windows {
			if !w.ShowMeter {
				continue
			}
			key := keyOf(p, w)
			name := w.Label
			if name == "" {
				name = w.Kind
			}
			lw := LimitWindow{Key: key, Name: name, RemainingPercent: w.RemainingPercent, Shown: !hidden[key], reading: &p.Windows[i]}
			merged := false
			for i, existing := range c.Windows {
				if existing.Name == name {
					if ptrLess(lw.RemainingPercent, existing.RemainingPercent) {
						c.Windows[i] = lw
					}
					merged = true
					break
				}
			}
			if !merged {
				c.Windows = append(c.Windows, lw)
			}
		}
	}
	// Remove contracts that ended up with no visible windows.
	return slices.DeleteFunc(out, func(c LimitContract) bool { return len(c.Windows) == 0 })
}

func ptrLess(a, b *float64) bool {
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	return *a < *b
}

// The widget selects the named row in a contract, even when a different
// account supplies the lowest remaining percentage on the next refresh.
func widgetKey(p usage.Provider, w usage.Window) string {
	return strings.Join([]string{p.Provider, cmp.Or(p.PlanLabel, p.AccountLabel), cmp.Or(w.Label, w.Kind)}, "\x1f")
}

func WidgetLimits(stats *usage.Stats, keys []string) ([]LimitContract, usage.Limits) {
	hidden := make(map[string]bool, len(keys))
	for _, key := range keys {
		hidden[key] = true
	}
	contracts := contractsOf(stats, hidden, widgetKey)
	var visible usage.Limits
	for _, contract := range contracts {
		p := usage.Provider{Provider: contract.Provider, PlanLabel: contract.Plan}
		for _, w := range contract.Windows {
			if w.Shown {
				p.Windows = append(p.Windows, *w.reading)
			}
		}
		if len(p.Windows) > 0 {
			visible.Providers = append(visible.Providers, p)
		}
	}
	return contracts, visible
}

// withoutHidden returns stats as if the hidden windows had not been reported. It copies what it
// changes because the latest stats are shared with the reader.
func withoutHidden(stats *usage.Stats, hidden map[string]bool) *usage.Stats {
	if stats == nil || len(hidden) == 0 {
		return stats
	}
	out := *stats
	out.Limits.Providers = nil
	for _, p := range stats.Limits.Providers {
		p.Windows = slices.DeleteFunc(slices.Clone(p.Windows), func(w usage.Window) bool { return hidden[windowKey(p, w)] })
		out.Limits.Providers = append(out.Limits.Providers, p)
	}
	return &out
}
