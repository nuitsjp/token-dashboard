//go:build !server

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"token-monitor-turzx/internal/desktop"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/winservice"
)

// The desktop build is also the service image. Service and
// installer entry points return before Wails, WebView, USB and notifications.
var buildTokscaleSHA256 string

func defaultDataDirectory(id string) (string, error) {
	local, err := winservice.Current()
	if err != nil {
		return "", err
	}
	return local.DataDirectory(id)
}

func backgroundCommand(cfg appConfig) (bool, error) {
	if len(os.Args) < 2 {
		return false, nil
	}
	switch os.Args[1] {
	case "--service-admin":
		if len(os.Args) != 3 {
			return true, windows.ERROR_INVALID_PARAMETER
		}
		return true, winservice.ServeAdmin(os.Args[2], buildTokscaleSHA256)
	case "--service":
		if len(os.Args) != 5 {
			return true, windows.ERROR_INVALID_PARAMETER
		}
		local, err := winservice.ForService(os.Args[2], os.Args[3], os.Args[4])
		if err != nil {
			return true, err
		}
		return true, runService(local, cfg, os.Args[2], os.Args[4])
	case "--update-service", "--uninstall-service":
		local, err := winservice.Current()
		if err != nil {
			return true, err
		}
		status, err := local.Status()
		if err != nil {
			return true, err
		}
		if os.Args[1] == "--uninstall-service" {
			if err := local.RemoveHubFirewall(); err != nil {
				return true, err
			}
		}
		if !status.Registered {
			return true, nil
		}
		admin, err := local.Elevate()
		if err != nil {
			return true, err
		}
		defer admin.Close()
		if os.Args[1] == "--update-service" {
			return true, admin.Update()
		}
		if err := admin.Stop(); err != nil {
			return true, err
		}
		if err := admin.Remove(); err != nil {
			if status.State == svc.Running {
				err = errors.Join(err, admin.Start())
			}
			return true, err
		}
		return true, nil
	default:
		return false, nil
	}
}

type background struct {
	ctx      context.Context
	worker   usageWorker
	controls *desktop.Controls
	setMenu  func(bool)
	local    winservice.Local

	mu                         sync.Mutex
	switching, tray, connected atomic.Bool
	stop                       func()
}

func startBackground(ctx context.Context, w usageWorker, c *desktop.Controls, setMenu func(bool)) (func(), error) {
	local, err := winservice.Current()
	if err != nil {
		return nil, err
	}
	w.settings.Firewall = local.HubFirewall
	b := &background{ctx: ctx, worker: w, controls: c, setMenu: setMenu, local: local}
	c.Background = b.status
	c.SwitchBackground = b.change
	status, err := local.Status()
	switch {
	case err != nil:
		w.logger.Warn("service_query_failed", "cause", err)
		settings.RouteWrites(w.settings, blocked)
	case status.Registered:
		if !b.sameDirectory(status) {
			settings.RouteWrites(w.settings, blocked)
		} else {
			b.startClient(false)
		}
	case !status.Registered:
		if err := b.startTray(false); err != nil {
			return nil, err
		}
	}
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.stopCurrent()
	}, nil
}

func (b *background) sameDirectory(status winservice.Status) bool {
	return strings.EqualFold(filepath.Clean(status.DataDir), filepath.Clean(b.worker.dir))
}

func (b *background) status() (desktop.BackgroundState, error) {
	if b.switching.Load() {
		mode := "service"
		if b.tray.Load() {
			mode = "tray"
		}
		return desktop.BackgroundState{Mode: mode, Status: "switching"}, nil
	}
	state, err := b.local.Status()
	if err != nil {
		return desktop.BackgroundState{}, fault.New("SERVICE_QUERY", fmt.Sprintf("Cannot check the Windows service. %v", err))
	}
	if !state.Registered {
		if !b.tray.Load() {
			return desktop.BackgroundState{Mode: "service", Status: "error", Detail: "The service registration is missing. Select System tray to resume."}, nil
		}
		return desktop.BackgroundState{Mode: "tray", Status: "running"}, nil
	}
	result := desktop.BackgroundState{Mode: "service", Status: "stopped"}
	switch {
	case !b.sameDirectory(state):
		result.Status, result.Detail = "error", "The service uses a different data directory. Open the app with its registered settings."
	case state.StartType != windows.SERVICE_AUTO_START:
		result.Status, result.Detail = "error", "The service is not configured to start with Windows. Select System tray to remove the registration."
	case state.State == svc.StartPending || state.State == svc.StopPending:
		result.Status = "switching"
	case state.State == svc.Running && b.connected.Load():
		result.Status = "running"
	case state.State == svc.Running:
		result.Status, result.Detail = "error", "The service is running but its local connection is unavailable."
	case state.State == svc.Stopped && state.Win32ExitCode != 0:
		result.Status, result.Detail = "error", fmt.Sprintf("Windows stopped the service. %v", windows.Errno(state.Win32ExitCode))
	}
	return result, nil
}

func blocked(settings.Commit) error {
	return fault.New("BUSY", "The background worker is unavailable. Try again once it is running.")
}

