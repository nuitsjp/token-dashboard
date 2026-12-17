//go:build server

package fleet

import (
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"token-monitor-turzx/internal/fault"
)

type remoteConfigMock struct {
	mu      sync.Mutex
	devices []RemoteDevice
	configs map[string]RemoteConfigView
}

// newRemoteConfigMock enables the Stage 2/3 specification-agreement fixture only
// in the browser verification server when WAILS_MOCK_REMOTE_CONFIG=1 is set.
func newRemoteConfigMock() *remoteConfigMock {
	if os.Getenv("WAILS_MOCK_REMOTE_CONFIG") != "1" {
		return nil
	}
	return &remoteConfigMock{
		devices: []RemoteDevice{
			{ID: "hub:home-ubuntu", NodeID: "home-ubuntu-node", HubID: "home-ubuntu", Name: "home-ubuntu", Kind: "agent", Instance: "mock-hub-1", State: "ready"},
			{ID: "node:home-mini", NodeID: "home-mini", Name: "Home-Mini", Kind: "desktop", Instance: "mock-mini-1", State: "ready"},
			{ID: "node:zrfg067961", NodeID: "zrfg067961", Name: "ZRFG067961", Kind: "desktop", Instance: "mock-zrfg-1", State: "disabled"},
			{ID: "hub:work-relay", NodeID: "work-relay-node", HubID: "work-relay", Name: "work-relay", Kind: "agent", Instance: "mock-relay-1", State: "ready"},
			{ID: "node:work-laptop", NodeID: "work-laptop", Name: "Work-Laptop", Kind: "desktop", Instance: "", State: "offline"},
		},
		configs: map[string]RemoteConfigView{
			"hub:home-ubuntu": {
				TargetID:         "hub:home-ubuntu",
				Instance:         "mock-hub-1",
				Kind:             "agent",
				NodeID:           "home-ubuntu-node",
				HubID:            "home-ubuntu",
				NodeName:         "home-ubuntu",
				CollectorEnabled: true,
				CollectLimits:    false,
				HubEnabled:       true,
				HubName:          "home-ubuntu",
				HubListen:        "127.0.0.1:17321",
			},
			"node:home-mini": {
				TargetID:          "node:home-mini",
				Instance:          "mock-mini-1",
				Kind:              "desktop",
				NodeID:            "home-mini",
				NodeName:          "Home-Mini",
				CollectorEnabled:  true,
				CollectLimits:     true,
				HubEnabled:        false,
				HubName:           "",
				HubListen:         "0.0.0.0:17321",
				HubIngestTokenSet: false,
				HubReadTokenSet:   false,
				HubUpdateTokenSet: false,
				UpstreamEnabled:   true,
				UpstreamReadSet:   true,
				DisplayEnabled:    true,
				DisplaySource:     "Hub",
			},
			"hub:work-relay": {
				TargetID:         "hub:work-relay",
				Instance:         "mock-relay-1",
				Kind:             "agent",
				NodeID:           "work-relay-node",
				HubID:            "work-relay",
				NodeName:         "work-relay",
				CollectorEnabled: true,
				CollectLimits:    true,
				HubEnabled:       true,
				HubName:          "work-relay",
				HubListen:        "0.0.0.0:17322",
			},
		},
	}
}

func (m *remoteConfigMock) status() RemoteConfigStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RemoteDevice, len(m.devices))
	copy(out, m.devices)
	return RemoteConfigStatus{Access: "admin", LocalID: "node:home-main", Devices: out}
}

func (m *remoteConfigMock) get(targetID, instance string) (RemoteConfigView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[targetID]
	if !ok {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration is not available for this device.")
	}
	if instance != "" && cfg.Instance != instance {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_STALE", "This device reconnected. Reload its settings before saving.")
	}
	return cfg, nil
}

