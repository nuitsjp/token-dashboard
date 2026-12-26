//go:build !server

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"time"

	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/diagnostics"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/usage"
	"token-monitor-turzx/internal/winservice"
)

// This protocol exists only on the SID-restricted local pipe. Hub clients
// never receive a handle to it. In particular it has no service control verbs.
type workerRequest struct {
	Watch  bool
	Commit *settings.Commit
	Fleet  *fleet.Request
	Limits *hubstore.Limits
}

type workerReply struct {
	FleetChanged bool               `json:",omitempty"`
	Error        *fault.Error       `json:",omitempty"`
	Usage        *usage.Publication `json:",omitempty"`
	Connection   *usage.Connection  `json:",omitempty"`
	Reload       bool               `json:",omitempty"`
	Fleet        *fleet.Reply       `json:",omitempty"`
	Install      string             `json:",omitempty"`
	Deadline     time.Time          `json:",omitzero"`
}

type installRequest struct {
	version  string
	deadline time.Time
	result   chan error
}

type pipeServer struct {
	fleetChanged chan struct{}
	worker       usageWorker
	reload       chan struct{}
	install      chan installRequest
}

func runService(local winservice.Local, cfg appConfig, dir, home string) error {
	return local.Run(func(ctx context.Context, ready func()) error {
		// The service has no console, even when testing a development build.
		logger, logs, err := diagnostics.Open(filepath.Join(dir, "logs", "service"), true)
		if err != nil {
			return err
		}
		defer logs.Close()
		release, err := local.ClaimWorker()
		if err != nil {
			logger.Error("service_worker_conflict", "cause", err)
			return err
		}
		defer release()
		ln, err := local.Listen()
		if err != nil {
			logger.Error("service_pipe_failed", "cause", err)
			return err
		}
		defer ln.Close()
		s := &pipeServer{fleetChanged: make(chan struct{}, 1), reload: make(chan struct{}, 1), install: make(chan installRequest)}
		var install func(context.Context, string) error
		if cfg.UpdateSource != "" && cfg.UpdatePublicKey != "" {
			install = s.installOnDesktop
		}
		store := settings.New(filepath.Join(dir, "settings.json"), cfg.ID, nil, logger)
		changed := make(chan struct{}, 1)
		s.worker = usageWorker{
			settings: store, state: usage.NewState(), logger: logger, changed: changed,
			dir: dir, fleet: fleet.NewWorker(cfg.Version, install), version: cfg.Version,
			historyHome: home, limits: make(chan hubstore.Limits, 1),
		}
		s.worker.fleet.OnChange = func() {
			select {
			case s.fleetChanged <- struct{}{}:
			default:
			}
		}
		store.OnSaved = func() {
			select {
			case changed <- struct{}{}:
			default:
			}
			select {
			case s.reload <- struct{}{}:
			default:
			}
		}
		store.OnRolesSaved = store.OnSaved
		if err := s.serve(ctx, ln, ready); err != nil {
			logger.Error("service_failed", "cause", err)
			return err
		}
		return nil
	})
}

func (s *pipeServer) serve(ctx context.Context, ln net.Listener, ready func()) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	started := make(chan error, 1)
	wg.Go(func() { s.worker.run(ctx, started) })
	if err := <-started; err != nil {
		return err
	}
	wg.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				ln.Close()
				return
			case now := <-tick.C:
				s.worker.state.RefreshActivity(now)
			}
		}
	})
	ready()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Go(func() {
			defer conn.Close()
			closeOnStop := context.AfterFunc(ctx, func() { conn.Close() })
			defer closeOnStop()
			s.handle(ctx, conn)
		})
	}
}

func (s *pipeServer) handle(ctx context.Context, conn net.Conn) {
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	var req workerRequest
	if err := json.NewDecoder(io.LimitReader(conn, 8<<20)).Decode(&req); err != nil {
		return
	}
	var reply workerReply
	var err error
	switch {
	case req.Watch:
		conn.SetDeadline(time.Time{})
		s.watch(ctx, conn)
		return
	case req.Commit != nil:
		err = settings.ApplyCommit(s.worker.settings, *req.Commit)
	case req.Limits != nil:
		select {
		case s.worker.limits <- *req.Limits:
		default:
			err = fault.New("BUSY", "A limits update is still pending.")
		}
	case req.Fleet != nil:
		var result fleet.Reply
		result, err = fleet.Dispatch(ctx, s.worker.fleet, *req.Fleet)
		reply.Fleet = &result
	default:
		err = fault.New("INVALID_REQUEST", "Unknown local operation.")
	}
	if err != nil {
		reply.Error = fault.Public(fault.Boundary(s.worker.logger, "service.request", err))
	}
	_ = json.NewEncoder(conn).Encode(reply)
}

