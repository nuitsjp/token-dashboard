package fleet

// RemoteConfigStatus describes whether remote configuration is available and
// which devices in the connected Hub tree can be inspected or edited.
type RemoteConfigStatus struct {
	Access  string         `json:"access"`
	LocalID string         `json:"localId"`
	Devices []RemoteDevice `json:"devices"`
}

// RemoteDevice identifies one device in the Hub tree and its remote config state.
// State is one of: "ready", "offline", "disabled", "unsupported", "denied", "conflict".
type RemoteDevice struct {
	ID       string `json:"id"`
	NodeID   string `json:"nodeId,omitempty"`
	HubID    string `json:"hubId,omitempty"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Instance string `json:"instance,omitempty"`
	State    string `json:"state"`
}

// RemoteConfigView carries non-secret settings fetched from a remote device.
type RemoteConfigView struct {
	TargetID          string `json:"targetId"`
	Instance          string `json:"instance"`
	Kind              string `json:"kind"`
	NodeID            string `json:"nodeId,omitempty"`
	HubID             string `json:"hubId,omitempty"`
	NodeName          string `json:"nodeName"`
	CollectorEnabled  bool   `json:"collectorEnabled"`
	CollectLimits     bool   `json:"collectLimits"`
	HubEnabled        bool   `json:"hubEnabled"`
	HubName           string `json:"hubName,omitempty"`
	HubListen         string `json:"hubListen,omitempty"`
	HubIngestTokenSet bool   `json:"hubIngestTokenSet,omitempty"`
	HubReadTokenSet   bool   `json:"hubReadTokenSet,omitempty"`
	HubUpdateTokenSet bool   `json:"hubUpdateTokenSet,omitempty"`
	UpstreamEnabled   bool   `json:"upstreamEnabled,omitempty"`
	UpstreamReadSet   bool   `json:"upstreamReadSet,omitempty"`
	DisplayEnabled    bool   `json:"displayEnabled,omitempty"`
	DisplaySource     string `json:"displaySource,omitempty"`
}

// RemoteConfigSave carries edits to apply to a remote device's own config file.
// Blank tokens preserve the target device's saved tokens.
type RemoteConfigSave struct {
	TargetID            string `json:"targetId"`
	Instance            string `json:"instance"`
	NodeName            string `json:"nodeName"`
	CollectorEnabled    bool   `json:"collectorEnabled"`
	CollectLimits       bool   `json:"collectLimits"`
	HubEnabled          bool   `json:"hubEnabled"`
	HubName             string `json:"hubName,omitempty"`
	HubListen           string `json:"hubListen,omitempty"`
	HubIngestToken      string `json:"hubIngestToken,omitempty"`
	HubReadToken        string `json:"hubReadToken,omitempty"`
	HubUpdateToken      string `json:"hubUpdateToken,omitempty"`
	ClearHubUpdateToken bool   `json:"clearHubUpdateToken,omitempty"`
	UpstreamEnabled     bool   `json:"upstreamEnabled,omitempty"`
	DisplayEnabled      bool   `json:"displayEnabled,omitempty"`
	DisplaySource       string `json:"displaySource,omitempty"`
}
