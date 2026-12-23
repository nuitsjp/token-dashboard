package settings

import (
	"net"
	"strconv"
	"strings"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubinvite"
)

type HubAddress = hubinvite.HubAddress
type HubAccess struct {
	Addresses []HubAddress `json:"addresses"`
	State     string       `json:"state"`
	Broader   bool         `json:"broader"`
}

func (s *Service) inviteRoles() (RolesView, error) {
	s.mu.Lock()
	saved, _, err := s.read()
	roles := s.rolesViewOf(saved, rolesSecrets{})
	s.mu.Unlock()
	return roles, err
}

func firewallPort(roles RolesView) uint16 {
	if !roles.HubEnabled {
		return 0
	}
	host, p, _ := net.SplitHostPort(roles.HubListen)
	if net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost") {
		return 0
	}
	port, _ := strconv.ParseUint(p, 10, 16)
	return uint16(port)
}

func FirewallTarget(s *Service) (uint16, int, error) {
	roles, err := s.inviteRoles()
	return firewallPort(roles), roles.FirewallProfiles, err
}

func (s *Service) HubAccess(apply bool) HubAccess {
	roles, err := s.inviteRoles()
	access := HubAccess{State: "Unavailable"}
	if err != nil {
		return access
	}
	port := firewallPort(roles)
	if roles.HubEnabled {
		access.Addresses = hubinvite.Addresses(roles.HubListen)
	}
	if s.Firewall != nil {
		access.State, access.Broader = s.Firewall(port, roles.FirewallProfiles, apply)
	}
	return access
}

func (s *Service) TestConnection(address, send, read string) string {
	return hubinvite.TestConnection(address, send, read)
}

func Invite(s *Service, address string, display bool) (string, error) {
	r, err := Roles(s)
	if err != nil {
		return "", err
	}
	if !r.HubEnabled {
		return "", fault.New("HUB_UNAVAILABLE", "Hub is disabled.")
	}
	return hubinvite.Invite(r.HubListen, address, r.HubIngestToken, r.HubReadToken, display)
}