func (s *pipeServer) installOnDesktop(ctx context.Context, version string) error {
	deadline, _ := ctx.Deadline()
	req := installRequest{version, deadline, make(chan error, 1)}
	select {
	case s.install <- req:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("no desktop session for the installer")
	}
	select {
	case err := <-req.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *pipeServer) watch(ctx context.Context, conn net.Conn) {
	disconnect := fleet.DesktopConnected(s.worker.fleet)
	defer disconnect()
	state := s.worker.state
	ch, unsub := state.Subscribe()
	defer unsub()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	out := json.NewEncoder(conn)
	sendUsage, sendLinks := true, true
	var historyVersion string
	for {
		var msg workerReply
		var install *installRequest
		if !sendUsage {
			select {
			case <-ctx.Done():
				return
			case <-ch:
				sendUsage, sendLinks = true, true
			case <-state.ConnectionChanged():
				sendLinks = true
			case <-s.fleetChanged:
				msg.FleetChanged = true
			case <-s.reload:
				msg.Reload = true
			case <-heartbeat.C:
			case req := <-s.install:
				install = &req
				msg.Install, msg.Deadline = req.version, req.deadline
			}
		}
		if sendUsage {
			data := state.Publish(historyVersion)
			historyVersion = data.HistoryVersion
			msg.Usage = &data
			sendUsage = false
		}
		if sendLinks {
			links := state.Connection()
			msg.Connection = &links
			sendLinks = false
		}
		conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
		if err := out.Encode(msg); err != nil {
			if install != nil {
				install.result <- err
			}
			return
		}
		if install != nil {
			conn.SetReadDeadline(install.deadline)
			var ok bool
			err := json.NewDecoder(conn).Decode(&ok)
			if err == nil && !ok {
				err = errors.New("desktop rejected the update")
			}
			install.result <- err
			if err != nil {
				return
			}
		}
	}
}

func (b *background) request(ctx context.Context, req workerRequest) (workerReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	conn, err := b.local.Dial(ctx)
	if err != nil {
		return workerReply{}, serviceUnavailable(err)
	}
	defer conn.Close()
	closeOnStop := context.AfterFunc(ctx, func() { conn.Close() })
	defer closeOnStop()
	var reply workerReply
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return reply, serviceUnavailable(err)
	}
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return reply, serviceUnavailable(err)
	}
	if reply.Error != nil {
		return reply, reply.Error
	}
	return reply, nil
}

func serviceUnavailable(err error) error {
	return fault.New("SERVICE_UNAVAILABLE", fmt.Sprintf("Cannot reach the Windows service. %v", err))
}

func (b *background) relay(ctx context.Context, cmd fleet.Request) (fleet.Reply, error) {
	reply, err := b.request(ctx, workerRequest{Fleet: &cmd})
	if err != nil {
		return fleet.Reply{}, err
	}
	if reply.Fleet == nil {
		return fleet.Reply{}, fault.New("INVALID_REPLY", "No device response.")
	}
	return *reply.Fleet, nil
}

func (b *background) commit(change settings.Commit) error {
	_, err := b.request(b.ctx, workerRequest{Commit: &change})
	return err
}

// A lost connection never starts a second collector. Reconnect only to the
// registered service, including after an administrator restarts it.
func (b *background) follow(ctx context.Context, first chan<- error) {
	report := func(err error) {
		if first != nil {
			first <- err
			first = nil
		}
	}
	for {
		err := b.receive(ctx, report)
		report(err)
		b.connected.Store(false)
		if ctx.Err() != nil {
			return
		}
		b.worker.state.InvalidateConnection()
		b.controls.Emit("connection:changed", nil)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (b *background) receive(ctx context.Context, report func(error)) error {
	dial, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, err := b.local.Dial(dial)
	cancel()
	if err != nil {
		return err
	}
	defer conn.Close()
	closeOnStop := context.AfterFunc(ctx, func() { conn.Close() })
	defer closeOnStop()
	if err := json.NewEncoder(conn).Encode(workerRequest{Watch: true}); err != nil {
		return err
	}
	in := json.NewDecoder(conn)
	// This cache belongs to one ordered pipe. A reconnect starts with a full table.
	var history *usage.History
	var stopPersonal func()
	defer func() {
		if stopPersonal != nil {
			stopPersonal()
		}
	}()
	for {
		conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		var event workerReply
		if err := in.Decode(&event); err != nil {
			return err
		}
		if p := event.Usage; p != nil {
			if p.HistoryVersion != "" && p.History == nil {
				p.History = history
			}
			history = p.History
		}
		b.worker.state.Receive(event.Usage, event.Connection)
		if !b.connected.Swap(true) {
			report(nil)
			event.Reload = true
		}
		if event.FleetChanged || event.Reload {
			b.controls.Emit("fleet:changed", nil)
		}
		if event.Reload {
			b.controls.Emit("settings:changed", nil)
			if stopPersonal != nil {
				stopPersonal()
			}
			stopPersonal = b.startPersonal(ctx)
		}
		if event.Install != "" {
			applyCtx, cancel := context.WithDeadline(ctx, event.Deadline)
			err := fleet.InstallOnDesktop(applyCtx, b.worker.fleet, event.Install)
			cancel()
			if err := json.NewEncoder(conn).Encode(err == nil); err != nil {
				return err
			}
		}
	}
}

func (b *background) startPersonal(ctx context.Context) func() {
	roles, err := settings.Roles(b.worker.settings)
	if err != nil || !roles.CollectorEnabled {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		collector.RunDesktop(ctx, tokscaleSiblingPath(), b.worker.dir, roles.CollectLimits, func(limits hubstore.Limits) {
			if _, err := b.request(ctx, workerRequest{Limits: &limits}); err != nil && ctx.Err() == nil {
				b.worker.logger.Warn("service_limits_failed", "cause", err)
			}
		}, b.worker.logger)
	}()
	return func() { cancel(); <-done }
}
