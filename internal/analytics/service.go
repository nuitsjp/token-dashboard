// Package analytics exposes rich multi-node usage analytics, tray summary, and alert history to the UI.
package analytics

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/notifications"
	"token-monitor-turzx/internal/tray"
	"token-monitor-turzx/internal/usage"
)

// View serves the tray popover and notifications without sending dashboard history.
type View struct {
	Limits        usage.Limits          `json:"limits"`
	Tray          tray.Summary          `json:"tray"`
	Notifications []notifications.Event `json:"notifications"`
}

// Service is bound to Wails to serve analytics, tray popover, widget, and alert views.
type Service struct {
	WidgetHiddenLimits func() ([]string, error)
	state              *usage.State
	alerts             *notifications.Engine

	// The single immutable table last sent to the dashboard. A different
	// caller or a cancelled request may have a different base version.
	historyMu      sync.Mutex
	historyVersion string
	history        *usage.History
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
	Pending        string              `json:"pending,omitempty"`
	Source         string              `json:"source"`
	Ready          bool                `json:"ready"`
	HubID          string              `json:"hubId"`
	Periods        usage.Periods       `json:"periods"`
	HubNames       map[string]string   `json:"hubNames"`
	Devices        []usage.NodeSummary `json:"devices"`
	HistoryVersion string              `json:"historyVersion,omitempty"`
	History        *usage.History      `json:"history,omitempty"`
	HistoryPatch   *HistoryPatch       `json:"historyPatch,omitempty"`
}

// HistoryPatch replaces a contiguous range of rows in the requested version.
// Dictionary indexes are only reusable when all four dictionaries match.
type HistoryPatch struct {
	Start  int           `json:"start"`
	Remove int           `json:"remove"`
	Rows   [][12]float64 `json:"rows"`
}

func changedRows(old, next *usage.History) *HistoryPatch {
	if !slices.Equal(old.Dates, next.Dates) || !slices.Equal(old.Devices, next.Devices) ||
		!slices.Equal(old.Tools, next.Tools) || !slices.Equal(old.Models, next.Models) {
		return nil
	}
	a, b := old.Rows, next.Rows
	first, endA, endB := 0, len(a), len(b)
	for first < min(endA, endB) && a[first] == b[first] {
		first++
	}
	for first < min(endA, endB) && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	if first == 0 && endB == len(b) {
		return nil
	}
	return &HistoryPatch{Start: first, Remove: endA - first, Rows: b[first:endB]}
}

// ReleaseHistory drops the comparison base when the main window goes away.
func ReleaseHistory(s *Service) {
	s.historyMu.Lock()
	s.historyVersion, s.history = "", nil
	s.historyMu.Unlock()
}

func (s *Service) GetDashboard(knownHistory string) Dashboard {
	stats, source, pending := s.state.DashboardSnapshot()
	result := Dashboard{Source: source, Pending: pending, Ready: stats != nil}
	if stats == nil {
		ReleaseHistory(s)
		return result
	}
	result.Periods = stats.Periods
	if d := stats.Details; d != nil {
		result.HubID, result.Devices, result.HistoryVersion = d.HubID, d.Nodes, d.HistoryVersion()
	}

	current := stats.Details.History()
	s.historyMu.Lock()
	if result.HistoryVersion != knownHistory && current != nil {
		if knownHistory == s.historyVersion && s.history != nil {
			result.HistoryPatch = changedRows(s.history, current)
		}
		if result.HistoryPatch == nil {
			result.History = current
		}
	}
	s.historyVersion, s.history = result.HistoryVersion, current
	s.historyMu.Unlock()
	result.HubNames = make(map[string]string)
	for id, host := range s.state.Connection().Hubs {
		if name := cmp.Or(host.HubName, host.NodeName); name != "" {
			result.HubNames[id] = name
		}
	}
	return result
}

func (s *Service) Get() View {
	stats := s.state.Latest()
	var alerts []notifications.Event
	if s.alerts != nil {
		alerts = s.alerts.History()
	}
	if alerts == nil {
		alerts = []notifications.Event{}
	}
	limits := usage.Limits{Providers: []usage.Provider{}}
	if stats != nil {
		limits = stats.Limits
	}
	return View{
		Limits:        limits,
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
			view.Daily = d.WidgetDaily()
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
