package settings

import (
	"reflect"
	"strings"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubinvite"
)

type RemoteRoles = fleet.RemoteConfigView
type RemoteRolesUpdate = fleet.RemoteConfigSave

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
		Kind:              "desktop",
		UpstreamURL:       parentURL,
		UpstreamTokenSet:  v.UpstreamTokenSet,
		UpstreamEnabled:   v.UpstreamEnabled,
		UpstreamReadSet:   upstreamReadSet,
		DisplayEnabled:    v.DisplayEnabled,
		DisplaySource:     displaySource,
	}
}

// RemoteSnapshot returns the device's non-secret role settings for remote inspection.
// It is a function, not a method, so Wails does not bind it directly.
func RemoteSnapshot(s *Service) (RemoteRoles, error) {
	v, err := s.remoteSnapshot()
	return withInvite(v), err
}

func (s *Service) remoteSnapshot() (RemoteRoles, error) {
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
	return s.remoteRolesOf(saved, conn, sec), nil
}

// ApplyRemote validates and persists remote role edits to settings.json.
// The returned notify function triggers runtime reloads and should be called
// after the remote caller's reply frame is written so the link is not torn down early.
func ApplyRemote(s *Service, req RemoteRolesUpdate) (RemoteRoles, func(), error) {
	v, done, err := s.applyRemote(req)
	return withInvite(v), done, err
}

func (s *Service) applyRemote(req RemoteRolesUpdate) (RemoteRoles, func(), error) {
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

	source := req.DisplaySource
	if source == "" {
		source = "Local"
	}
	url := req.UpstreamURL
	if url == "" {
		url = prevSec.UpstreamURL
		if url == "" {
			url = conn.URL
		}
	}
	roles := &RolesSave{NodeName: req.NodeName, CollectorEnabled: req.CollectorEnabled, CollectLimits: req.CollectLimits,
		HubEnabled: req.HubEnabled, HubName: req.HubName, HubListen: req.HubListen, HubIngestToken: req.HubIngestToken, HubReadToken: req.HubReadToken,
		FirewallProfiles: current.FirewallProfiles, UpstreamEnabled: req.UpstreamEnabled, UpstreamURL: url, UpstreamToken: req.UpstreamToken,
		DisplayEnabled: req.DisplayEnabled, UseDisplayHub: source == "Hub" && req.DisplayEnabled}
	fields := map[string]string{}
	next := cloneFile(saved)
	before := conn
	conn, nextSec, err := s.prepareConnection(SaveRequest{Source: source, URL: url, Token: req.UpstreamReadToken, Roles: roles}, saved, &next, conn, prevSec, fields)
	if err != nil {
		return RemoteRoles{}, nil, err
	}
	if len(fields) > 0 {
		public := map[string]string{}
		for key, val := range fields {
			switch key {
			case "url":
				key = "upstreamUrl"
			case "token":
				key = "upstreamReadToken"
			case "source":
				key = "displaySource"
			}
			public[strings.TrimPrefix(key, "roles.")] = val
		}
		return RemoteRoles{}, nil, fault.Validation(public)
	}
	if err := s.write(next); err != nil {
		return RemoteRoles{}, nil, err
	}

	sourceChanged := next.Source != saved.Source || next.Source == "Hub" && before != conn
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

// Tailscale discovery can take seconds. Never hold the settings lock while it runs.
func withInvite(v RemoteRoles) RemoteRoles {
	if v.HubEnabled {
		v.InviteAddresses = hubinvite.Addresses(v.HubListen)
		v.CanInviteRead = v.HubReadTokenSet
	}
	return v
}
