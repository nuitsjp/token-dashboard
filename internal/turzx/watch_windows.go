//go:build windows

package turzx

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procRegisterNotification   = cfgmgr32.NewProc("CM_Register_Notification")
	procUnregisterNotification = cfgmgr32.NewProc("CM_Unregister_Notification")
)

const (
	cmNotifyFilterTypeDeviceInterface = 0
	cmNotifyActionDeviceInterfaceArr  = 0
	cmNotifyActionDeviceInterfaceRem  = 1
)

// cmNotifyFilter matches CM_NOTIFY_FILTER for CM_NOTIFY_FILTER_TYPE_DEVICEINTERFACE.
type cmNotifyFilter struct {
	cbSize     uint32
	flags      uint32
	filterType uint32
	reserved   uint32
	classGUID  syscall.GUID
	// ClassGuid shares the union with WCHAR InstanceId[MAX_DEVICE_ID_LEN].
	padding [200*2 - unsafe.Sizeof(syscall.GUID{})]byte
}

// Monitor caches connected TURZX displays and refreshes only on Windows USB PnP notifications.
type Monitor struct {
	mu      sync.Mutex
	loaded  bool
	devices []Device
	err     error
	changed chan struct{}
	onEvent func()
}

// NewMonitor creates an event-driven TURZX device monitor.
func NewMonitor(onEvent func()) *Monitor {
	return &Monitor{changed: make(chan struct{}, 1), onEvent: onEvent}
}

// Changed returns a channel signaled whenever the connected USB device set changes.
func (m *Monitor) Changed() <-chan struct{} { return m.changed }

// List returns the cached TURZX device list, enumerating once on first call.
func (m *Monitor) List() ([]Device, error) {
	m.mu.Lock()
	if m.loaded {
		out := slices.Clone(m.devices)
		err := m.err
		m.mu.Unlock()
		return out, err
	}
	m.mu.Unlock()
	return m.Refresh()
}

// Refresh re-enumerates connected USB devices and notifies listeners if the list changed.
func (m *Monitor) Refresh() ([]Device, error) {
	devices, err := List()
	m.mu.Lock()
	changed := !m.loaded || err != nil != (m.err != nil) || !slices.Equal(m.devices, devices)
	m.devices = devices
	m.err = err
	m.loaded = true
	m.mu.Unlock()
	if changed {
		select {
		case m.changed <- struct{}{}:
		default:
		}
		if m.onEvent != nil {
			m.onEvent()
		}
	}
	return slices.Clone(devices), err
}

// Run subscribes to Windows USB interface arrival/removal events until ctx ends.
func (m *Monitor) Run(ctx context.Context) error {
	trigger := make(chan struct{}, 1)
	cb := syscall.NewCallback(func(_ uintptr, _ uintptr, action uint32, _ uintptr, _ uint32) uintptr {
		if action == cmNotifyActionDeviceInterfaceArr || action == cmNotifyActionDeviceInterfaceRem {
			select {
			case trigger <- struct{}{}:
			default:
			}
		}
		return crSuccess
	})
	filter := cmNotifyFilter{
		cbSize:     uint32(unsafe.Sizeof(cmNotifyFilter{})),
		filterType: cmNotifyFilterTypeDeviceInterface,
		classGUID:  usbDeviceInterface,
	}
	var handle uintptr
	r, _, _ := procRegisterNotification.Call(
		uintptr(unsafe.Pointer(&filter)),
		0,
		cb,
		uintptr(unsafe.Pointer(&handle)),
	)
	if r != crSuccess {
		return fmt.Errorf("CM_Register_Notification: CONFIGRET=0x%X", r)
	}
	defer procUnregisterNotification.Call(handle)
	// Subscribe before enumerating so no arrival is lost during startup.
	_, _ = m.Refresh()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-trigger:
			_, _ = m.Refresh()
		}
	}
}
