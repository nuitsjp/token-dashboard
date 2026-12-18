package fleet

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

const (
	devicesType      = "device.list"
	stateType        = "update.state"
	requestType      = "update.request"
	rejectType       = "update.rejected"
	applyType        = "update.apply"
	failedType       = "update.failed"
	configGetType    = "config.get"
	configSetType    = "config.set"
	configResultType = "config.result"
)

type packet struct {
	kind, id string
	payload  any
	done     func()
}

// A Link is scoped to one authenticated WebSocket. Only the parent may
// send apply commands. Only an admin child may request a network update.
type Link struct {
	m             *Manager
	parent, admin bool
	changed       chan struct{}
	out           chan packet
}

func (m *Manager) Connect(parent, admin bool) *Link {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := &Link{m: m, parent: parent, admin: admin, changed: make(chan struct{}, 1), out: make(chan packet, 32)}
	if parent {
		m.parent = l
		m.self.Instance = rand.Text()
	} else {
		m.children[l] = nil
	}
	l.signal()
	return l
}

func (l *Link) Close() {
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if l.parent {
		if m.parent != l {
			return
		}
		m.parent = nil
		m.upstream = inventory{}
		m.answer(m.consent, false)
	} else {
		delete(m.children, l)
		if m.parent != nil {
			m.parent.signal()
		}
	}
	m.cancelPendingFor(l)
	m.publish()
}

func (l *Link) enqueue(kind, id string, payload any) bool {
	return l.enqueueDone(kind, id, payload, nil)
}

func (l *Link) enqueueDone(kind, id string, payload any, done func()) bool {
	select {
	case l.out <- packet{kind, id, payload, done}:
		return true
	default:
		return false
	}
}