func (b *background) startTray(wait bool) error {
	release, err := b.local.ClaimWorker()
	if err != nil {
		return err
	}
	fleet.Route(b.worker.fleet, nil)
	ctx, cancel := context.WithCancel(b.ctx)
	var started chan error
	if wait {
		started = make(chan error, 1)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer release()
		b.worker.run(ctx, started)
	}()
	b.stop = func() { cancel(); <-done }
	if wait {
		if err := <-started; err != nil {
			b.stopCurrent()
			return err
		}
	}
	b.tray.Store(true)
	return nil
}

func (b *background) startClient(wait bool) error {
	ctx, cancel := context.WithCancel(b.ctx)
	var started chan error
	if wait {
		started = make(chan error, 1)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.follow(ctx, started)
	}()
	b.stop = func() { cancel(); <-done }
	if wait {
		if err := <-started; err != nil {
			b.stopCurrent()
			return err
		}
	}
	fleet.Route(b.worker.fleet, b.relay)
	settings.RouteWrites(b.worker.settings, b.commit)
	return nil
}

func (b *background) stopCurrent() {
	if b.stop != nil {
		b.stop()
		b.stop = nil
	}
	b.tray.Store(false)
	b.connected.Store(false)
}

func (b *background) change(mode string) (desktop.BackgroundState, error) {
	if !b.mu.TryLock() {
		return desktop.BackgroundState{}, fault.New("BUSY", "A switch is in progress.")
	}
	defer b.mu.Unlock()
	b.switching.Store(true)
	err := b.transfer(mode)
	b.switching.Store(false)
	state, queryErr := b.status()
	if queryErr != nil {
		return state, queryErr
	}
	b.setMenu(state.Mode == "service")
	b.controls.Emit("settings:changed", nil)
	if err != nil && !errors.Is(err, windows.ERROR_CANCELLED) {
		b.worker.logger.Warn("background_switch_failed", "cause", err)
		return state, fault.New("SERVICE_SWITCH", fmt.Sprintf("Could not switch background operation. %v", err))
	}
	return state, nil
}

func (b *background) transfer(mode string) error {
	state, err := b.local.Status()
	if err != nil {
		return err
	}
	if state.Registered && !b.sameDirectory(state) {
		return errors.New("the service uses a different data directory")
	}
	if !state.Registered && mode == "tray" {
		if b.tray.Load() {
			return nil
		}
		b.stopCurrent()
		if err := b.startTray(true); err != nil {
			return err
		}
		settings.RouteWrites(b.worker.settings, nil)
		return nil
	}
	if state.Registered && mode == "service" {
		return nil
	}
	admin, err := b.local.Elevate()
	if err != nil {
		return err
	}
	defer admin.Close()
	if mode == "service" {
		err = b.toService(admin)
	} else {
		err = b.toTray(admin, state.State == svc.Running)
	}
	if err != nil {
		return err
	}
	port, profiles, err := settings.FirewallTarget(b.worker.settings)
	if err != nil {
		return err
	}
	return admin.MoveHubFirewall(port, profiles)
}

func (b *background) toService(admin *winservice.Admin) error {
	// Registration happens before the tray is stopped.
	if err := admin.Register(b.worker.dir); err != nil {
		return err
	}
	if err := settings.PreserveIdentity(b.worker.settings); err != nil {
		return errors.Join(err, admin.Remove())
	}
	settings.RouteWrites(b.worker.settings, blocked)
	b.stopCurrent()
	err := admin.Start()
	if err == nil {
		err = b.startClient(true)
	}
	if err == nil {
		err = admin.EnableAutoStart()
	}
	if err == nil {
		return nil
	}
	// Do not start the tray until the previous worker is known to have exited.
	b.stopCurrent()
	if stopErr := admin.Stop(); stopErr != nil {
		b.startClient(false)
		return errors.Join(err, stopErr)
	}
	if removeErr := admin.Remove(); removeErr != nil {
		registered, queryErr := b.local.Status()
		err = errors.Join(err, removeErr, queryErr)
		if queryErr != nil || registered.Registered {
			b.startClient(false)
			return err
		}
	}
	if restoreErr := b.startTray(true); restoreErr != nil {
		return errors.Join(err, restoreErr)
	}
	settings.RouteWrites(b.worker.settings, nil)
	return err
}

func (b *background) toTray(admin *winservice.Admin, running bool) error {
	settings.RouteWrites(b.worker.settings, blocked)
	b.stopCurrent()
	if err := admin.Stop(); err != nil {
		b.startClient(false)
		return err
	}
	err := b.startTray(true)
	if err == nil {
		err = admin.Remove()
		if err == nil {
			settings.RouteWrites(b.worker.settings, nil)
			return nil
		}
		status, queryErr := b.local.Status()
		if queryErr == nil && !status.Registered {
			settings.RouteWrites(b.worker.settings, nil)
			return err
		}
		err = errors.Join(err, queryErr)
		b.stopCurrent()
	}
	if running {
		err = errors.Join(err, admin.Start())
	}
	b.startClient(false)
	return err
}
