// Package analytics exposes rich multi-node usage analytics, tray summary, and alert history to the UI.
package analytics

import (
	"slices"
	"time"

	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/notifications"
	"token-monitor-turzx/internal/tray"
	"token-monitor-turzx/internal/usage"
)

// View is the Wails-bound snapshot consumed by Dashboard, Quick Popover, and Desktop Widget views.
type View struct {
	Source        string                `json:"source"`
	Ready         bool                  `json:"ready"`
	Periods       usage.Periods         `json:"periods"`
	Limits        usage.Limits          `json:"limits"`
	Details       *usage.Details        `json:"details,omitempty"`
	Tray          tray.Summary          `json:"tray"`
	Notifications []notifications.Event `json:"notifications"`
}

// Service is bound to Wails to serve analytics, tray popover, widget, and alert views.
type Service struct {
	state  *usage.State
	alerts *notifications.Engine
}

func New(state *usage.State, alerts *notifications.Engine) *Service {
	return &Service{state: state, alerts: alerts}
}

// GetConnection omits histories, account limits, URLs and credentials.
func (s *Service) GetConnection() usage.Connection {
	return s.state.Connection()
}

// Dashboard combines the device picker and its filtered results from a single
// generation. Per-device histories stay in Go, outside the widget and tray payloads.
type Dashboard struct {
	Pending string              `json:"pending,omitempty"`
	Source  string              `json:"source"`
	HubID   string              `json:"hubId"`
	Devices []usage.NodeSummary `json:"devices"`
	Stats   *usage.Stats        `json:"stats"`
}

func (s *Service) GetDashboard(hub, device string) Dashboard {
	stats, source, pending := s.state.DashboardSnapshot()
	now := time.Now()
	result := Dashboard{Source: source, Pending: pending}
	if scoped := stats.Scope(hub, device, now); scoped != nil {
		// Scope can return the shared snapshot. Annotate only the dashboard's copy.
		view := *scoped
		view.Limits.Providers = slices.Clone(scoped.Limits.Providers)
		for i := range view.Limits.Providers {
			p := &view.Limits.Providers[i]
			p.Windows = slices.Clone(p.Windows)
			for j, w := range p.Windows {
				p.Windows[j].Tone = display.LimitTone(w, now)
			}
		}
		result.Stats = &view
	}
	if stats != nil && stats.Details != nil {
		result.HubID = stats.Details.HubID
		result.Devices = stats.Details.Nodes
	}
	return result
}

// Get returns the current full analytics snapshot, tray summary, and recent notifications.
func (s *Service) Get() View {
	stats, source := s.state.Snapshot()
	var alerts []notifications.Event
	if s.alerts != nil {
		alerts = s.alerts.History()
	}
	if alerts == nil {
		alerts = []notifications.Event{}
	}
	if stats == nil {
		return View{
			Source:        source,
			Ready:         false,
			Limits:        usage.Limits{Providers: []usage.Provider{}},
			Tray:          tray.Summarize(nil),
			Notifications: alerts,
		}
	}
	return View{
		Source:        source,
		Ready:         true,
		Periods:       stats.Periods,
		Limits:        stats.Limits,
		Details:       stats.Details,
		Tray:          tray.Summarize(stats),
		Notifications: alerts,
	}
}

type WidgetView struct {
	Loading  bool                    `json:"loading,omitempty"` // the first collection is still running
	Tray     tray.Summary            `json:"tray"`
	Plans    []display.ThemeContract `json:"plans"`
	Daily    []usage.DayPoint        `json:"daily"`
	BurnRate *usage.BurnRate         `json:"burnRate,omitempty"`
	Nodes    []usage.NodeSummary     `json:"nodes"`
}

func (s *Service) GetWidget() WidgetView {
	stats, _ := s.state.Snapshot()
	view := WidgetView{Tray: tray.Summarize(stats)}
	if stats == nil {
		// The limits can arrive before the first full history. "cached" is an old snapshot.
		initial, _, pending := s.state.DashboardSnapshot()
		view.Loading = pending != ""
		if initial != nil && pending != "cached" {
			view.Plans = display.WidgetPlans(initial.Limits, time.Now())
		}
	} else {
		view.Plans = display.WidgetPlans(stats.Limits, time.Now())
		if d := stats.Details; d != nil {
			view.Daily = d.Daily[max(0, len(d.Daily)-12):]
			view.BurnRate, view.Nodes = d.BurnRate, d.Nodes
		}
	}
	return view
}

// ClearNotifications empties the in-memory notification history.
func (s *Service) ClearNotifications() {
	if s.alerts != nil {
		s.alerts.Clear()
	}
}
