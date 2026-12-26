package usage

import (
	"slices"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

// ConnectionDevice carries only the values the routing diagram displays.
type ConnectionDevice struct {
	Version       string   `json:"version,omitempty"`
	HostedHubID   string   `json:"hostedHubId,omitempty"`
	DisplaySource string   `json:"displaySource,omitempty"`
	NodeID        string   `json:"nodeId"`
	NodeName      string   `json:"nodeName"`
	Via           []string `json:"via,omitempty"`
	Status        string   `json:"status"`
	TodayTokens   int64    `json:"todayTokens"`
	MonthTokens   int64    `json:"monthTokens"`
	AllTimeTokens int64    `json:"allTimeTokens"`
}

// Connection describes the running routes, not the settings being edited.
// An absent result means that the operation has not completed yet.
type Connection struct {
	Upstream           *hubwire.HubIdentity     `json:"upstream,omitempty"`
	HubName            string                   `json:"hubName,omitempty"`
	Hubs               map[string]hubstore.Host `json:"hubs,omitempty"`
	LocalDevices       []ConnectionDevice       `json:"localDevices,omitempty"`
	LocalTodayTokens   *int64                   `json:"localTodayTokens,omitempty"`
	LocalMonthTokens   *int64                   `json:"localMonthTokens,omitempty"`
	LocalAllTimeTokens *int64                   `json:"localAllTimeTokens,omitempty"`
	Source             string                   `json:"source"`
	ReadOK             *bool                    `json:"readOK"`
	CollectOK          *bool                    `json:"collectOK"`
	SendOK             *bool                    `json:"sendOK"`
	ListenOK           *bool                    `json:"listenOK"`
	HubID              string                   `json:"hubId"`
	Devices            []ConnectionDevice       `json:"devices"`
	TodayTokens        *int64                   `json:"todayTokens"`
	MonthTokens        *int64                   `json:"monthTokens"`
	AllTimeTokens      *int64                   `json:"allTimeTokens"`
}

// InvalidateConnection hides the previous destination's data as soon as new
// settings are saved, including while the previous runners are shutting down.
func (s *State) InvalidateConnection() {
	s.mu.Lock()
	s.links = Connection{}
	s.serviceConnection = nil
	s.localDetails = nil
	s.mu.Unlock()
}

// Link changes without new usage must not redraw the display or evaluate alerts.
func (s *State) ConnectionChanged() <-chan struct{} { return s.connectionChanged }

func (s *State) ReadResult(ok bool)    { s.record(&s.links.ReadOK, ok) }
func (s *State) CollectResult(ok bool) { s.record(&s.links.CollectOK, ok) }
func (s *State) SendResult(ok bool)    { s.record(&s.links.SendOK, ok) }
func (s *State) ListenResult(ok bool)  { s.record(&s.links.ListenOK, ok) }

// The parent session is independent of the selected display source.
func (s *State) SetUpstream(hub *hubwire.HubIdentity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links.Source == "" {
		return
	}
	s.links.Upstream = hub
	s.notifyConnectionLocked()
}

func (s *State) record(result **bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links.Source == "" || (*result != nil && **result == ok) {
		return
	}
	// Keep previously returned results immutable.
	value := ok
	*result = &value
	s.notifyConnectionLocked()
}

func (s *State) notifyConnectionLocked() {
	select {
	case s.connectionChanged <- struct{}{}:
	default:
	}
}

// BuildStatsFromSnapshot preserves the Hub's identity separately from its collectors.
func BuildStatsFromSnapshot(snapshot hubstore.StreamSnapshot, now time.Time) *Stats {
	stats := BuildStatsFromHub(snapshot.HubID, snapshot.Nodes, snapshot.Limits, now)
	stats.Details.hubs = hosts(snapshot)
	return stats
}

// BuildStatsFromView reads immutable day maps. Pass the previous stats only
// for updates that leave both device membership and all daily records intact.
func BuildStatsFromView(snapshot hubstore.StreamSnapshot, now time.Time, unchanged *Stats) *Stats {
	stats := buildStats(snapshot.HubID, slices.Clone(snapshot.Nodes), snapshot.Limits, now, unchanged)
	stats.Details.hubs = hosts(snapshot)
	return stats
}

// A relay can appear on several paths. Use its most recently received report.
func hosts(snapshot hubstore.StreamSnapshot) map[string]hubstore.Host {
	result := make(map[string]hubstore.Host)
	if snapshot.HubID == "" {
		return result
	}
	seen := make(map[string]time.Time)
	for _, node := range snapshot.Nodes {
		for id, host := range node.ViaHosts {
			if t, ok := seen[id]; !ok || node.SeenAt().After(t) {
				result[id] = host
				seen[id] = node.SeenAt()
			}
		}
	}
	result[snapshot.HubID] = snapshot.Host
	return result
}

// SetLocalSnapshot keeps local routes visible even when Display is off or
// subscribed upstream. The graph keeps only the three period totals per device.
func (s *State) SetLocalSnapshot(snapshot hubstore.StreamSnapshot) {
	now := time.Now()
	today := now.Format("2006-01-02")
	d := &Details{HubID: snapshot.HubID, hubs: hosts(snapshot)}
	for _, n := range snapshot.Nodes {
		if snapshot.HubID == "" && n.NodeID != snapshot.Host.NodeID {
			continue
		}
		summary := NodeSummary{
			NodeID: n.NodeID, NodeName: n.NodeName, Via: n.Via, version: n.Version, displaySource: n.DisplaySource,
			LastSeenAt: n.SeenAt(),
		}
		for date, day := range n.Days {
			tokens := fromStoreTokens(day.Tokens).TotalWithoutReasoning()
			summary.AllTimeTokens += tokens
			if strings.HasPrefix(date, today[:len("2006-01-")]) {
				summary.MonthTokens += tokens
			}
			if date == today {
				summary.TodayTokens = tokens
			}
		}
		d.Nodes = append(d.Nodes, summary)
	}
	d.updateActivity(now)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links.Source == "" {
		return
	}
	s.localDetails = d
	s.notifyConnectionLocked()
}

func (v *Connection) devices(d *Details) []ConnectionDevice {
	for id, host := range d.hubs {
		v.Hubs[id] = host
	}
	devices := make([]ConnectionDevice, len(d.Nodes))
	for i, n := range d.Nodes {
		device := ConnectionDevice{
			NodeID: n.NodeID, NodeName: n.NodeName, Via: n.Via, Version: n.version, DisplaySource: n.displaySource,
			Status: n.Status, TodayTokens: n.TodayTokens, MonthTokens: n.MonthTokens, AllTimeTokens: n.AllTimeTokens,
		}
		parent := d.HubID
		if len(n.Via) > 0 {
			parent = n.Via[0]
		}
		if host, ok := d.hubs[parent]; ok && host.NodeID == n.NodeID {
			device.HostedHubID = parent
			device.NodeName = host.NodeName
			device.DisplaySource = host.DisplaySource
		}
		devices[i] = device
	}
	return devices
}

func (s *State) Connection() Connection {
	s.mu.Lock()
	if remote := s.serviceConnection; remote != nil {
		s.mu.Unlock()
		return *remote
	}
	view, latest, local := s.links, s.latest, s.localDetails
	s.mu.Unlock()
	if view.Source == "" {
		return view
	}
	view.Hubs = make(map[string]hubstore.Host)
	if latest != nil {
		view.TodayTokens = &latest.Periods.Today.TotalTokens
		view.MonthTokens = &latest.Periods.Month.TotalTokens
		view.AllTimeTokens = &latest.Periods.AllTime.TotalTokens
		if details := latest.Details; details != nil {
			view.HubID = details.HubID
			view.HubName = details.hubs[details.HubID].HubName
			view.Devices = view.devices(details)
		}
	}
	if local != nil {
		view.LocalDevices = view.devices(local)
		var today, month, allTime int64
		for _, n := range local.Nodes {
			today += n.TodayTokens
			month += n.MonthTokens
			allTime += n.AllTimeTokens
		}
		view.LocalTodayTokens = &today
		view.LocalMonthTokens = &month
		view.LocalAllTimeTokens = &allTime
	}
	return view
}
