package settings

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"unicode"

	"token-monitor-turzx/internal/hubwire"
)

// RolesView exposes the independent Collector / Built-in Hub / Upstream Link settings without secrets.
type RolesView struct {
	FirewallProfiles       int    `json:"firewallProfiles"`
	AllowRemoteUpdate      bool   `json:"allowRemoteUpdate"`
	AllowRemoteConfig      bool   `json:"allowRemoteConfig"`
	HubUpdateTokenSet      bool   `json:"hubUpdateTokenSet"`
	UpstreamUpdateTokenSet bool   `json:"upstreamUpdateTokenSet"`
	HubAddress             string `json:"hubAddress,omitempty"`
	DisplayEnabled         bool   `json:"displayEnabled"`
	CollectorEnabled       bool   `json:"collectorEnabled"`
	CollectLimits          bool   `json:"collectLimits"`
	NodeID                 string `json:"nodeId"`
	NodeName               string `json:"nodeName"`
	HubEnabled             bool   `json:"hubEnabled"`
	HubID                  string `json:"hubId"`
	HubName                string `json:"hubName"`
	HubListen              string `json:"hubListen"`
	HubIngestTokenSet      bool   `json:"hubIngestTokenSet"`
	HubReadTokenSet        bool   `json:"hubReadTokenSet"`
	UpstreamEnabled        bool   `json:"upstreamEnabled"`
	UseDisplayHub          bool   `json:"useDisplayHub"`
	UpstreamURL            string `json:"upstreamUrl"`
	UpstreamTokenSet       bool   `json:"upstreamTokenSet"`
}

// RolesSave carries updated independent role settings. Empty tokens preserve saved values.
type RolesSave struct {
	FirewallProfiles         int    `json:"firewallProfiles"`
	AllowRemoteUpdate        bool   `json:"allowRemoteUpdate,omitempty"`
	AllowRemoteConfig        bool   `json:"allowRemoteConfig,omitempty"`
	HubUpdateToken           string `json:"hubUpdateToken,omitempty"`
	ClearHubUpdateToken      bool   `json:"clearHubUpdateToken,omitempty"`
	UpstreamUpdateToken      string `json:"upstreamUpdateToken,omitempty"`
	ClearUpstreamUpdateToken bool   `json:"clearUpstreamUpdateToken,omitempty"`
	DisplayEnabled           bool   `json:"displayEnabled"`
	CollectorEnabled         bool   `json:"collectorEnabled"`
	CollectLimits            bool   `json:"collectLimits"`
	NodeID                   string `json:"nodeId"`
	NodeName                 string `json:"nodeName"`
	HubEnabled               bool   `json:"hubEnabled"`
	HubID                    string `json:"hubId"`
	HubName                  string `json:"hubName"`
	HubListen                string `json:"hubListen"`
	HubIngestToken           string `json:"hubIngestToken"`
	HubReadToken             string `json:"hubReadToken"`
	UpstreamEnabled          bool   `json:"upstreamEnabled"`
	UseDisplayHub            bool   `json:"useDisplayHub"`
	UpstreamURL              string `json:"upstreamUrl"`
	UpstreamToken            string `json:"upstreamToken"`
}

// RolesRuntime returns the decrypted role settings for backend runners only (never bound to Wails).
type RolesRuntime struct {
	AllowRemoteUpdate                              bool
	AllowRemoteConfig                              bool
	HubUpdateToken, UpstreamUpdateToken, UpdateURL string
	DisplayEnabled                                 bool
	CollectorEnabled                               bool
	CollectLimits                                  bool
	NodeID                                         string
	NodeName                                       string
	HubEnabled                                     bool
	HubID                                          string
	HubName                                        string
	HubListen                                      string
	HubIngestToken                                 string
	HubReadToken                                   string
	UpstreamEnabled                                bool
	UpstreamURL                                    string
	UpstreamToken                                  string
}

type storedRoles struct {
	FirewallProfiles  *int   `json:"firewallProfiles,omitempty"`
	AllowRemoteUpdate bool   `json:"allowRemoteUpdate,omitempty"`
	AllowRemoteConfig bool   `json:"allowRemoteConfig,omitempty"`
	DisplayEnabled    *bool  `json:"displayEnabled,omitempty"`
	CollectorEnabled  *bool  `json:"collectorEnabled,omitempty"`
	CollectLimits     *bool  `json:"collectLimits,omitempty"`
	NodeID            string `json:"nodeId,omitempty"`
	NodeName          string `json:"nodeName,omitempty"`
	HubEnabled        bool   `json:"hubEnabled,omitempty"`
	HubID             string `json:"hubId,omitempty"`
	HubName           string `json:"hubName,omitempty"`
	HubListen         string `json:"hubListen,omitempty"`
	UpstreamEnabled   bool   `json:"upstreamEnabled,omitempty"`
	UseDisplayHub     bool   `json:"useDisplayHub,omitempty"`
	UpstreamURL       string `json:"upstreamUrl,omitempty"`
}

