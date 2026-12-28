package fleet

import (
	"context"
	"maps"
	"reflect"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

// Parent is assigned by the accepting Hub, not by the connecting device.
type DeviceRoute struct {
	Parent    string `json:"parent,omitempty"`
	Collector bool   `json:"collector"`
	Upload    bool   `json:"upload"`
	Display   bool   `json:"display"`
	Stream    bool   `json:"stream"`
}

// The root and upload-only relays start a new read scope. Subscribing relays
// forward the shared totals without recomputing them from a smaller subtree.
func (m *Manager) watchDiagram() {
	if m.stopDiagram != nil {
		m.stopDiagram()
		m.stopDiagram = nil
	}
	m.history, m.totals = nil, nil
	store := m.cfg.Store
	if m.cfg.HubID == "" || store == nil || (m.cfg.Parent && m.self.Route.Stream) {
		return
	}
	ctx, stop := context.WithCancel(m.ctx)
	m.stopDiagram = stop
	snapshot, updates, unsubscribe := store.Subscribe()
	m.history, m.totals = diagram(snapshot)
	go func() {
		defer unsubscribe()
		for {
			now := time.Now()
			midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
			select {
			case <-ctx.Done():
				return
			case <-time.After(midnight.Sub(now)):
			case _, ok := <-updates:
				if !ok {
					return
				}
			}
			history, totals := diagram(store.ReadOnlySnapshot())
			m.mu.Lock()
			if ctx.Err() == nil && (!maps.Equal(m.totals, totals) || !reflect.DeepEqual(m.history, history)) {
				m.history, m.totals = history, totals
				m.publish()
			}
			m.mu.Unlock()
		}
	}()
}

// The stored path runs from the nearest relay to the root. Count each collector
// once at every Hub on that path, including a Hub's own collector.
func diagram(s hubstore.StreamSnapshot) (map[string]Device, map[string]hubstore.PeriodTotals) {
	root := "hub:" + s.HubID
	history := make(map[string]Device)
	totals := map[string]hubstore.PeriodTotals{root: {}}
	latest := make(map[string]time.Time)
	today := s.GeneratedAt.Local().Format("2006-01-02")
	for _, n := range s.Nodes {
		id := "node:" + n.NodeID
		t := n.PeriodTotals(today)
		totals[id] = t
		totals[root] = addTotals(totals[root], t)
		parent := root
		hosted := n.NodeID == s.Host.NodeID
		for i := len(n.Via) - 1; i >= 0; i-- {
			hubID := n.Via[i]
			key := "hub:" + hubID
			totals[key] = addTotals(totals[key], t)
			h := n.ViaHosts[hubID]
			hosted = hosted || h.NodeID == n.NodeID
			if seen, ok := latest[key]; !ok || n.SeenAt().After(seen) {
				latest[key] = n.SeenAt()
				history[key] = Device{ID: key, HubID: hubID, NodeID: h.NodeID, Name: h.NodeName, Version: h.Version, Role: "Relay Hub", State: "offline",
					Route: &DeviceRoute{Parent: parent, Collector: h.CollectorEnabled, Upload: true, Display: h.DisplaySource != "", Stream: h.DisplaySource == "parent"}}
			}
			parent = key
		}
		if !hosted {
			history[id] = Device{ID: id, NodeID: n.NodeID, Name: n.NodeName, Version: n.Version, Role: "Collector", State: "offline",
				Route: &DeviceRoute{Parent: parent, Collector: true, Upload: true, Display: n.DisplaySource != "", Stream: n.DisplaySource == "parent"}}
		}
	}
	return history, totals
}

func addTotals(a, b hubstore.PeriodTotals) hubstore.PeriodTotals {
	return hubstore.PeriodTotals{Today: a.Today + b.Today, Month: a.Month + b.Month, All: a.All + b.All}
}
