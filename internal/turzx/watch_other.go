//go:build !windows

package turzx

import (
	"context"
	"slices"
	"sync"
)

type Monitor struct {
	mu      sync.Mutex
	devices []Device
	changed chan struct{}
	onEvent func()
}

func NewMonitor(onEvent func()) *Monitor {
	return &Monitor{changed: make(chan struct{}, 1), onEvent: onEvent}
}

func (m *Monitor) Changed() <-chan struct{} { return m.changed }

func (m *Monitor) List() ([]Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.devices), nil
}

func (m *Monitor) Refresh() ([]Device, error) { return m.List() }

func (m *Monitor) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}
