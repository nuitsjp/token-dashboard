package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"token-monitor-turzx/internal/updates"
)

const waveTimeout = 10 * time.Minute

type command struct {
	Target   string `json:"target"`
	Instance string `json:"instance"`
	Version  string `json:"version"`
	Deadline int64  `json:"deadline"`
}

func (m *Manager) save() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(m.path), ".update-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(m.job)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// Windows can refuse a replace while a reader has the previous result open.
	// Keep the same synced file and never send a command until it is committed.
	for attempt := 0; ; attempt++ {
		err = os.Rename(f.Name(), m.path)
		if runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission) || attempt == 9 {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func (m *Manager) restore() {
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var job Job
	if err != nil || json.Unmarshal(data, &job) != nil {
		m.cfg.Logger.Warn("update_history_unavailable")
		return
	}
	m.job = &job
	for i, d := range job.Devices {
		if d.ID != m.self.ID {
			old := d
			old.State = "offline"
			m.known[d.ID] = old
		}
		if !job.Running {
			continue
		}
		switch d.State {
		case "queued":
			job.Devices[i].State = "interrupted"
		case "updating":
			job.Devices[i].State = "unconfirmed"
			if d.ID == m.self.ID && m.self.Version == job.Version && time.Now().Unix() < job.Deadline {
				job.Devices[i].State = "updated"
			}
		}
	}
	if job.Running {
		job.Running = false
		if m.save() != nil {
			m.cfg.Logger.Warn("update_history_save_failed")
		}
	}
}

// All methods except the worker run with m.mu held. Persist the exact set
// before sending anything. Never replay a saved command on a later connection.
func (m *Manager) begin(id string, req request) bool {
	if m.path == "" || m.ctx.Err() != nil || (m.job != nil && (m.job.Running || m.job.ID == id)) {
		return false
	}
	view := preview(m.state(), req.Origin, req.Version)
	if req.Plan != scopedPlan(view.Plan, req.Target) {
		return false
	}
	if req.Target != "" {
		i := slices.IndexFunc(view.Devices, func(d Device) bool { return d.ID == req.Target })
		if i < 0 {
			return false
		}
		view.Devices = view.Devices[i : i+1]
	}
	anyTarget := false
	for i, d := range view.Devices {
		if d.State == "ready" {
			view.Devices[i].State = "queued"
			anyTarget = true
		}
	}
	if !anyTarget {
		return false
	}
	old := m.job
	m.job = &Job{ID: id, Version: req.Version, Running: true, Devices: view.Devices}
	if m.save() != nil {
		m.job = old
		m.cfg.Logger.Warn("update_history_save_failed")
		return false
	}
	m.publish()
	go m.run(id)
	return true
}

func (m *Manager) run(id string) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case now := <-ticker.C:
			m.mu.Lock()
			if m.job.ID != id || !m.job.Running || m.ctx.Err() != nil {
				m.mu.Unlock()
				return
			}
			m.advance(now)
			m.mu.Unlock()
		}
	}
}

// Work through the tree from its deepest level to the root. Reconnection
// with a new session AND the requested version is the success signal.
func (m *Manager) advance(now time.Time) {
	job := m.job
	live := m.connected()
	depth := -1
	waiting, changed := false, false
	for i := range job.Devices {
		d := &job.Devices[i]
		current, ok := live[d.ID]
		switch d.State {
		case "updating":
			switch {
			case now.Unix() >= job.Deadline:
				d.State = "unconfirmed"
				changed = true
			case ok && current.State == "" && current.Instance != d.Instance && current.Version == job.Version:
				d.State = "updated"
				changed = true
			default:
				waiting = true
			}
		case "queued":
			if !ok || current.State != "" || current.Instance != d.Instance {
				d.State = "disconnected"
				changed = true
				continue
			}
			depth = max(depth, d.Depth)
		}
	}
	if waiting {
		if changed {
			m.record()
		}
		return
	}
	if depth < 0 {
		job.Running = false
		m.record()
		return
	}
	job.Deadline = now.Add(waveTimeout).Unix()
	var wave []command
	for i := range job.Devices {
		d := &job.Devices[i]
		if d.State == "queued" && d.Depth == depth {
			d.State = "updating"
			wave = append(wave, command{d.ID, d.Instance, job.Version, job.Deadline})
		}
	}
	if !m.record() {
		return
	}
	for _, cmd := range wave {
		if !m.route(job.ID, cmd) {
			m.fail(job.ID, cmd.Target)
		}
	}
}

func (m *Manager) record() bool {
	err := m.save()
	if err != nil {
		m.cfg.Logger.Warn("update_history_save_failed")
		m.job.Running = false
		for i, d := range m.job.Devices {
			if d.State == "queued" || d.State == "updating" {
				m.job.Devices[i].State = "interrupted"
			}
		}
	}
	m.publish()
	return err == nil
}

func (m *Manager) route(id string, cmd command) bool {
	deadline := time.Unix(cmd.Deadline, 0)
	if m.ctx.Err() != nil || time.Until(deadline) <= 0 || time.Until(deadline) > waveTimeout+time.Minute {
		return false
	}
	if cmd.Target != m.self.ID {
		for link, devices := range m.children {
			if slices.ContainsFunc(devices, func(d Device) bool { return d.ID == cmd.Target && d.Instance == cmd.Instance && d.State == "" }) {
				return link.enqueue(applyType, id, cmd)
			}
		}
		return false
	}
	if m.lastID == id {
		return true
	}
	cmp, err := updates.CompareVersion(cmd.Version, m.self.Version)
	if err != nil || cmp <= 0 || m.installing || !m.self.Supported || cmd.Instance != m.self.Instance ||
		(!m.cfg.Allow && (m.consent != id || m.approvedVersion != cmd.Version)) {
		return false
	}
	m.lastID = id
	m.installing = true
	// The apply command may arrive before the coalesced job state.
	m.answer(id, true)
	m.consent = ""
	go func() {
		ctx, cancel := context.WithDeadline(m.ctx, deadline)
		defer cancel()
		if err := m.cfg.Install(ctx, cmd.Version); err != nil {
			m.cfg.Logger.Warn("device_update_failed", "version", cmd.Version)
			m.mu.Lock()
			m.installing = false
			m.fail(id, cmd.Target)
			m.mu.Unlock()
		}
	}()
	return true
}

func (m *Manager) fail(id, target string) {
	if m.cfg.Parent {
		if m.parent != nil {
			m.parent.enqueue(failedType, id, target)
		}
		return
	}
	if m.job == nil || m.job.ID != id || !m.job.Running {
		return
	}
	for i, d := range m.job.Devices {
		if d.ID == target && d.State == "updating" {
			m.job.Devices[i].State = "failed"
			m.record()
			return
		}
	}
}
