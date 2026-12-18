package winservice

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// ClaimWorker holds a kernel object across desktop sessions and Session 0.
// The handle, not ownership by an OS thread, represents the running worker.
// The caller releases it only after the collector and Hub have shut down.
func (l Local) ClaimWorker() (func() error, error) {
	name := windows.StringToUTF16Ptr(`Global\` + l.Name() + "-worker")
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, errors.New("the Token Dashboard background worker is already running")
		}
		return nil, fmt.Errorf("reserve the background worker: %w", err)
	}
	return func() error { return windows.CloseHandle(handle) }, nil
}

// Run reports Running to the SCM only after the worker signals readiness.
// The worker must return after cancellation and release all resources first.
func (l Local) Run(worker func(context.Context, func()) error) error {
	return svc.Run(l.Name(), handler(worker))
}

type handler func(context.Context, func()) error

func (run handler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	state := svc.Status{State: svc.StartPending, WaitHint: 30000}
	changes <- state
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- run(ctx, func() { close(ready) }) }()
	started := ready
	for {
		select {
		case <-started:
			started = nil
			state = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
			changes <- state
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- state
			case svc.Stop, svc.Shutdown:
				started = nil
				state = svc.Status{State: svc.StopPending, WaitHint: 30000}
				changes <- state
				stop()
			}
		case err := <-done:
			if ctx.Err() == nil || (err != nil && !errors.Is(err, context.Canceled)) {
				return false, uint32(windows.ERROR_PROCESS_ABORTED)
			}
			return false, 0
		}
	}
}
