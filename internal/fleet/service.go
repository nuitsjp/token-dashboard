package fleet

import (
	"context"
	"sync/atomic"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/updates"
)

// Service is the desktop boundary. The UI can return a reviewed plan hash,
// never a command, installer name, release URL or a version of its own choice.
type Service struct {
	WriteClipboard func(string) bool
	OnChange       func()
	active         atomic.Pointer[Manager]
	relay          atomic.Pointer[Relay]
	desktops       atomic.Int32
	install        func(context.Context, string) error
	updater        *updates.Service
	version        string
	quit           func()
}

func NewService(updater *updates.Service, version string, quit func()) *Service {
	return &Service{updater: updater, version: version, quit: quit}
}

func Attach(s *Service, ctx context.Context, cfg Config) *Manager {
	cfg.Version = s.version
	if cfg.OnChange == nil {
		cfg.OnChange = s.OnChange
	}
	if s.install != nil {
		cfg.Install = s.install
	}
	if s.quit != nil && s.updater.GetStatus().Configured {
		cfg.Install = func(ctx context.Context, version string) error {
			return InstallOnDesktop(ctx, s, version)
		}
	}
	m := New(ctx, cfg)
	s.active.Store(m)
	if s.install != nil {
		s.refreshInstaller()
	}
	return m
}

func (s *Service) target() string {
	if s.updater == nil {
		return ""
	}
	status := s.updater.GetStatus()
	if status.Phase == "ready" || (status.Phase == "checked" && !status.Available) {
		return status.Version
	}
	return ""
}

func InstallOnDesktop(ctx context.Context, s *Service, version string) error {
	if s.quit == nil || !s.updater.GetStatus().Configured {
		return fault.New("UPDATE_REJECTED", "Desktop updates are not configured.")
	}
	if err := updates.ApplyVersion(ctx, s.updater, version); err != nil {
		return err
	}
	s.quit()
	return nil
}

func (s *Service) Overview() Overview {
	version := s.target()
	if relay := s.relay.Load(); relay != nil {
		reply, err := (*relay)(context.Background(), Request{Method: "overview", Version: version})
		if err != nil {
			return Overview{Access: "offline", Devices: []Device{}}
		}
		return reply.Overview
	}
	return s.overview(version)
}

func (s *Service) overview(version string) Overview {
	m := s.active.Load()
	if m == nil {
		return Overview{Access: "local", Devices: []Device{}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.overview(version)
}

func (s *Service) Start(ctx context.Context, plan string) error {
	version := s.target()
	if relay := s.relay.Load(); relay != nil {
		_, err := (*relay)(ctx, Request{Method: "start", Plan: plan, Version: version})
		return err
	}
	return s.start(ctx, version, plan)
}

func (s *Service) start(ctx context.Context, version, plan string) error {
	m := s.active.Load()
	if m == nil || m.start(ctx, version, plan) != nil {
		return fault.New("UPDATE_REJECTED", "Review the devices and Hub connection before updating.")
	}
	return nil
}

func (s *Service) StartDevice(ctx context.Context, plan, target, version string) error {
	if target == "" || version == "" || version != s.target() {
		return fault.New("UPDATE_REJECTED", "Review the device and available version again.")
	}
	if plan == "" && s.updater.GetStatus().Phase != "ready" {
		return fault.New("UPDATE_REJECTED", "Review this PC before updating.")
	}
	var err error
	if relay := s.relay.Load(); relay != nil {
		_, err = (*relay)(ctx, Request{Method: "startDevice", Plan: plan, Target: target, Version: version})
	} else {
		err = s.startDevice(ctx, plan, target, version)
	}
	if err != nil || plan != "" {
		return err
	}
	return InstallOnDesktop(ctx, s, version)
}

// Only the owner of the live Hub session can authorize a device update.
// An empty plan authorizes a local installation on the interactive desktop.
func (s *Service) startDevice(ctx context.Context, plan, target, version string) error {
	m := s.active.Load()
	if m == nil || target == "" || version == "" {
		return fault.New("UPDATE_REJECTED", "Review the device and available version again.")
	}
	if plan == "" {
		m.mu.Lock()
		local := target == m.self.ID && m.overview(version).Access != "admin" && m.self.Supported && m.ctx.Err() == nil
		m.mu.Unlock()
		if !local {
			return fault.New("UPDATE_REJECTED", "Review this PC before updating.")
		}
		return nil
	}
	if m.startUpdate(ctx, version, plan, target) != nil {
		return fault.New("UPDATE_REJECTED", "Device update rejected. Check the connection and Hub support for individual updates.")
	}
	return nil
}

func (s *Service) RemoteConfigStatus() RemoteConfigStatus {
	if relay := s.relay.Load(); relay != nil {
		reply, err := (*relay)(context.Background(), Request{Method: "devices"})
		if err != nil {
			return RemoteConfigStatus{Access: "offline", Devices: []RemoteDevice{}}
		}
		return reply.Devices
	}
	m := s.active.Load()
	if m == nil {
		return RemoteConfigStatus{Access: "local", Devices: []RemoteDevice{}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.remoteConfigStatus()
}

func (s *Service) GetRemoteConfig(ctx context.Context, targetID, instance string) (RemoteConfigView, error) {
	if relay := s.relay.Load(); relay != nil {
		reply, err := (*relay)(ctx, Request{Method: "get", Target: targetID, Instance: instance})
		return reply.View, err
	}
	m := s.active.Load()
	if m == nil {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
	}
	return m.requestConfig(ctx, configGetType, configRequest{Target: targetID, Instance: instance})
}

func (s *Service) SaveRemoteConfig(ctx context.Context, req RemoteConfigSave) (RemoteConfigView, error) {
	if relay := s.relay.Load(); relay != nil {
		reply, err := (*relay)(ctx, Request{Method: "save", Save: &req})
		return reply.View, err
	}
	m := s.active.Load()
	if m == nil {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
	}
	saveReq := req
	return m.requestConfig(ctx, configSetType, configRequest{Target: req.TargetID, Instance: req.Instance, Save: &saveReq})
}

func (s *Service) remoteAction(ctx context.Context, cmd Request) (string, error) {
	if relay := s.relay.Load(); relay != nil {
		r, err := (*relay)(ctx, cmd)
		return r.Value, err
	}
	m := s.active.Load()
	if m == nil {
		return "", fault.New("REMOTE_CONFIG_UNAVAILABLE", "No active Hub connection.")
	}
	r, err := m.exchange(ctx, cmd.Method, configRequest{Target: cmd.Target, Instance: cmd.Instance, Address: cmd.Address, Display: cmd.Display, Send: cmd.Send, Read: cmd.Read})
	return r.Value, err
}

func (s *Service) CopyRemoteConnectionString(ctx context.Context, targetID, instance, address string, display bool) error {
	value, err := s.remoteAction(ctx, Request{Method: configInviteType, Target: targetID, Instance: instance, Address: address, Display: display})
	if err != nil {
		return err
	}
	if value == "" || s.WriteClipboard == nil || !s.WriteClipboard(value) {
		return fault.New("CLIPBOARD_UNAVAILABLE", "Could not copy the connection string.")
	}
	return nil
}

func (s *Service) TestRemoteConnection(ctx context.Context, targetID, instance, address, send, read string) (string, error) {
	return s.remoteAction(ctx, Request{Method: configTestType, Target: targetID, Instance: instance, Address: address, Send: send, Read: read})
}
