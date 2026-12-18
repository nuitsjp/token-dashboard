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
	active  atomic.Pointer[Manager]
	updater *updates.Service
	version string
	quit    func()
}

func NewService(updater *updates.Service, version string, quit func()) *Service {
	return &Service{updater: updater, version: version, quit: quit}
}

func Attach(s *Service, ctx context.Context, cfg Config) *Manager {
	cfg.Version = s.version
	if s.quit != nil && s.updater.GetStatus().Configured {
		cfg.Install = func(ctx context.Context, version string) error {
			if err := updates.ApplyVersion(ctx, s.updater, version); err != nil {
				return err
			}
			s.quit()
			return nil
		}
	}
	m := New(ctx, cfg)
	s.active.Store(m)
	return m
}

func (s *Service) target() string {
	status := s.updater.GetStatus()
	if status.Phase == "ready" || (status.Phase == "checked" && !status.Available) {
		return status.Version
	}
	return ""
}

func (s *Service) Overview() Overview {
	m := s.active.Load()
	if m == nil {
		return Overview{Access: "local", Devices: []Device{}}
	}
	version := s.target()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.overview(version)
}

func (s *Service) Start(ctx context.Context, plan string) error {
	m := s.active.Load()
	if m == nil || m.start(ctx, s.target(), plan) != nil {
		return fault.New("UPDATE_REJECTED", "Review the devices and Hub connection before updating.")
	}
	return nil
}

func (s *Service) StartDevice(ctx context.Context, plan, target, version string) error {
	m := s.active.Load()
	if m == nil || target == "" || version == "" || version != s.target() {
		return fault.New("UPDATE_REJECTED", "Review the device and available version again.")
	}
	if plan == "" {
		m.mu.Lock()
		local := target == m.self.ID && m.overview(version).Access != "admin" && m.cfg.Install != nil && m.ctx.Err() == nil
		m.mu.Unlock()
		if !local || s.updater.GetStatus().Phase != "ready" {
			return fault.New("UPDATE_REJECTED", "Review this PC before updating.")
		}
		return m.cfg.Install(ctx, version)
	}
	if m.startUpdate(ctx, version, plan, target) != nil {
		return fault.New("UPDATE_REJECTED", "Device update rejected. Check the connection, permissions and Hub support for individual updates.")
	}
	return nil
}

func (s *Service) RemoteConfigStatus() RemoteConfigStatus {
	m := s.active.Load()
	if m == nil {
		return RemoteConfigStatus{Access: "local", Devices: []RemoteDevice{}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.remoteConfigStatus()
}

func (s *Service) GetRemoteConfig(ctx context.Context, targetID, instance string) (RemoteConfigView, error) {
	m := s.active.Load()
	if m == nil {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
	}
	return m.requestConfig(ctx, configGetType, configRequest{Target: targetID, Instance: instance})
}

func (s *Service) SaveRemoteConfig(ctx context.Context, req RemoteConfigSave) (RemoteConfigView, error) {
	m := s.active.Load()
	if m == nil {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration requires an active Hub connection.")
	}
	saveReq := req
	return m.requestConfig(ctx, configSetType, configRequest{Target: req.TargetID, Instance: req.Instance, Save: &saveReq})
}
