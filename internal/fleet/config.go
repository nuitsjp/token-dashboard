package fleet

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubstore"
)

const (
	configTimeout    = 15 * time.Second
	maxPendingConfig = 64
)

// RemoteConfigStatus describes whether remote configuration is available and
// which devices in the connected Hub tree can be inspected or edited.
type RemoteConfigStatus struct {
	Root    string                           `json:"root,omitempty"`
	Totals  map[string]hubstore.PeriodTotals `json:"totals,omitempty"`
	Access  string                           `json:"access"`
	LocalID string                           `json:"localId"`
	Devices []RemoteDevice                   `json:"devices"`
}

// RemoteDevice identifies one device in the Hub tree and its remote config state.
// State is one of: "ready", "offline", "unsupported", "conflict".
type RemoteDevice struct {
	Route    *DeviceRoute `json:"route,omitempty"`
	Version  string       `json:"version,omitempty"`
	ID       string       `json:"id"`
	NodeID   string       `json:"nodeId,omitempty"`
	HubID    string       `json:"hubId,omitempty"`
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Instance string       `json:"instance,omitempty"`
	State    string       `json:"state"`
}

// RemoteConfigView carries non-secret settings fetched from a remote device.
type RemoteConfigView struct {
	TargetID          string                 `json:"targetId"`
	Instance          string                 `json:"instance"`
	Kind              string                 `json:"kind"`
	NodeID            string                 `json:"nodeId,omitempty"`
	HubID             string                 `json:"hubId,omitempty"`
	NodeName          string                 `json:"nodeName"`
	CollectorEnabled  bool                   `json:"collectorEnabled"`
	CollectLimits     bool                   `json:"collectLimits"`
	HubEnabled        bool                   `json:"hubEnabled"`
	HubName           string                 `json:"hubName,omitempty"`
	HubListen         string                 `json:"hubListen,omitempty"`
	HubIngestTokenSet bool                   `json:"hubIngestTokenSet,omitempty"`
	HubReadTokenSet   bool                   `json:"hubReadTokenSet,omitempty"`
	HubIngestTokenEnv bool                   `json:"hubIngestTokenEnv,omitempty"`
	HubReadTokenEnv   bool                   `json:"hubReadTokenEnv,omitempty"`
	InviteAddresses   []hubinvite.HubAddress `json:"inviteAddresses,omitempty"`
	CanInviteRead     bool                   `json:"canInviteRead,omitempty"`
	UpstreamURL       string                 `json:"upstreamUrl,omitempty"`
	UpstreamTokenSet  bool                   `json:"upstreamTokenSet,omitempty"`
	UpstreamTokenEnv  bool                   `json:"upstreamTokenEnv,omitempty"`
	UpstreamEnabled   bool                   `json:"upstreamEnabled,omitempty"`
	UpstreamReadSet   bool                   `json:"upstreamReadSet,omitempty"`
	DisplayEnabled    bool                   `json:"displayEnabled,omitempty"`
	DisplaySource     string                 `json:"displaySource,omitempty"`
}

// RemoteConfigSave carries edits to apply to a remote device's own config file.
// Blank tokens keep existing credentials only for an unchanged destination.
type RemoteConfigSave struct {
	TargetID          string `json:"targetId"`
	Instance          string `json:"instance"`
	NodeName          string `json:"nodeName"`
	CollectorEnabled  bool   `json:"collectorEnabled"`
	CollectLimits     bool   `json:"collectLimits"`
	HubEnabled        bool   `json:"hubEnabled"`
	HubName           string `json:"hubName,omitempty"`
	HubListen         string `json:"hubListen,omitempty"`
	HubIngestToken    string `json:"hubIngestToken,omitempty"`
	HubReadToken      string `json:"hubReadToken,omitempty"`
	UpstreamURL       string `json:"upstreamUrl,omitempty"`
	UpstreamToken     string `json:"upstreamToken,omitempty"`
	UpstreamReadToken string `json:"upstreamReadToken,omitempty"`
	UpstreamEnabled   bool   `json:"upstreamEnabled,omitempty"`
	DisplayEnabled    bool   `json:"displayEnabled,omitempty"`
	DisplaySource     string `json:"displaySource,omitempty"`
}

