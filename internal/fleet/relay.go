package fleet

import (
	"context"

	"token-monitor-turzx/internal/fault"
)

// The desktop keeps update verification and the installer in the interactive
// session. The service owns the only live Hub session and its reviewed plan.
func NewWorker(version string, install func(context.Context, string) error) *Service {
	return &Service{version: version, install: install}
}

type Request struct {
	Method, Target, Instance, Version, Plan string
	Save                                    *RemoteConfigSave
}

type Reply struct {
	Overview Overview
	Devices  RemoteConfigStatus
	View     RemoteConfigView
}

type Relay func(context.Context, Request) (Reply, error)

func Route(s *Service, relay Relay) {
	if relay == nil {
		s.relay.Store(nil)
		return
	}
	s.active.Store(nil)
	s.relay.Store(&relay)
}

// Dispatch is only called from the local pipe. Neither the Hub protocol nor
// the remote configuration types have a service-management command.
func Dispatch(ctx context.Context, s *Service, req Request) (reply Reply, err error) {
	switch req.Method {
	case "overview":
		reply.Overview = s.overview(req.Version)
	case "start":
		err = s.start(ctx, req.Version, req.Plan)
	case "startDevice":
		err = s.startDevice(ctx, req.Plan, req.Target, req.Version)
	case "devices":
		reply.Devices = s.RemoteConfigStatus()
	case "get":
		reply.View, err = s.GetRemoteConfig(ctx, req.Target, req.Instance)
	case "save":
		if req.Save != nil {
			reply.View, err = s.SaveRemoteConfig(ctx, *req.Save)
			return
		}
		fallthrough
	default:
		err = fault.New("INVALID_REQUEST", "Unknown device operation.")
	}
	return
}
