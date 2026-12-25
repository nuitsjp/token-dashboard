// Package analytics exposes rich multi-node usage analytics, tray summary, and alert history to the UI.
package analytics

import (
	"cmp"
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
	WidgetHiddenLimits func() ([]string, error)
	state              *usage.State
	alerts             *notifications.Engine
}

func New(state *usage.State, alerts *notifications.Engine) *Service {
	return &Service{state: state, alerts: alerts}
}

// GetConnection omits histories, account limits, URLs and credentials.
func (s *Service) GetConnection() usage.Connection {
	return s.state.Connection()
}

// Dashboard is everything the analysis screen shows, from a single generation. The screen
// filters and regroups History itself. Limits stay in the widget column.
type Dashboard struct {
	Pending  string              `json:"pending,omitempty"`
	Source   string              `json:"source"`
	Ready    bool                `json:"ready"`
	HubID    string              `json:"hubId"`
	Periods  usage.Periods       `json:"periods"`
	HubNames map[string]string   `json:"hubNames"`
	Devices  []usage.NodeSummary `json:"devices"`
	History  *usage.History      `json:"history,omitempty"`
}

func (s *Service) GetDashboard() Dashboard {
	stats, source, pending := s.state.DashboardSnapshot()
	result := Dashboard{Source: source, Pending: pending, Ready: stats != nil}
	if stats == nil {
		return result
	}
	result.Periods = stats.Periods
	if d := stats.Details; d != nil {
		result.HubID, result.Devices, result.History = d.HubID, d.Nodes, d.History()
	}
	result.HubNames = make(map[string]string)
	for id, host := range s.state.Connection().Hubs {
		if name := cmp.Or(host.HubName, host.NodeName); name != "" {
			result.HubNames[id] = name
		}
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
	Contracts   []display.LimitContract `json:"contracts"`
	LimitsError string                  `json:"limitsError,omitempty"`
	Loading     bool                    `json:"loading,omitempty"` // the first collection is still running
	Tray        tray.Summary            `json:"tray"`
	Plans       []display.ThemeContract `json:"plans"`
	Daily       []usage.DayPoint        `json:"daily"`
	BurnRate    *usage.BurnRate         `json:"burnRate,omitempty"`
	Nodes       []usage.NodeSummary     `json:"nodes"`
}

func (s *Service) GetWidget() WidgetView {
	stats, _ := s.state.Snapshot()
	view := WidgetView{Tray: tray.Summarize(stats)}
	if stats == nil {
		// The limits can arrive before the first full history. "cached" is an old snapshot.
		initial, _, pending := s.state.DashboardSnapshot()
		view.Loading = pending != ""
		if pending != "cached" {
			stats = initial
		}
	} else {
		if d := stats.Details; d != nil {
			view.Daily = d.Daily[max(0, len(d.Daily)-12):]
			view.BurnRate, view.Nodes = d.BurnRate, d.Nodes
		}
	}
	if stats != nil {
		var hidden []string
		if s.WidgetHiddenLimits != nil {
			var err error
			hidden, err = s.WidgetHiddenLimits()
			if err != nil {
				view.LimitsError = "Could not read widget settings."
				return view
			}
		}
		contracts, visible := display.WidgetLimits(stats, hidden)
		view.Contracts = contracts
		view.Plans = display.WidgetPlans(visible, time.Now())
	}
	return view
}

// ClearNotifications empties the in-memory notification history.
func (s *Service) ClearNotifications() {
	if s.alerts != nil {
		s.alerts.Clear()
	}
}