type rolesSecrets struct {
	HubUpdateToken      string `json:"hubUpdateToken,omitempty"`
	UpstreamUpdateToken string `json:"upstreamUpdateToken,omitempty"`
	UpdateURL           string `json:"updateUrl,omitempty"`
	HubIngestToken      string `json:"hubIngestToken,omitempty"`
	HubReadToken        string `json:"hubReadToken,omitempty"`
	UpstreamURL         string `json:"upstreamUrl,omitempty"`
	UpstreamToken       string `json:"upstreamToken,omitempty"`
}

// WidgetConfig controls the desktop mini widget.
type WidgetConfig struct {
	Enabled bool   `json:"enabled"`
	View    string `json:"view"`
	X       *int   `json:"x,omitempty"`
	Y       *int   `json:"y,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	// Unpinned lets the widget go behind other windows; the default keeps it on top.
	Unpinned bool `json:"unpinned,omitempty"`
}

// NotificationConfig controls Windows native alert rules.
type NotificationConfig struct {
	Enabled              bool    `json:"enabled"`
	LimitWarnPercent     int     `json:"limitWarnPercent"`
	LimitCriticalPercent int     `json:"limitCriticalPercent"`
	SoundEnabled         bool    `json:"soundEnabled"`
	NotifyReset          bool    `json:"notifyReset"`
	DailyCostLimitUSD    float64 `json:"dailyCostLimitUsd"`
	NodeOfflineMinutes   int     `json:"nodeOfflineMinutes"`
}

func newRoleID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func defaultWidget() WidgetConfig {
	return WidgetConfig{View: "limits"}
}

func validWidgetView(view string) bool {
	return view == "usage" || view == "limits" || view == "devices"
}

func defaultNotifications() NotificationConfig {
	return NotificationConfig{
		Enabled:              true,
		LimitWarnPercent:     20,
		LimitCriticalPercent: 5,
		NotifyReset:          true,
		DailyCostLimitUSD:    0,
		NodeOfflineMinutes:   10,
	}
}

func widgetOf(saved file) WidgetConfig {
	if saved.Widget == nil {
		return defaultWidget()
	}
	w := *saved.Widget
	if !validWidgetView(w.View) {
		w.View = defaultWidget().View
	}
	return w
}

func notificationsOf(saved file) NotificationConfig {
	if saved.Notifications == nil {
		return defaultNotifications()
	}
	n := *saved.Notifications
	if n.LimitWarnPercent < 1 || n.LimitWarnPercent > 99 {
		n.LimitWarnPercent = 20
	}
	if n.LimitCriticalPercent < 1 || n.LimitCriticalPercent > 99 {
		n.LimitCriticalPercent = 5
	}
	if n.DailyCostLimitUSD < 0 {
		n.DailyCostLimitUSD = 0
	}
	if n.NodeOfflineMinutes < 0 {
		n.NodeOfflineMinutes = 0
	}
	return n
}

func (s *Service) rolesViewOf(saved file, sec rolesSecrets) RolesView {
	r := storedRoles{}
	if saved.Roles != nil {
		r = *saved.Roles
	}
	// Previously saved read-only connections must never start a local collector or upload.
	collectorEnabled := saved.Roles != nil || saved.Source != "Hub"
	if r.CollectorEnabled != nil {
		collectorEnabled = *r.CollectorEnabled
	}
	collectLimits := true
	if r.CollectLimits != nil {
		collectLimits = *r.CollectLimits
	}
	nodeID := r.NodeID
	if nodeID == "" {
		nodeID = s.nodeID
	}
	hubID := r.HubID
	if hubID == "" {
		hubID = s.hubID
	}
	nodeName := r.NodeName
	if nodeName == "" {
		nodeName, _ = os.Hostname()
	}
	active := collectorEnabled || r.HubEnabled
	displayEnabled := (active || saved.Source == "Hub" && !r.UpstreamEnabled) && (r.DisplayEnabled == nil || *r.DisplayEnabled)
	hubListen := r.HubListen
	if hubListen == "" {
		hubListen = "0.0.0.0:17321"
	}
	var address string
	if r.HubEnabled {
		host, port, _ := net.SplitHostPort(hubListen)
		ip := net.ParseIP(host)
		if host == "" || ip.IsUnspecified() {
			host, _ = os.Hostname()
		}
		if host != "" && !ip.IsLoopback() && !strings.EqualFold(host, "localhost") && port != "0" {
			address = "http://" + net.JoinHostPort(host, port)
		}
	}
	profiles := 2 // NET_FW_PROFILE2_PRIVATE
	if r.FirewallProfiles != nil {
		profiles = *r.FirewallProfiles
	}
	return RolesView{
		FirewallProfiles:       profiles,
		AllowRemoteUpdate:      r.AllowRemoteUpdate,
		AllowRemoteConfig:      r.AllowRemoteConfig,
		HubUpdateTokenSet:      sec.HubUpdateToken != "",
		UpstreamUpdateTokenSet: sec.UpstreamUpdateToken != "",
		HubAddress:             address,
		DisplayEnabled:         displayEnabled,
		CollectorEnabled:       collectorEnabled,
		CollectLimits:          collectLimits,
		NodeID:                 nodeID,
		NodeName:               nodeName,
		HubEnabled:             r.HubEnabled,
		HubID:                  hubID,
		HubName:                r.HubName,
		HubListen:              hubListen,
		HubIngestTokenSet:      sec.HubIngestToken != "",
		HubReadTokenSet:        sec.HubReadToken != "",
		UpstreamEnabled:        active && r.UpstreamEnabled,
		UseDisplayHub:          r.UseDisplayHub,
		UpstreamURL:            sec.UpstreamURL,
		UpstreamTokenSet:       sec.UpstreamToken != "",
	}
}

func (s *Service) readRolesSecrets(saved file) (rolesSecrets, error) {
	var sec rolesSecrets
	if saved.Roles != nil {
		// An existing standalone destination moves into the sealed pair on the next role save.
		sec.UpstreamURL = saved.Roles.UpstreamURL
	}
	if saved.RolesSecrets == "" {
		return sec, nil
	}
	sealed, err := base64.StdEncoding.DecodeString(saved.RolesSecrets)
	if err != nil {
		return rolesSecrets{}, err
	}
	plain, err := unprotect(sealed, s.entropy)
	if err != nil {
		return rolesSecrets{}, err
	}
	if err := json.Unmarshal(plain, &sec); err != nil {
		return rolesSecrets{}, err
	}
	return sec, nil
}

func (s *Service) sealRolesSecrets(sec rolesSecrets) (string, error) {
	if sec == (rolesSecrets{}) {
		return "", nil
	}
	plain, err := json.Marshal(sec)
	if err != nil {
		return "", err
	}
	sealed, err := protect(plain, s.entropy)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// validListenAddress checks the local HTTP listener syntax without resolving a
// hostname or binding a socket. net.SplitHostPort keeps bracketed IPv6 and
// empty hosts (":17321") valid; the host is otherwise left for net.Listen to
// resolve when the role actually starts.
func validListenAddress(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return false
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return false
	}
	if strings.ContainsFunc(host, unicode.IsSpace) || strings.ContainsFunc(host, unicode.IsControl) {
		return false
	}
	if strings.Contains(host, ":") {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	return true
}

func validateRolesSave(req *RolesSave, current RolesView, displayURL string, existing rolesSecrets, fields map[string]string) (storedRoles, rolesSecrets) {
	if req.FirewallProfiles < 0 || req.FirewallProfiles > 7 {
		fields["roles.firewallProfiles"] = "Choose valid network profiles."
	}
	ce := req.CollectorEnabled
	cl := req.CollectLimits
	sec := existing
	if t := strings.TrimSpace(req.HubIngestToken); t != "" {
		if strings.ContainsFunc(t, unicode.IsControl) {
			fields["roles.hubIngestToken"] = "Token must not contain control characters."
		} else {
			sec.HubIngestToken = t
		}
	}
	if t := strings.TrimSpace(req.HubReadToken); t != "" {
		if strings.ContainsFunc(t, unicode.IsControl) {
			fields["roles.hubReadToken"] = "Token must not contain control characters."
		} else {
			sec.HubReadToken = t
		}
	}
	hubListen := strings.TrimSpace(req.HubListen)
	if req.HubEnabled {
		if !validListenAddress(hubListen) {
			fields["roles.hubListen"] = "Enter a valid host:port address such as 0.0.0.0:17321 or [::]:17321."
		}
		if sec.HubIngestToken == "" {
			sec.HubIngestToken = rand.Text()
		}
		if sec.HubReadToken == "" {
			sec.HubReadToken = rand.Text()
		}
	}

	if req.UpstreamEnabled {
		origin := displayURL
		if !req.UseDisplayHub {
			var ok bool
			origin, ok = parseOrigin(req.UpstreamURL)
			if !ok {
				fields["roles.upstreamUrl"] = "Enter an http:// or https:// URL with a host and an optional port."
			}
		} else if origin == "" && fields["url"] == "" {
			fields["roles.upstreamUrl"] = "Choose Hub as the display source to share its URL."
		}
		sec.UpstreamURL = origin
		token := strings.TrimSpace(req.UpstreamToken)
		switch {
		case strings.ContainsFunc(token, unicode.IsControl):
			fields["roles.upstreamToken"] = "Token must not contain control characters."
		case token != "":
			sec.UpstreamToken = token
		case existing.UpstreamToken == "":
			fields["roles.upstreamToken"] = "Enter the upstream ingest token."
		case origin != "" && origin != existing.UpstreamURL:
			fields["roles.upstreamToken"] = "Enter the ingest token for the new destination."
		}
	}

	target := displayURL
	if req.UpstreamEnabled {
		target = sec.UpstreamURL
	}
	if req.ClearHubUpdateToken {
		sec.HubUpdateToken = ""
	}
	if req.ClearUpstreamUpdateToken || target != existing.UpdateURL {
		sec.UpstreamUpdateToken = ""
	}
	if t := strings.TrimSpace(req.HubUpdateToken); t != "" {
		sec.HubUpdateToken = t
	}
	if t := strings.TrimSpace(req.UpstreamUpdateToken); t != "" {
		sec.UpstreamUpdateToken = t
	}
	sec.UpdateURL = ""
	if target != "" && (req.AllowRemoteUpdate || req.AllowRemoteConfig || sec.UpstreamUpdateToken != "") {
		if !hubwire.SecureURL(target) {
			fields["roles.upstreamUpdateToken"] = "Use HTTPS or a loopback address for remote updates."
		}
		sec.UpdateURL = target
	}

	return storedRoles{
		AllowRemoteUpdate: req.AllowRemoteUpdate && (target != "" || req.HubEnabled),
		AllowRemoteConfig: req.AllowRemoteConfig && (target != "" || req.HubEnabled),
		DisplayEnabled:    &req.DisplayEnabled,
		CollectorEnabled:  &ce,
		CollectLimits:     &cl,
		NodeID:            current.NodeID,
		NodeName:          strings.TrimSpace(req.NodeName),
		HubEnabled:        req.HubEnabled,
		FirewallProfiles:  &req.FirewallProfiles,
		HubID:             current.HubID,
		HubName:           strings.TrimSpace(req.HubName),
		HubListen:         hubListen,
		UpstreamEnabled:   req.UpstreamEnabled,
		UseDisplayHub:     req.UseDisplayHub,
	}, sec
}

// Roles returns the current decrypted role runtime configuration (not bound to Wails).
func Roles(s *Service) (RolesRuntime, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return RolesRuntime{}, err
	}
	sec, err := s.readRolesSecrets(saved)
	if err != nil {
		return RolesRuntime{}, err
	}
	v := s.rolesViewOf(saved, sec)
	if v.HubName == "" {
		v.HubName = v.NodeName
	}
	return RolesRuntime{
		AllowRemoteUpdate:   v.AllowRemoteUpdate,
		AllowRemoteConfig:   v.AllowRemoteConfig,
		HubUpdateToken:      sec.HubUpdateToken,
		UpstreamUpdateToken: sec.UpstreamUpdateToken,
		UpdateURL:           sec.UpdateURL,
		DisplayEnabled:      v.DisplayEnabled,
		CollectorEnabled:    v.CollectorEnabled,
		CollectLimits:       v.CollectLimits,
		NodeID:              v.NodeID,
		NodeName:            v.NodeName,
		HubEnabled:          v.HubEnabled,
		HubID:               v.HubID,
		HubName:             v.HubName,
		HubListen:           v.HubListen,
		HubIngestToken:      sec.HubIngestToken,
		HubReadToken:        sec.HubReadToken,
		UpstreamEnabled:     v.UpstreamEnabled,
		UpstreamURL:         v.UpstreamURL,
		UpstreamToken:       sec.UpstreamToken,
	}, nil
}

// WidgetSetting returns the current saved desktop widget configuration.
func WidgetSetting(s *Service) WidgetConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return defaultWidget()
	}
	return widgetOf(saved)
}

// SetWidgetEnabled changes just the visibility from the native window or tray.
// The other fields may have changed since the UI was opened.
func SetWidgetEnabled(s *Service, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return err
	}
	w := widgetOf(saved)
	if w.Enabled == enabled {
		return nil
	}
	w.Enabled = enabled
	saved.Widget = &w
	return s.write(saved)
}

// SaveWidgetBounds updates native geometry without restarting any roles.
func SaveWidgetBounds(s *Service, x, y, width, height int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return err
	}
	w := widgetOf(saved)
	if !w.Enabled {
		return nil
	}
	if w.X != nil && w.Y != nil && *w.X == x && *w.Y == y && w.Width == width && w.Height == height {
		return nil
	}
	w.X, w.Y = &x, &y
	w.Width, w.Height = width, height
	saved.Widget = &w
	return s.write(saved)
}

// NotificationsSetting returns the current saved notification rules.
func NotificationsSetting(s *Service) NotificationConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, _, err := s.read()
	if err != nil {
		return defaultNotifications()
	}
	return notificationsOf(saved)
}
