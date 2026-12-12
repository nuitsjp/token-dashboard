//go:build windows

package turzx

import (
	"context"
	"testing"
	"time"
	"unsafe"
)

func TestMonitorRunRegistersUSBNotificationAndRefreshes(t *testing.T) {
	if got := unsafe.Sizeof(cmNotifyFilter{}); got != 416 {
		t.Fatalf("cmNotifyFilter size = %d, want 416", got)
	}

	monitor := NewMonitor(nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- monitor.Run(ctx) }()

	select {
	case err := <-done:
		t.Fatalf("Monitor.Run returned before registration refresh: %v", err)
	case <-monitor.Changed():
		// A first Refresh always marks the monitor loaded and signals Changed,
		// even when no TURZX hardware is connected.
	case <-time.After(5 * time.Second):
		t.Fatal("Monitor.Run did not register and refresh within 5s")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Monitor.Run after cancellation = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Monitor.Run did not stop after cancellation")
	}
}
