// Package fleet coordinates a single, explicitly confirmed network update.
// Each process knows its direct links. Only the top Hub owns the job.
package fleet

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/updates"
)

// Device describes one installation, even when it runs both Hub and Collector.
// Instance changes on every parent connection, so a reviewed target cannot
// silently be replaced by a different session with the same configured ID.
type Device struct {
	Route           *DeviceRoute `json:"route,omitempty"`
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	Role            string       `json:"role"`
	Version         string       `json:"version"`
	Instance        string       `json:"instance"`
	Depth           int          `json:"depth"`
	Supported       bool         `json:"supported"`
	State           string       `json:"state"`
	NodeID          string       `json:"nodeId,omitempty"`
	HubID           string       `json:"hubId,omitempty"`
	ConfigSupported bool         `json:"configSupported,omitempty"`
	ConfigKind      string       `json:"configKind,omitempty"`
}

type Job struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Running  bool     `json:"running"`
	Devices  []Device `json:"devices"`
	Deadline int64    `json:"deadline,omitempty"`
}

type inventory struct {
	Totals  map[string]hubstore.PeriodTotals `json:"totals,omitempty"`
	Root    string                           `json:"root"`
	Devices []Device                         `json:"devices"`
	Job     *Job                             `json:"job,omitempty"`
}

type Overview struct {
	LocalID string   `json:"localId"`
	Access  string   `json:"access"`
	Version string   `json:"version"`
	Plan    string   `json:"plan"`
	Devices []Device `json:"devices"`
	Job     *Job     `json:"job,omitempty"`
}

type Config struct {
	NodeID, HubID, Name, Version, Dir string
	Parent, Agent                     bool
	OnChange                          func()
	Invite                            func(string, bool) (string, error)
	Install                           func(context.Context, string) error
	GetConfig                         func() (RemoteConfigView, error)
	SetConfig                         func(RemoteConfigSave) (RemoteConfigView, func(), error)
	Store                             *hubstore.Store
	Logger                            *slog.Logger
}

type Manager struct {
	mu            sync.Mutex
	ctx           context.Context
	cfg           Config
	self          Device
	parent        *Link
	children      map[*Link][]Device
	known         map[string]Device
	history       map[string]Device
	totals        map[string]hubstore.PeriodTotals
	stopDiagram   context.CancelFunc
	pendingConfig map[string]*pendingConfig
	upstream      inventory
	job           *Job
	path          string
	requestID     string
	response      chan bool
	installing    bool
	lastID        string
}

func New(ctx context.Context, cfg Config) *Manager {
	configKind := "desktop"
	if cfg.Agent {
		configKind = "agent"
	}
	self := Device{
		Version:         cfg.Version,
		Supported:       cfg.Install != nil,
		Instance:        rand.Text(),
		ConfigSupported: cfg.GetConfig != nil && cfg.SetConfig != nil,
		ConfigKind:      configKind,
	}
	self.identify(cfg)
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	m := &Manager{ctx: ctx, cfg: cfg, self: self, children: make(map[*Link][]Device), known: make(map[string]Device), pendingConfig: make(map[string]*pendingConfig)}
	if !cfg.Parent && cfg.HubID != "" {
		m.path = filepath.Join(cfg.Dir, "hub", "last-update.json")
		m.restore()
	}
	return m
}

func (m *Manager) connected() map[string]Device {
	out := map[string]Device{m.self.ID: m.self}
	for _, branch := range m.children {
		for _, d := range branch {
			if old, ok := out[d.ID]; ok {
				old.State = "conflict"
				out[d.ID] = old
			} else {
				out[d.ID] = d
			}
		}
	}
	return out
}