func (l *Link) signal() {
	if l.parent || l.admin {
		select {
		case l.changed <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) publish() {
	for child := range m.children {
		child.signal()
	}
}

func (l *Link) snapshot() packet {
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if l.parent {
		return packet{kind: devicesType, payload: sorted(m.connected())}
	}
	return packet{kind: stateType, payload: m.state()}
}

// The connection's sole reader dispatches packets to Handle. Writes happen
// outside the manager lock. Slow subscribers coalesce inventory notifications.
func (l *Link) Write(ctx context.Context, c *websocket.Conn) {
	for {
		var p packet
		select {
		case <-ctx.Done():
			return
		case <-l.changed:
			p = l.snapshot()
		case p = <-l.out:
		}
		err := hubwire.Write(ctx, c, p.kind, p.id, p.payload)
		if p.done != nil {
			// Applying saved roles can immediately tear down this WebSocket.
			// A successful write only reaches the local buffer. The peer's read
			// loop must consume config.result before it can answer this ping.
			if err == nil {
				wait, cancel := context.WithTimeout(ctx, 5*time.Second)
				err = c.Ping(wait)
				cancel()
			}
			p.done()
		}
		if err != nil {
			c.CloseNow()
			return
		}
	}
}

func validDevices(devices []Device, self string) bool {
	if len(devices) == 0 || len(devices) > 4096 {
		return false
	}
	for _, d := range devices {
		kind, id, ok := strings.Cut(d.ID, ":")
		if !ok || (kind != "hub" && kind != "node") || hubstore.ValidateID(id) != nil || d.ID == self ||
			(d.NodeID != "" && hubstore.ValidateID(d.NodeID) != nil) ||
			(d.HubID != "" && hubstore.ValidateID(d.HubID) != nil) ||
			(d.ConfigKind != "" && d.ConfigKind != "desktop" && d.ConfigKind != "agent") ||
			d.Depth < 0 || d.Depth >= 32 || len(d.Name) > 1024 || len(d.Version) > 128 || len(d.Instance) > 64 || d.Instance == "" ||
			(d.State != "" && d.State != "conflict") {
			return false
		}
	}
	return true
}

func (m *Manager) reject(id string) {
	m.answer(id, false)
	for child := range m.children {
		if child.admin {
			child.enqueue(rejectType, id, nil)
		}
	}
}

func (l *Link) Handle(msg hubwire.Message) bool {
	if l == nil {
		return false
	}
	m := l.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(msg.ID) > 64 || (msg.ID == "" && msg.Type != devicesType && msg.Type != stateType) {
		return false
	}
	if l.parent {
		if m.parent != l {
			return false
		}
		switch msg.Type {
		case stateType:
			var inv inventory
			if !l.admin || json.Unmarshal(msg.Payload, &inv) != nil {
				return false
			}
			if reflect.DeepEqual(m.upstream, inv) {
				return true
			}
			m.upstream = inv
			if inv.Job != nil {
				m.answer(inv.Job.ID, true)
				if !inv.Job.Running && m.consent == inv.Job.ID {
					m.consent = ""
				}
			}
			m.publish()
		case rejectType:
			if !l.admin {
				return false
			}
			m.reject(msg.ID)
		case applyType:
			var cmd command
			if json.Unmarshal(msg.Payload, &cmd) != nil {
				return false
			}
			if !m.route(msg.ID, cmd) {
				m.fail(msg.ID, cmd.Target)
			}
		case configGetType, configSetType:
			var req configRequest
			if json.Unmarshal(msg.Payload, &req) != nil || req.Target == "" {
				return false
			}
			m.routeConfigDown(msg.ID, msg.Type, req, l)
		case configResultType:
			var reply configReply
			if !l.admin || json.Unmarshal(msg.Payload, &reply) != nil {
				return false
			}
			m.handleConfigReply(l, msg.ID, reply)
		default:
			return false
		}
		return true
	}
	branch, ok := m.children[l]
	if !ok {
		return false
	}
	contains := func(id string) bool {
		return slices.ContainsFunc(branch, func(d Device) bool { return d.ID == id && d.State == "" })
	}
	switch msg.Type {
	case devicesType:
		var devices []Device
		if json.Unmarshal(msg.Payload, &devices) != nil {
			return false
		}
		// A circular Hub configuration must not feed inventory back indefinitely.
		if !validDevices(devices, m.self.ID) {
			return true
		}
		for i := range devices {
			devices[i].Depth++
			if !m.cfg.Parent {
				offline := devices[i]
				offline.State = "offline"
				m.known[offline.ID] = offline
			}
		}
		if slices.Equal(branch, devices) {
			return true
		}
		m.children[l] = devices
		if m.parent != nil {
			m.parent.signal()
		}
		m.publish()
	case requestType:
		var req request
		if !l.admin || json.Unmarshal(msg.Payload, &req) != nil || !contains(req.Origin) {
			l.enqueue(rejectType, msg.ID, nil)
			return true
		}
		if m.cfg.Parent {
			if m.parent == nil || !m.parent.admin || !m.parent.enqueue(requestType, msg.ID, req) {
				l.enqueue(rejectType, msg.ID, nil)
			}
		} else if !m.begin(msg.ID, req) {
			l.enqueue(rejectType, msg.ID, nil)
		}
	case failedType:
		var target string
		if json.Unmarshal(msg.Payload, &target) != nil || !contains(target) {
			return false
		}
		m.fail(msg.ID, target)
	case configGetType, configSetType:
		var req configRequest
		if !l.admin || json.Unmarshal(msg.Payload, &req) != nil || req.Target == "" || !contains(req.Origin) {
			l.enqueue(configResultType, msg.ID, configErrorReply(fault.New("UNAUTHORIZED", "Management access is required to configure remote devices.")))
			return true
		}
		m.routeConfigUp(msg.ID, msg.Type, req, l)
	case configResultType:
		var reply configReply
		if json.Unmarshal(msg.Payload, &reply) != nil {
			return false
		}
		m.handleConfigReply(l, msg.ID, reply)
	default:
		return false
	}
	return true
}
