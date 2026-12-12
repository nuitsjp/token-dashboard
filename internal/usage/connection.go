package usage

// ConnectionDevice carries only the values the routing diagram displays.
type ConnectionDevice struct {
	NodeID      string   `json:"nodeId"`
	NodeName    string   `json:"nodeName"`
	Via         []string `json:"via,omitempty"`
	Status      string   `json:"status"`
	TodayTokens int64    `json:"todayTokens"`
}

// Connection describes the running routes, not the settings being edited.
// An absent result means that the operation has not completed yet.
type Connection struct {
	Source      string             `json:"source"`
	ReadOK      *bool              `json:"readOK"`
	CollectOK   *bool              `json:"collectOK"`
	SendOK      *bool              `json:"sendOK"`
	ListenOK    *bool              `json:"listenOK"`
	HubID       string             `json:"hubId"`
	Devices     []ConnectionDevice `json:"devices"`
	TodayTokens *int64             `json:"todayTokens"`
}

// InvalidateConnection hides the previous destination's data as soon as new
// settings are saved, including while the previous runners are shutting down.
func (s *State) InvalidateConnection() {
	s.mu.Lock()
	s.links = Connection{}
	s.mu.Unlock()
}

// Link changes without new usage must not redraw the display or evaluate alerts.
func (s *State) ConnectionChanged() <-chan struct{} { return s.connectionChanged }

func (s *State) ReadResult(ok bool)    { s.record(&s.links.ReadOK, ok) }
func (s *State) CollectResult(ok bool) { s.record(&s.links.CollectOK, ok) }
func (s *State) SendResult(ok bool)    { s.record(&s.links.SendOK, ok) }
func (s *State) ListenResult(ok bool)  { s.record(&s.links.ListenOK, ok) }

func (s *State) record(result **bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.links.Source == "" || (*result != nil && **result == ok) {
		return
	}
	// Keep previously returned results immutable.
	value := ok
	*result = &value
	select {
	case s.connectionChanged <- struct{}{}:
	default:
	}
}

func (s *State) Connection() Connection {
	s.mu.Lock()
	view, latest := s.links, s.latest
	s.mu.Unlock()
	if view.Source == "" || latest == nil {
		return view
	}
	view.TodayTokens = &latest.Periods.Today.TotalTokens
	if details := latest.Details; details != nil {
		view.HubID = details.HubID
		view.Devices = make([]ConnectionDevice, len(details.Nodes))
		for i, n := range details.Nodes {
			view.Devices[i] = ConnectionDevice{
				NodeID: n.NodeID, NodeName: n.NodeName, Via: n.Via,
				Status: n.Status, TodayTokens: n.TodayTokens,
			}
		}
	}
	return view
}
