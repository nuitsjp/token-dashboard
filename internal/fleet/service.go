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
