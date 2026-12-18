package winservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// Start and Stop wait for the SCM to confirm the requested state. An accepted
// command by itself is not evidence that the worker started or released its files.
func (l Local) Start(ctx context.Context) error {
	return l.transition(ctx, svc.Running)
}

func (l Local) Stop(ctx context.Context) error {
	return l.transition(ctx, svc.Stopped)
}

func (l Local) transition(ctx context.Context, want svc.State) error {
	access := uint32(windows.SERVICE_START)
	if want == svc.Stopped {
		access = windows.SERVICE_STOP
	}
	s, _, err := l.open(access)
	if err != nil {
		return err
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	sent := false
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("wait for service state %d: %w", want, err)
		}
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == want {
			if want == svc.Stopped {
				return l.waitForImageRelease(ctx)
			}
			return nil
		}
		switch status.State {
		case svc.StartPending, svc.StopPending:
			// Only send control requests to a service in a stable state.
		case svc.Stopped:
			if sent {
				return fmt.Errorf("service stopped during startup (Windows %d, service %d)",
					status.Win32ExitCode, status.ServiceSpecificExitCode)
			}
			if err := s.Start(); err != nil {
				return fmt.Errorf("start service: %w", err)
			}
			sent = true
		case svc.Running:
			if !sent {
				if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
					return fmt.Errorf("stop service: %w", err)
				}
				sent = true
			}
		default:
			return fmt.Errorf("unexpected service state %d", status.State)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

// SCM may report Stopped before Windows releases the mapped image. Probe the
// installed file without writing or truncating it. Even an administrator may
// not be able to open a restricted LocalSystem process for synchronization.
func (l Local) waitForImageRelease(ctx context.Context) error {
	exe, err := l.Executable()
	if err != nil {
		return err
	}
	for {
		f, err := os.OpenFile(exe, os.O_WRONLY, 0)
		if err == nil {
			return f.Close()
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for service executable to be released: %w", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l Local) EnableAutoStart() error {
	s, _, err := l.open(windows.SERVICE_CHANGE_CONFIG)
	if err != nil {
		return err
	}
	defer s.Close()
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_AUTO_START,
		windows.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil)
}

// Unregister never stops a running service. DeleteService only marks it for
// deletion, so release our handle and wait until the entry is actually gone.
func (l Local) Unregister(ctx context.Context) error {
	s, _, err := l.open(windows.DELETE)
	if err != nil {
		return err
	}
	status, err := s.Query()
	if err == nil && status.State != svc.Stopped {
		err = errors.New("stop the service before unregistering it")
	}
	if err == nil {
		err = s.Delete()
	}
	s.Close()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		current, err := l.Status()
		if err == nil && !current.Registered {
			return nil
		}
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for service removal: %w", ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}
