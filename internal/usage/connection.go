package usage

// Connection describes the running routes, not the settings being edited.
// An absent result means that the operation has not completed yet.
type Connection struct {
	Source      string        `json:"source"`
	ReadOK      *bool         `json:"readOK"`
	CollectOK   *bool         `json:"collectOK"`
	SendOK      *bool         `json:"sendOK"`
	ListenOK    *bool         `json:"listenOK"`
	HubID       string        `json:"hubId"`
	Devices     []NodeSummary `json:"devices"`
	TodayTokens *int64        `json:"todayTokens"`
}

// InvalidateConnection hides the previous destination's data as soon as new
// settings are saved, including while the previous runners are shutting down.
func (s *State) InvalidateConnection() {
	s.mu.Lock()
	s.links = Connection{}
	s.mu.Unlock()
}

// The connection page polls these results. A failed upload must not trigger a
// display redraw, change the displayed totals, or evaluate usage alerts.
func (s *State) ReadResult(ok bool)    { s.record(&s.links.ReadOK, ok) }
func (s *State) CollectResult(ok bool) { s.record(&s.links.CollectOK, ok) }
func (s *State) SendResult(ok bool)    { s.record(&s.links.SendOK, ok) }
func (s *State) ListenResult(ok bool)  { s.record(&s.links.ListenOK, ok) }

func (s *State) record(result **bool, ok bool) {
	s.mu.Lock()
	if s.links.Source != "" {
		*result = &ok
	}
	s.mu.Unlock()
}

func (s *State) Connection() Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	view := s.links
	if view.Source != "" && s.latest != nil {
		view.TodayTokens = &s.latest.Periods.Today.TotalTokens
		if details := s.latest.Details; details != nil {
			view.HubID = details.HubID
			view.Devices = details.Nodes
		}
	}
	return view
}
