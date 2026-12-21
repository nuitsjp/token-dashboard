package settings

import (
	"crypto/rand"
	"reflect"
	"strings"
	"unicode"

	"token-monitor-turzx/internal/fault"
)

// RemoteRoles carries the non-secret desktop role configuration exposed over
// the Hub management channel when AllowRemoteConfig is enabled.
type RemoteRoles struct {
	NodeID            string
	HubID             string
	NodeName          string
	CollectorEnabled  bool
	CollectLimits     bool
	HubEnabled        bool
	HubName           string
	HubListen         string
	HubIngestTokenSet bool
	HubReadTokenSet   bool
	HubUpdateTokenSet bool
	UpstreamEnabled   bool
	UpstreamReadSet   bool
	DisplayEnabled    bool
	DisplaySource     string
}

// RemoteRolesUpdate carries the subset of desktop role settings editable from
// another device. Parent Hub URL/tokens and remote permissions stay local-only.
type RemoteRolesUpdate struct {
	NodeName            string
	CollectorEnabled    bool
	CollectLimits       bool
	HubEnabled          bool
	HubName             string
	HubListen           string
	HubIngestToken      string
	HubReadToken        string
	HubUpdateToken      string
	ClearHubUpdateToken bool
	UpstreamEnabled     bool
	DisplayEnabled      bool
	DisplaySource       string
}

func (s *Service) remoteRolesOf(saved file, conn connection, sec rolesSecrets) RemoteRoles {
	v := s.rolesViewOf(saved, sec)
	parentURL := sec.UpstreamURL
	if parentURL == "" && conn.URL != "" {
		parentURL = conn.URL
	}
	upstreamReadSet := conn.Token != "" && (parentURL == "" || conn.URL == parentURL)
	displaySource := ""
	if v.DisplayEnabled {
		displaySource = saved.Source
		if displaySource != "Hub" {
			displaySource = "Local"
		}
	}
	return RemoteRoles{
		NodeID:            v.NodeID,
		HubID:             v.HubID,
		NodeName:          v.NodeName,
		CollectorEnabled:  v.CollectorEnabled,
		CollectLimits:     v.CollectLimits,
		HubEnabled:        v.HubEnabled,
		HubName:           v.HubName,
		HubListen:         v.HubListen,
		HubIngestTokenSet: v.HubIngestTokenSet,
		HubReadTokenSet:   v.HubReadTokenSet,
		HubUpdateTokenSet: v.HubUpdateTokenSet,
		UpstreamEnabled:   v.UpstreamEnabled,
		UpstreamReadSet:   upstreamReadSet,
		DisplayEnabled:    v.DisplayEnabled,
		DisplaySource:     displaySource,
	}
}

// RemoteSnapshot returns the device's non-secret role settings for remote inspection.
// It is a function, not a method, so Wails does not bind it directly.
func RemoteSnapshot(s *Service) (RemoteRoles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, conn, err := s.read()
	if err != nil {
		return RemoteRoles{}, err
	}
	sec, err := s.readRolesSecrets(saved)
	if err != nil {
		return RemoteRoles{}, fault.New("SETTINGS_UNREADABLE", "The saved role settings cannot be read.")
	}
	if !s.rolesViewOf(saved, sec).AllowRemoteConfig {
		return RemoteRoles{}, fault.New("REMOTE_CONFIG_DISABLED", "Remote configuration is disabled on this device.")
	}
	return s.remoteRolesOf(saved, conn, sec), nil
}

