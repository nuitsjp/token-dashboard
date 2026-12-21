package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/hubwire"
)

type HubAddress struct {
	Address string `json:"address"`
	Adapter string `json:"adapter"`
	Virtual bool   `json:"virtual"`
}

type HubAccess struct {
	Addresses []HubAddress `json:"addresses"`
	State     string       `json:"state"`
	Broader   bool         `json:"broader"`
}

// Never use the destination chosen for an invitation to bind the listener.
func inviteAddresses(listen string) []HubAddress {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "0" || strings.EqualFold(host, "localhost") {
		return nil
	}
	var result []HubAddress
	add := func(value, adapter string, virtual bool) {
		result = append(result, HubAddress{"http://" + net.JoinHostPort(value, port), adapter, virtual})
	}
	ip := net.ParseIP(host)
	if host != "" && ip == nil {
		if !strings.ContainsAny(host, ":%") {
			add(host, "Hostname", false)
		}
		return result
	}
	wildcard := host == "" || ip.IsUnspecified()
	if wildcard {
		if name, err := os.Hostname(); err == nil && name != "" {
			add(name, "Hostname", false)
		}
	}
	interfaces, _ := net.Interfaces()
	for _, device := range interfaces {
		if device.Flags&net.FlagUp == 0 || device.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(device.Name)
		virtual := strings.HasPrefix(name, "vethernet") || strings.Contains(name, "hyper-v") || strings.Contains(name, "wsl") || strings.Contains(name, "virtualbox") || strings.Contains(name, "vmware")
		addresses, _ := device.Addrs()
		for _, addr := range addresses {
			local, _, err := net.ParseCIDR(addr.String())
			if err != nil || !local.IsGlobalUnicast() || !wildcard && !ip.Equal(local) {
				continue
			}
			add(local.String(), device.Name, virtual)
		}
	}
	return result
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
		access.Addresses = inviteAddresses(roles.HubListen)
	}
	if s.Firewall != nil {
		access.State, access.Broader = s.Firewall(port, roles.FirewallProfiles, apply)
	}
	return access
}

// Read only session.ready. The probe never pushes usage or requests management access.
func (s *Service) TestConnection(address, send, read string) string {
	origin, ok := parseOrigin(address)
	if !ok || send == "" {
		return "Connection failed"
	}
	ctx, cancel := context.WithTimeout(context.Background(), hubwire.Timeout)
	defer cancel()
	headers := make(http.Header)
	headers.Set(hubwire.IngestHeader, "Bearer "+send)
	if read != "" {
		headers.Set(hubwire.ReadHeader, "Bearer "+read)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	conn, res, err := websocket.Dial(ctx, origin+hubwire.Path, &websocket.DialOptions{HTTPHeader: headers, HTTPClient: client})
	if err != nil {
		var dns *net.DNSError
		switch {
		case res != nil && res.StatusCode == http.StatusUnauthorized:
			return "Authentication failed"
		case res != nil && res.StatusCode == http.StatusForbidden:
			return "Insufficient permissions"
		case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
			return "Connection timed out"
		case errors.As(err, &dns):
			return "Host not found"
		case errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10061)):
			return "Connection refused"
		}
		return "Connection failed"
	}
	defer conn.CloseNow()
	msg, err := hubwire.Read(ctx, conn)
	if ctx.Err() != nil {
		return "Connection timed out"
	}
	var permissions hubwire.Permissions
	if err != nil || msg.Type != hubwire.Ready || json.Unmarshal(msg.Payload, &permissions) != nil {
		return "Invalid Hub response"
	}
	if !permissions.Send || read != "" && !permissions.Read {
		return "Insufficient permissions"
	}
	return "Connected"
}