type configRequest struct {
	Address  string            `json:"address,omitempty"`
	Display  bool              `json:"display,omitempty"`
	Send     string            `json:"send,omitempty"`
	Read     string            `json:"read,omitempty"`
	Target   string            `json:"target"`
	Instance string            `json:"instance"`
	Origin   string            `json:"origin,omitempty"`
	Save     *RemoteConfigSave `json:"save,omitempty"`
}

type configReply struct {
	Value       string            `json:"value,omitempty"`
	View        *RemoteConfigView `json:"view,omitempty"`
	Code        string            `json:"code,omitempty"`
	Message     string            `json:"message,omitempty"`
	FieldErrors map[string]string `json:"fieldErrors,omitempty"`
}

type pendingConfig struct {
	replyID string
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
			access = "unsupported"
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
			Route:    d.Route,
			Version:  d.Version,
			NodeID:   d.NodeID,
			HubID:    d.HubID,
			Name:     d.Name,
			Kind:     kind,
			Instance: d.Instance,
			State:    state,
		})
	}
	return RemoteConfigStatus{Root: inv.Root, Totals: inv.Totals, Access: "admin", LocalID: m.self.ID, Devices: devices}
}

func (m *Manager) requestConfig(ctx context.Context, kind string, req configRequest) (RemoteConfigView, error) {
	reply, err := m.exchange(ctx, kind, req)
	if err != nil {
		return RemoteConfigView{}, err
	}
	return reply.asResult()
}

func (m *Manager) exchange(ctx context.Context, kind string, req configRequest) (configReply, error) {
	if req.Target == "" {
		return configReply{}, fault.New("REMOTE_CONFIG_INVALID", "Target device is required.")
	}
	id := rand.Text()
	ch := make(chan configReply, 1)

	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return configReply{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The connection is shutting down.")
	}
	if len(m.pendingConfig) >= maxPendingConfig {
		m.mu.Unlock()
		return configReply{}, fault.New("REMOTE_CONFIG_BUSY", "Too many remote configuration requests are in progress.")
	}
	req.Origin = m.self.ID
	if !m.cfg.Parent {
		if m.path == "" {
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
		}
		if !m.resolveConfig(&req) {
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The device is offline, unsupported or has a duplicate ID.")
		}
		if req.Target == m.self.ID {
			m.mu.Unlock()
			view, done, err := m.executeLocalConfig(kind, req)
			if err != nil {
				return configReply{}, err
			}
			if done != nil {
				done()
			}
			return view, nil
		}
		targetLink := m.findChildLink(req.Target, req.Instance)
		if targetLink == nil {
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The target device is not connected.")
		}
		m.pendingConfig[id] = &pendingConfig{via: targetLink, ch: ch}
		if !targetLink.enqueue(kind, id, req) {
			delete(m.pendingConfig, id)
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_BUSY", "The target device link is busy.")
		}
		m.mu.Unlock()
	} else {
		if m.parent == nil {
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_OFFLINE", "Not connected to the Hub.")
		}
		m.pendingConfig[id] = &pendingConfig{via: m.parent, ch: ch}
		if !m.parent.enqueue(kind, id, req) {
			delete(m.pendingConfig, id)
			m.mu.Unlock()
			return configReply{}, fault.New("REMOTE_CONFIG_BUSY", "The Hub connection is busy.")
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
		if reply.Code != "" {
			_, err := reply.asResult()
			return configReply{}, err
		}
		return reply, nil
	case <-ctx.Done():
		return configReply{}, fault.Public(ctx.Err())
	case <-m.ctx.Done():
		return configReply{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "The connection was closed.")
	case <-timer.C:
		return configReply{}, fault.New("TIMEOUT", "The remote device did not respond in time.")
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

// Resolve each hop against the live inventory. Only update jobs pin the reviewed session.
func (m *Manager) resolveConfig(req *configRequest) bool {
	d, ok := m.connected()[req.Target]
	if !ok || d.State != "" || !d.ConfigSupported {
		return false
	}
	req.Instance = d.Instance
	return true
}

// routeConfigDown routes a validated management request from parent (or top Hub) toward target.
// Caller holds m.mu.
func (m *Manager) routeConfigDown(id, kind string, req configRequest, replyTo *Link) {
	if replyTo == nil {
		return
	}
	if !m.resolveConfig(&req) {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_UNAVAILABLE", "The device is offline, unsupported or has a duplicate ID.")))
		return
	}
	if req.Target == m.self.ID {
		go func() {
			reply, done, err := m.executeLocalConfig(kind, req)
			if err != nil {
				reply = configErrorReply(err)
			}
			m.mu.Lock()
			sent := !replyTo.closed && replyTo.enqueueDone(configResultType, id, reply, done)
			m.mu.Unlock()
			if !sent && done != nil {
				done()
			}
		}()
		return
	}
	if len(m.pendingConfig) >= maxPendingConfig {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "Too many remote configuration requests are in progress.")))
		return
	}
	targetLink := m.findChildLink(req.Target, req.Instance)
	if targetLink == nil {
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_UNAVAILABLE", "The target device is not connected.")))
		return
	}
	downID := rand.Text()
	m.pendingConfig[downID] = &pendingConfig{replyTo: replyTo, via: targetLink, replyID: id}
	if !targetLink.enqueue(kind, downID, req) {
		delete(m.pendingConfig, downID)
		replyTo.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_BUSY", "The target device link is busy.")))
	}
}