// ApplyRemote validates and persists remote role edits to settings.json.
// The returned notify function triggers runtime reloads and should be called
// after the remote caller's reply frame is written so the link is not torn down early.
func ApplyRemote(s *Service, req RemoteRolesUpdate) (RemoteRoles, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, conn, err := s.read()
	if err != nil {
		return RemoteRoles{}, nil, err
	}
	prevSec, err := s.readRolesSecrets(saved)
	if err != nil {
		return RemoteRoles{}, nil, fault.New("SETTINGS_UNREADABLE", "The saved role settings cannot be read.")
	}
	current := s.rolesViewOf(saved, prevSec)
	if !current.AllowRemoteConfig {
		return RemoteRoles{}, nil, fault.New("REMOTE_CONFIG_DISABLED", "Remote configuration is disabled on this device.")
	}

	fields := map[string]string{}
	nodeName := strings.TrimSpace(req.NodeName)
	if nodeName == "" {
		fields["nodeName"] = "Enter a device name."
	}

	nextSec := prevSec
	if t := strings.TrimSpace(req.HubIngestToken); t != "" {
		if strings.ContainsFunc(t, unicode.IsControl) {
			fields["hubIngestToken"] = "Token must not contain control characters."
		} else {
			nextSec.HubIngestToken = t
		}
	}
	if t := strings.TrimSpace(req.HubReadToken); t != "" {
		if strings.ContainsFunc(t, unicode.IsControl) {
			fields["hubReadToken"] = "Token must not contain control characters."
		} else {
			nextSec.HubReadToken = t
		}
	}
	if req.ClearHubUpdateToken {
		nextSec.HubUpdateToken = ""
	}
	if t := strings.TrimSpace(req.HubUpdateToken); t != "" {
		nextSec.HubUpdateToken = t
	}

	hubListen := strings.TrimSpace(req.HubListen)
	if req.HubEnabled {
		if hubListen == "" {
			hubListen = current.HubListen
		}
		if hubListen == "" {
			hubListen = "0.0.0.0:17321"
		}
		if !validListenAddress(hubListen) {
			fields["hubListen"] = "Enter a valid host:port address such as 0.0.0.0:17321 or [::]:17321."
		}
		if nextSec.HubIngestToken == "" {
			nextSec.HubIngestToken = rand.Text()
		}
		if nextSec.HubReadToken == "" {
			nextSec.HubReadToken = rand.Text()
		}
	}

	if t := nextSec.HubUpdateToken; t != "" && (strings.ContainsFunc(t, unicode.IsControl) || t == conn.Token ||
		t == nextSec.HubIngestToken || t == nextSec.HubReadToken || t == nextSec.UpstreamToken) {
		fields["hubUpdateToken"] = "Use a separate update token without control characters."
	}

	parentURL := prevSec.UpstreamURL
	if parentURL == "" && conn.URL != "" {
		parentURL = conn.URL
	}
	hasParent := parentURL != ""
	upstreamReadSet := conn.Token != "" && (parentURL == "" || conn.URL == parentURL)
	active := req.CollectorEnabled || req.HubEnabled
	upstreamEnabled := active && req.UpstreamEnabled
	if upstreamEnabled && (prevSec.UpstreamURL == "" || prevSec.UpstreamToken == "") {
		fields["upstreamEnabled"] = "Configure the parent Hub URL and send token on this device first."
	}

	displaySource := req.DisplaySource
	if displaySource != "Local" && displaySource != "Hub" {
		if upstreamReadSet {
			displaySource = "Hub"
		} else {
			displaySource = "Local"
		}
	}
	displayEnabled := req.DisplayEnabled
	nextSource := "Local"
	if displayEnabled {
		switch {
		case displaySource == "Hub" && upstreamReadSet:
			nextSource = "Hub"
		case active:
			nextSource = "Local"
		case upstreamReadSet:
			nextSource = "Hub"
		default:
			displayEnabled = false
		}
	}

	if hasParent {
		keepsUpload := upstreamEnabled && prevSec.UpstreamURL != "" && prevSec.UpstreamToken != ""
		keepsStream := displayEnabled && nextSource == "Hub" && upstreamReadSet
		if !keepsUpload && !keepsStream {
			fields["upstreamEnabled"] = "Keep Usage upload or Upstream Hub display enabled so this device stays connected to its parent Hub."
		}
	} else if !req.HubEnabled {
		// Top-level desktop Hub cannot disable its own Hub role remotely without severing management.
		fields["hubEnabled"] = "Disable this Hub directly on the device."
	}

	if len(fields) > 0 {
		return RemoteRoles{}, nil, fault.Validation(fields)
	}

	ce := req.CollectorEnabled
	cl := req.CollectLimits
	de := displayEnabled
	nextRoles := storedRoles{
		FirewallProfiles:  &current.FirewallProfiles,
		AllowRemoteUpdate: current.AllowRemoteUpdate,
		AllowRemoteConfig: true,
		DisplayEnabled:    &de,
		CollectorEnabled:  &ce,
		CollectLimits:     &cl,
		NodeID:            current.NodeID,
		NodeName:          nodeName,
		HubEnabled:        req.HubEnabled,
		HubID:             current.HubID,
		HubName:           strings.TrimSpace(req.HubName),
		HubListen:         hubListen,
		UpstreamEnabled:   upstreamEnabled,
		UseDisplayHub:     current.UseDisplayHub,
	}

	next := cloneFile(saved)
	next.Source = nextSource
	next.Roles = &nextRoles
	sealedRoles, err := s.sealRolesSecrets(nextSec)
	if err != nil {
		return RemoteRoles{}, nil, err
	}
	next.RolesSecrets = sealedRoles
	if err := s.write(next); err != nil {
		return RemoteRoles{}, nil, err
	}

	sourceChanged := next.Source != saved.Source
	rolesChanged := !reflect.DeepEqual(next.Roles, saved.Roles) || nextSec != prevSec
	s.generation++
	s.logger.Info("remote_settings_saved")

	notify := func() {
		if sourceChanged && s.OnSaved != nil {
			s.OnSaved()
		}
		if rolesChanged && s.OnRolesSaved != nil {
			s.OnRolesSaved()
		}
	}
	return s.remoteRolesOf(next, conn, nextSec), notify, nil
}
