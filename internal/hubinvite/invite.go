package hubinvite

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubwire"
)

type HubAddress struct {
	Address string `json:"address"`
	Adapter string `json:"adapter"`
	Virtual bool   `json:"virtual"`
}

// Never use the destination chosen for an invitation to bind the listener.
func Addresses(listen string) []HubAddress { return addresses(listen, ServeURLs) }

func addresses(listen string, detect func(*net.TCPAddr) ([]string, error)) []HubAddress {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "0" {
		return nil
	}
	result := []HubAddress{}
	var extra []HubAddress
	add := func(value, adapter string, virtual bool) {
		a := HubAddress{"http://" + net.JoinHostPort(value, port), adapter, virtual}
		if virtual {
			extra = append(extra, a)
		} else {
			result = append(result, a)
		}
	}
	ip := net.ParseIP(host)
	if host != "" && ip == nil && !strings.EqualFold(host, "localhost") {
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
	if tcp, err := net.ResolveTCPAddr("tcp", listen); err == nil {
		urls, _ := detect(tcp)
		for _, u := range urls {
			result = append(result, HubAddress{u, "Tailscale Serve", false})
		}
	}
	if !wildcard && (ip == nil || ip.IsLoopback()) {
		return result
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
	return append(result, extra...)
}

// ParseOrigin accepts only http(s)://host[:port] with an optional trailing slash.
func ParseOrigin(value string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(value, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return "", false
		}
	}
	return u.Scheme + "://" + u.Host, true
}

// Read only session.ready. The probe never pushes usage or requests management access.
func TestConnection(address, send, read string) string {
	origin, ok := ParseOrigin(address)
	if !ok || send == "" {
		return "Connection failed"
	}
	// Leave time to return the probe result over the 15-second config request.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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

func Invite(listen, address, send, read string, display bool) (string, error) {
	if !slices.ContainsFunc(Addresses(listen), func(a HubAddress) bool { return a.Address == address }) {
		return "", fault.New("HUB_UNAVAILABLE", "Choose an available Hub address.")
	}
	return ConnectionString(address, send, read, display)
}

func ConnectionString(address, send, read string, display bool) (string, error) {
	if _, ok := ParseOrigin(address); !ok || send == "" || display && read == "" {
		return "", fault.New("HUB_UNAVAILABLE", "Save the required Hub credentials before copying.")
	}
	value := "td:hub=" + url.QueryEscape(address) + "&send=" + url.QueryEscape(send)
	if display {
		value += "&read=" + url.QueryEscape(read)
	}
	return value, nil
}
