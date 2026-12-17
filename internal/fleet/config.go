package fleet

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"time"

	"token-monitor-turzx/internal/fault"
)

const (
	configTimeout    = 15 * time.Second
	maxPendingConfig = 64
)

// RemoteConfigStatus describes whether remote configuration is available and
// which devices in the connected Hub tree can be inspected or edited.
type RemoteConfigStatus struct {
	Access  string         `json:"access"`
	LocalID string         `json:"localId"`
	Devices []RemoteDevice `json:"devices"`
}

// RemoteDevice identifies one device in the Hub tree and its remote config state.
// State is one of: "ready", "offline", "disabled", "unsupported", "denied", "conflict".
type RemoteDevice struct {
	ID       string `json:"id"`
	NodeID   string `json:"nodeId,omitempty"`
	HubID    string `json:"hubId,omitempty"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Instance string `json:"instance,omitempty"`
	State    string `json:"state"`
}

// RemoteConfigView carries non-secret settings fetched from a remote device.
type RemoteConfigView struct {
	TargetID          string `json:"targetId"`
	Instance          string `json:"instance"`
	Kind              string `json:"kind"`
	NodeID            string `json:"nodeId,omitempty"`
	HubID             string `json:"hubId,omitempty"`
	NodeName          string `json:"nodeName"`
	CollectorEnabled  bool   `json:"collectorEnabled"`
	CollectLimits     bool   `json:"collectLimits"`
	HubEnabled        bool   `json:"hubEnabled"`
	HubName           string `json:"hubName,omitempty"`
	HubListen         string `json:"hubListen,omitempty"`
	HubIngestTokenSet bool   `json:"hubIngestTokenSet,omitempty"`
	HubReadTokenSet   bool   `json:"hubReadTokenSet,omitempty"`
	HubUpdateTokenSet bool   `json:"hubUpdateTokenSet,omitempty"`
	UpstreamEnabled   bool   `json:"upstreamEnabled,omitempty"`
	UpstreamReadSet   bool   `json:"upstreamReadSet,omitempty"`
	DisplayEnabled    bool   `json:"displayEnabled,omitempty"`
	DisplaySource     string `json:"displaySource,omitempty"`
}

// RemoteConfigSave carries edits to apply to a remote device's own config file.
// Blank tokens preserve the target device's saved tokens.
type RemoteConfigSave struct {
	TargetID            string `json:"targetId"`
	Instance            string `json:"instance"`
	NodeName            string `json:"nodeName"`
	CollectorEnabled    bool   `json:"collectorEnabled"`
	CollectLimits       bool   `json:"collectLimits"`
	HubEnabled          bool   `json:"hubEnabled"`
	HubName             string `json:"hubName,omitempty"`
	HubListen           string `json:"hubListen,omitempty"`
	HubIngestToken      string `json:"hubIngestToken,omitempty"`
	HubReadToken        string `json:"hubReadToken,omitempty"`
	HubUpdateToken      string `json:"hubUpdateToken,omitempty"`
	ClearHubUpdateToken bool   `json:"clearHubUpdateToken,omitempty"`
	UpstreamEnabled     bool   `json:"upstreamEnabled,omitempty"`
	DisplayEnabled      bool   `json:"displayEnabled,omitempty"`
	DisplaySource       string `json:"displaySource,omitempty"`
}

type configRequest struct {
	Target   string            `json:"target"`
	Instance string            `json:"instance"`
	Origin   string            `json:"origin,omitempty"`
	Save     *RemoteConfigSave `json:"save,omitempty"`
}

type configReply struct {
	View        *RemoteConfigView `json:"view,omitempty"`
	Code        string            `json:"code,omitempty"`
	Message     string            `json:"message,omitempty"`
	FieldErrors map[string]string `json:"fieldErrors,omitempty"`
}

type pendingConfig struct {
	replyTo *Link
	via     *Link
	ch      chan configReply
}

func configErrorReply(err error) configReply {
	pub := fault.Public(err)
	return configReply{Code: pub.Code, Message: pub.Message, FieldErrors: pub.FieldErrors}
}

func (r configReply) asResult() (RemoteConfigView, error) {
	if r.View != nil && r.Code == "" {
		return *r.View, nil
	}
	if len(r.FieldErrors) > 0 {
		return RemoteConfigView{}, &fault.Error{
			Code:        r.Code,
			Message:     r.Message,
			FieldErrors: r.FieldErrors,
		}
	}
	code, msg := r.Code, r.Message
	if code == "" {
		code = "REMOTE_CONFIG_FAILED"
	}
	if msg == "" {
		msg = "Could not complete the remote configuration request."
	}
	return RemoteConfigView{}, fault.New(code, msg)
}

func (m *Manager) remoteConfigStatus() RemoteConfigStatus {
	inv := m.state()
	if inv.Root == "" {
		access := "local"
		if m.cfg.Parent {
			access = "denied"
			if m.parent == nil {
				access = "offline"
			}
		}
		return RemoteConfigStatus{Access: access, LocalID: m.self.ID, Devices: []RemoteDevice{}}
	}
	devices := make([]RemoteDevice, 0, len(inv.Devices))
	for _, d := range inv.Devices {
		state := d.State
		if state == "" {
			switch {
			case !d.ConfigSupported:
				state = "unsupported"
			case !d.ConfigEnabled:
				state = "disabled"
			default:
				state = "ready"
			}
		}
		kind := d.ConfigKind
		if kind == "" {
			if d.Role == "Desktop" {
				kind = "desktop"
			} else if d.Role == "Agent" || d.Role == "Hub" || d.Role == "Relay Hub" {
				kind = "agent"
			}
		}
		devices = append(devices, RemoteDevice{
			ID:       d.ID,
			NodeID:   d.NodeID,
			HubID:    d.HubID,
			Name:     d.Name,
			Kind:     kind,
			Instance: d.Instance,
			State:    state,
		})
	}
	return RemoteConfigStatus{Access: "admin", LocalID: m.self.ID, Devices: devices}
}

// UpdateSelfName updates this device's advertised name in the fleet inventory.
func (m *Manager) UpdateSelfName(name string) {
	if name == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.self.Name == name {
		return
	}
	m.self.Name = name
	if m.parent != nil {
		m.parent.signal()
	}
	m.publish()
}

func (m *Manager) requestConfig(ctx context.Context, kind string, req configRequest) (RemoteConfigView, error) {
	if req.Target == "" || req.Instance == "" {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_INVALID", "Target device and session are required.")
	}
	id := rand.Text()
	ch := make(chan configReply, 1)

	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The connection is shutting down.")
	}
	if len(m.pendingConfig) >= maxPendingConfig {
		m.mu.Unlock()
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_BUSY", "Too many remote configuration requests are in progress.")
	}
	req.Origin = m.self.ID
	if !m.cfg.Parent {
		if m.path == "" {
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
		}
		if req.Target == m.self.ID {
			m.mu.Unlock()
			view, done, err := m.executeLocalConfig(kind, req)
			if err != nil {
				return RemoteConfigView{}, err
			}
			if done != nil {
				done()
			}
			return view, nil
		}
		targetLink := m.findChildLink(req.Target, req.Instance)
		if targetLink == nil {
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The target device is not connected.")
		}
		m.pendingConfig[id] = &pendingConfig{via: targetLink, ch: ch}
		if !targetLink.enqueue(kind, id, req) {
			delete(m.pendingConfig, id)
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("REMOTE_CONFIG_BUSY", "The target device link is busy.")
		}
		m.mu.Unlock()
	} else {
		if m.parent == nil {
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("REMOTE_CONFIG_OFFLINE", "Not connected to the Hub.")
		}
		if !m.parent.admin {
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("UNAUTHORIZED", "Management access is required to configure remote devices.")
		}
		m.pendingConfig[id] = &pendingConfig{via: m.parent, ch: ch}
		if !m.parent.enqueue(kind, id, req) {
			delete(m.pendingConfig, id)
			m.mu.Unlock()
			return RemoteConfigView{}, fault.New("REMOTE_CONFIG_BUSY", "The Hub connection is busy.")
		}
		m.mu.Unlock()
	}

	defer func() {
		m.mu.Lock()
		delete(m.pendingConfig, id)
		m.mu.Unlock()
	}()

	timer := time.NewTimer(configTimeout)
	defer timer.Stop()
	select {
	case reply := <-ch:
		return reply.asResult()
	case <-ctx.Done():
		return RemoteConfigView{}, fault.Public(ctx.Err())
	case <-m.ctx.Done():
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The connection was closed.")
	case <-timer.C:
		return RemoteConfigView{}, fault.New("TIMEOUT", "The remote device did not respond in time.")
	}
}

func (m *Manager) findChildLink(target, instance string) *Link {
	for link, devices := range m.children {
		if slices.ContainsFunc(devices, func(d Device) bool {
			return d.ID == target && d.Instance == instance && d.State == ""
		}) {
			return link
		}
	}
	return nil
}

// routeConfigDown routes a validated management request from parent (or top Hub) toward target.
// Caller holds m.mu.
func (m *Manager) routeConfigDown(id, kind string, req configRequest, replyTo *Link) {
	if replyTo == nil {
		return
	}
	if req.Target == m.self.ID {
		if req.Instance != m.self.Instance {
			replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_STALE", "This device reconnected. Reload its settings before saving.")))
			return
		}
		if !m.cfg.AllowConfig || m.cfg.GetConfig == nil || m.cfg.SetConfig == nil {
			replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_DISABLED", "Remote configuration is disabled on this device.")))
			return
		}
		go func() {
			view, done, err := m.executeLocalConfig(kind, req)
			var reply configReply
			if err != nil {
				reply = configErrorReply(err)
			} else {
				reply = configReply{View: &view}
			}
			if !replyTo.enqueueDone(configResultType, id, reply, done) && done != nil {
				done()
			}
		}()
		return
	}
	if len(m.pendingConfig) >= maxPendingConfig {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "Too many remote configuration requests are in progress.")))
		return
	}
	if _, exists := m.pendingConfig[id]; exists {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_DUPLICATE", "Duplicate remote configuration request.")))
		return
	}
	targetLink := m.findChildLink(req.Target, req.Instance)
	if targetLink == nil {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_UNAVAILABLE", "The target device is not connected.")))
		return
	}
	m.pendingConfig[id] = &pendingConfig{replyTo: replyTo, via: targetLink}
	if !targetLink.enqueue(kind, id, req) {
		delete(m.pendingConfig, id)
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "The target device link is busy.")))
	}
}

// routeConfigUp routes a child admin's request upward to the top Hub, or dispatches
// it immediately if this process is the top Hub. Caller holds m.mu.
func (m *Manager) routeConfigUp(id, kind string, req configRequest, child *Link) {
	if !m.cfg.Parent {
		m.routeConfigDown(id, kind, req, child)
		return
	}
	if len(m.pendingConfig) >= maxPendingConfig {
		child.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "Too many remote configuration requests are in progress.")))
		return
	}
	if _, exists := m.pendingConfig[id]; exists {
		child.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_DUPLICATE", "Duplicate remote configuration request.")))
		return
	}
	if m.parent == nil || !m.parent.admin {
		child.enqueue(configResultType, id, configErrorReply(fault.New("UNAUTHORIZED", "Upstream Hub management access is not configured.")))
		return
	}
	m.pendingConfig[id] = &pendingConfig{replyTo: child, via: m.parent}
	if !m.parent.enqueue(kind, id, req) {
		delete(m.pendingConfig, id)
		child.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "The upstream Hub link is busy.")))
	}
}

// handleConfigReply delivers a config.result packet back along the recorded route.
// Caller holds m.mu.
func (m *Manager) handleConfigReply(from *Link, id string, reply configReply) {
	p, ok := m.pendingConfig[id]
	if !ok || p.via != from {
		return
	}
	delete(m.pendingConfig, id)
	if p.ch != nil {
		select {
		case p.ch <- reply:
		default:
		}
		return
	}
	if p.replyTo != nil {
		p.replyTo.enqueue(configResultType, id, reply)
	}
}

// cancelPendingFor fails any in-flight config requests waiting on a closed link.
// Caller holds m.mu.
func (m *Manager) cancelPendingFor(closed *Link) {
	disconnected := configErrorReply(fault.New("REMOTE_CONFIG_DISCONNECTED", "The connection to the remote device was lost."))
	for id, p := range m.pendingConfig {
		if p.via == closed {
			delete(m.pendingConfig, id)
			if p.ch != nil {
				select {
				case p.ch <- disconnected:
				default:
				}
			} else if p.replyTo != nil && p.replyTo != closed {
				p.replyTo.enqueue(configResultType, id, disconnected)
			}
		} else if p.replyTo == closed {
			delete(m.pendingConfig, id)
		}
	}
}

func (m *Manager) executeLocalConfig(kind string, req configRequest) (RemoteConfigView, func(), error) {
	m.mu.Lock()
	allow := m.cfg.AllowConfig
	getFn := m.cfg.GetConfig
	setFn := m.cfg.SetConfig
	selfID := m.self.ID
	selfInstance := m.self.Instance
	selfKind := m.self.ConfigKind
	m.mu.Unlock()

	if !allow || getFn == nil || setFn == nil {
		return RemoteConfigView{}, nil, fault.New("REMOTE_CONFIG_DISABLED", "Remote configuration is disabled on this device.")
	}
	if req.Instance != "" && req.Instance != selfInstance {
		return RemoteConfigView{}, nil, fault.New("REMOTE_CONFIG_STALE", "This device reconnected. Reload its settings before saving.")
	}
	switch kind {
	case configGetType:
		view, err := getFn()
		if err != nil {
			return RemoteConfigView{}, nil, err
		}
		view.TargetID = selfID
		view.Instance = selfInstance
		if view.Kind == "" {
			view.Kind = selfKind
		}
		return view, nil, nil
	case configSetType:
		if req.Save == nil {
			return RemoteConfigView{}, nil, fault.New("REMOTE_CONFIG_INVALID", "Configuration payload is required.")
		}
		view, done, err := setFn(*req.Save)
		if err != nil {
			return RemoteConfigView{}, nil, err
		}
		view.TargetID = selfID
		view.Instance = selfInstance
		if view.Kind == "" {
			view.Kind = selfKind
		}
		return view, done, nil
	default:
		return RemoteConfigView{}, nil, fault.New("REMOTE_CONFIG_INVALID", "Unsupported configuration action.")
	}
}

var _ = errors.New