func (m *remoteConfigMock) save(req RemoteConfigSave) (RemoteConfigView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[req.TargetID]
	if !ok {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_UNAVAILABLE", "Remote configuration is not available for this device.")
	}
	if req.Instance != "" && cfg.Instance != req.Instance {
		return RemoteConfigView{}, fault.New("REMOTE_CONFIG_STALE", "This device reconnected. Reload its settings before saving.")
	}
	fields := map[string]string{}
	name := strings.TrimSpace(req.NodeName)
	if name == "" {
		fields["nodeName"] = "Enter a device name."
	}
	if cfg.Kind == "agent" {
		if !cfg.HubEnabled && !req.CollectorEnabled {
			fields["collectorEnabled"] = "Keep Collector enabled on a Collector-only agent."
		}
		if len(fields) > 0 {
			return RemoteConfigView{}, fault.Validation(fields)
		}
		cfg.NodeName = name
		cfg.CollectorEnabled = req.CollectorEnabled
		cfg.CollectLimits = req.CollectLimits
	} else {
		active := req.CollectorEnabled || req.HubEnabled
		upstreamOn := active && req.UpstreamEnabled
		displaySource := req.DisplaySource
		if displaySource != "Local" && displaySource != "Hub" {
			displaySource = "Hub"
		}
		canDisplayUpstream := req.DisplayEnabled && displaySource == "Hub" && cfg.UpstreamReadSet
		if !upstreamOn && !canDisplayUpstream {
			fields["upstreamEnabled"] = "Keep Usage upload or Upstream Hub display enabled so this device stays connected to its parent Hub."
		}
		hubListen := strings.TrimSpace(req.HubListen)
		if req.HubEnabled {
			if hubListen == "" {
				hubListen = "0.0.0.0:17321"
			}
			host, port, err := net.SplitHostPort(hubListen)
			if err != nil || strings.ContainsFunc(host, unicode.IsSpace) || strings.ContainsFunc(host, unicode.IsControl) {
				fields["hubListen"] = "Enter a valid host:port address such as 0.0.0.0:17321 or [::]:17321."
			} else if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				fields["hubListen"] = "Enter a valid host:port address such as 0.0.0.0:17321 or [::]:17321."
			}
		}
		if len(fields) > 0 {
			return RemoteConfigView{}, fault.Validation(fields)
		}
		cfg.NodeName = name
		cfg.CollectorEnabled = req.CollectorEnabled
		cfg.CollectLimits = req.CollectLimits
		cfg.HubEnabled = req.HubEnabled
		cfg.HubName = strings.TrimSpace(req.HubName)
		if hubListen != "" {
			cfg.HubListen = hubListen
		}
		if req.HubEnabled {
			if strings.TrimSpace(req.HubIngestToken) != "" || !cfg.HubIngestTokenSet {
				cfg.HubIngestTokenSet = true
			}
			if strings.TrimSpace(req.HubReadToken) != "" || !cfg.HubReadTokenSet {
				cfg.HubReadTokenSet = true
			}
		}
		if req.ClearHubUpdateToken {
			cfg.HubUpdateTokenSet = false
		} else if strings.TrimSpace(req.HubUpdateToken) != "" {
			cfg.HubUpdateTokenSet = true
		}
		cfg.UpstreamEnabled = upstreamOn
		cfg.DisplayEnabled = req.DisplayEnabled && (canDisplayUpstream || active)
		if cfg.DisplayEnabled {
			if cfg.HubEnabled && cfg.UpstreamReadSet {
				cfg.DisplaySource = displaySource
			} else if cfg.UpstreamReadSet && upstreamOn {
				cfg.DisplaySource = "Hub"
			} else if canDisplayUpstream {
				cfg.DisplaySource = "Hub"
			} else {
				cfg.DisplaySource = "Local"
			}
		}
	}
	m.configs[req.TargetID] = cfg
	for i := range m.devices {
		if m.devices[i].ID == req.TargetID {
			m.devices[i].Name = cfg.NodeName
		}
	}
	return cfg, nil
}