func sorted(devices map[string]Device) []Device {
	list := slices.Collect(maps.Values(devices))
	slices.SortFunc(list, func(a, b Device) int {
		if a.Depth != b.Depth {
			return b.Depth - a.Depth
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list
}

// The management address changes from node: to hub: when a desktop enables
// its Hub. Keep only its last address for offline display.
func (d Device) installationID() string {
	if d.NodeID != "" {
		return "node:" + d.NodeID
	}
	return d.ID
}

func (m *Manager) state() inventory {
	if m.cfg.Parent {
		inv := m.upstream
		if m.totals != nil && inv.Root != "" {
			inv.Totals = m.totals
		}
		return inv
	}
	if m.path == "" {
		return inventory{}
	}
	list := make(map[string]Device, len(m.known)+1)
	for _, d := range m.known {
		list[d.ID] = d
	}
	maps.Copy(list, m.connected())
	for id, h := range m.history {
		if last, ok := m.known[h.installationID()]; ok && last.ID != id {
			continue
		}
		if d, ok := list[id]; !ok {
			list[id] = h
		} else if d.Route == nil {
			d.Route = h.Route
			list[id] = d
		}
	}
	var job *Job
	if m.job != nil {
		copy := *m.job
		copy.Devices = slices.Clone(copy.Devices)
		job = &copy
	}
	return inventory{Totals: m.totals, Root: m.self.ID, Devices: sorted(list), Job: job}
}

// The same computation runs at the reviewer and at the coordinating Hub.
// Bind the confirmation to the version, origin and exact reviewed sessions.
func preview(inv inventory, origin, version string) Overview {
	out := Overview{LocalID: origin, Access: "admin", Version: version, Devices: slices.Clone(inv.Devices), Job: inv.Job}
	for i := range out.Devices {
		// Diagram data is neither part of update confirmation nor persisted in the job.
		out.Devices[i].Route = nil
		d := out.Devices[i]
		if d.State != "" {
			continue
		}
		cmp, err := updates.CompareVersion(version, d.Version)
		switch {
		case err != nil:
			d.State = "unsupported"
		case cmp == 0:
			d.State = "current"
		case cmp < 0:
			d.State = "newer"
		case !d.Supported:
			d.State = "unsupported"
		default:
			d.State = "ready"
		}
		out.Devices[i] = d
	}
	data, _ := json.Marshal([]any{inv.Root, origin, version, out.Devices})
	sum := sha256.Sum256(data)
	out.Plan = hex.EncodeToString(sum[:])
	return out
}

func (m *Manager) overview(version string) Overview {
	inv := m.state()
	if inv.Root != "" {
		return preview(inv, m.self.ID, version)
	}
	access := "local"
	if m.cfg.Parent {
		access = "unsupported"
		if m.parent == nil {
			access = "offline"
		}
	}
	view := preview(inventory{Devices: []Device{m.self}}, m.self.ID, version)
	view.Access, view.Plan = access, ""
	return view
}

// Bind single-device requests to their reviewed scope. A Hub or relay
// that drops Target cannot authorize the resulting request as a fleet update.
func scopedPlan(plan, target string) string {
	if target == "" {
		return plan
	}
	sum := sha256.Sum256([]byte(plan + ":" + target))
	return hex.EncodeToString(sum[:])
}

type request struct {
	Target  string `json:"target,omitempty"`
	Origin  string `json:"origin"`
	Plan    string `json:"plan"`
	Version string `json:"version"`
}

var errRejected = errors.New("network update was not accepted")

func (m *Manager) start(ctx context.Context, version, plan string) error {
	return m.startUpdate(ctx, version, plan, "")
}

func (m *Manager) startUpdate(ctx context.Context, version, plan, target string) error {
	m.mu.Lock()
	view := m.overview(version)
	if plan == "" || version == "" || plan != view.Plan || m.response != nil || (view.Job != nil && view.Job.Running) || m.ctx.Err() != nil {
		m.mu.Unlock()
		return errRejected
	}
	id := rand.Text()
	req := request{Origin: m.self.ID, Target: target, Plan: scopedPlan(plan, target), Version: version}
	m.requestID = id
	if !m.cfg.Parent {
		accepted := m.begin(id, req)
		if !accepted {
			m.requestID = ""
		}
		m.mu.Unlock()
		if !accepted {
			return errRejected
		}
		return nil
	}
	if m.parent == nil || !m.parent.enqueue(requestType, id, req) {
		m.requestID = ""
		m.mu.Unlock()
		return errRejected
	}
	reply := make(chan bool, 1)
	m.response = reply
	m.mu.Unlock()
	var accepted bool
	defer func() {
		m.mu.Lock()
		m.response = nil
		if !accepted && m.requestID == id {
			m.requestID = ""
		}
		m.mu.Unlock()
	}()
	select {
	case accepted = <-reply:
		if accepted {
			return nil
		}
	case <-ctx.Done():
	case <-m.ctx.Done():
	case <-time.After(15 * time.Second):
	}
	return errRejected
}

func (m *Manager) answer(id string, ok bool) {
	if id != m.requestID {
		return
	}
	if !ok {
		m.requestID = ""
	}
	if m.response != nil {
		select {
		case m.response <- ok:
		default:
		}
	}
}

func (d *Device) identify(cfg Config) {
	d.NodeID, d.HubID, d.Name = cfg.NodeID, cfg.HubID, cfg.Name
	d.ID, d.Role = "node:"+cfg.NodeID, "Desktop"
	if cfg.Agent {
		d.Role = "Agent"
	}
	if cfg.HubID != "" {
		d.ID, d.Role = "hub:"+cfg.HubID, "Hub"
		if cfg.Parent {
			d.Role = "Relay Hub"
		}
	}
	if d.Name == "" {
		d.Name = d.ID
	}
}

// UpdateSelf preserves live sessions when only local roles or names change.
func (m *Manager) UpdateSelf(nodeID, hubID, name string, parent bool, route DeviceRoute, store *hubstore.Store) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.NodeID == nodeID && m.cfg.HubID == hubID && m.cfg.Name == name && m.cfg.Parent == parent && m.self.Route != nil && *m.self.Route == route && store == m.cfg.Store {
		return
	}
	m.cfg.NodeID, m.cfg.HubID, m.cfg.Name, m.cfg.Parent, m.cfg.Store = nodeID, hubID, name, parent, store
	m.self.identify(m.cfg)
	m.self.Route = &route
	if !parent && hubID != "" {
		if m.path == "" {
			m.path = filepath.Join(m.cfg.Dir, "hub", "last-update.json")
			m.restore()
		}
	} else if m.path != "" {
		m.path = ""
		m.job = nil
	}
	m.watchDiagram()
	if m.parent != nil {
		m.parent.signal()
	}
	m.publish()
}
