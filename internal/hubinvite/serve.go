package hubinvite

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only HTTPS origins whose root proxies this listener can be used by
// Dashboard. Other Serve apps, paths and raw proxy strings stay private.
type serveConfig struct {
	TCP map[string]struct{ HTTPS bool }
	Web map[string]struct {
		Handlers map[string]struct{ Proxy string }
	}
	Foreground map[string]serveConfig
}

func ServeURLs(addr *net.TCPAddr) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tailscale", "serve", "status", "--json")
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		return nil, nil
	}
	cmd.WaitDelay = time.Second
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(strings.ToUpper(entry), "TOKEN_DASHBOARD_")
	})
	output, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var cfg serveConfig
	if err := json.Unmarshal(output, &cfg); err != nil {
		return nil, err
	}
	urls := cfg.urls(addr)
	slices.Sort(urls)
	return slices.Compact(urls), nil
}

func (cfg serveConfig) urls(addr *net.TCPAddr) []string {
	var urls []string
	for hostPort, web := range cfg.Web {
		host, port, err := net.SplitHostPort(hostPort)
		if err != nil || !cfg.TCP[port].HTTPS || !matchesProxy(web.Handlers["/"].Proxy, addr) {
			continue
		}
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil || p == 0 || host == "" || strings.Trim(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") != "" {
			continue
		}
		if port == "443" {
			hostPort = host
		}
		urls = append(urls, "https://"+hostPort)
	}
	for _, sc := range cfg.Foreground {
		urls = append(urls, sc.urls(addr)...)
	}
	return urls
}

func matchesProxy(proxy string, addr *net.TCPAddr) bool {
	// Serve accepts an HTTP URL, host:port or just a local port.
	target := strings.TrimSuffix(strings.TrimPrefix(proxy, "http://"), "/")
	port := strconv.Itoa(addr.Port)
	if target == port {
		target = "localhost:" + port
	}
	host, p, err := net.SplitHostPort(target)
	if err != nil || p != port {
		return false
	}
	wildcard := len(addr.IP) == 0 || addr.IP.IsUnspecified()
	if host == "localhost" {
		return wildcard || addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.IP.Equal(net.IPv6loopback)
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() {
		return false
	}
	return ip.Equal(addr.IP) || wildcard && ip.IsLoopback() && (addr.IP.To4() == nil || ip.To4() != nil)
}