// routeConfigUp routes a child's request upward to the top Hub, or dispatches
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
	if m.parent == nil {
		child.enqueue(configResultType, id, configErrorReply(fault.New("REMOTE_CONFIG_OFFLINE", "Not connected to the Hub.")))
		return
	}
	m.pendingConfig[id] = &pendingConfig{replyTo: child, via: m.parent, replyID: id}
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
		p.replyTo.enqueue(configResultType, p.replyID, reply)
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
				p.replyTo.enqueue(configResultType, p.replyID, disconnected)
			}
		} else if p.replyTo == closed {
			delete(m.pendingConfig, id)
		}
	}
}

func (m *Manager) executeLocalConfig(kind string, req configRequest) (configReply, func(), error) {
	m.mu.Lock()
	self := m.self
	valid := req.Target == self.ID && m.resolveConfig(&req)
	m.mu.Unlock()
	if !valid {
		return configReply{}, nil, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Device is unavailable.")
	}
	var view RemoteConfigView
	var err error
	var done func()
	switch kind {
	case configGetType:
		view, err = m.cfg.GetConfig()
	case configSetType:
		if req.Save == nil {
			return configReply{}, nil, fault.New("REMOTE_CONFIG_INVALID", "Configuration payload is required.")
		}
		save := *req.Save
		save.TargetID, save.Instance = self.ID, self.Instance
		view, done, err = m.cfg.SetConfig(save)
	case configInviteType:
		if m.cfg.Invite == nil {
			return configReply{}, nil, fault.New("HUB_UNAVAILABLE", "Invitations are unavailable.")
		}
		value, err := m.cfg.Invite(req.Address, req.Display)
		return configReply{Value: value}, nil, err
	case configTestType:
		return configReply{Value: hubinvite.TestConnection(req.Address, req.Send, req.Read)}, nil, nil
	default:
		return configReply{}, nil, fault.New("REMOTE_CONFIG_INVALID", "Unsupported configuration action.")
	}
	if err != nil {
		return configReply{}, nil, err
	}
	view.TargetID, view.Instance = self.ID, self.Instance
	if view.Kind == "" {
		view.Kind = self.ConfigKind
	}
	return configReply{View: &view}, done, nil
}
