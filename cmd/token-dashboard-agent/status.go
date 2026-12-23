package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"token-monitor-turzx/internal/agentconfig"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubstore"
)

func showStatus(path string, out io.Writer) error {
	defaultConfig := path == ""
	if defaultConfig {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		path = filepath.Join(filepath.Dir(exe), "agent.json")
	}
	target, err := agentconfig.LoadHubTarget(path)
	if defaultConfig && errors.Is(err, os.ErrNotExist) {
		return errors.New("agent.json not found beside the executable; use status --config FILE from the service working directory")
	}
	if err != nil {
		return err
	}
	// The packaged service uses the installation directory as its working
	// directory. With --config, use the caller's working directory as at startup.
	if defaultConfig && !filepath.IsAbs(target.DataDir) {
		target.DataDir = filepath.Join(filepath.Dir(path), target.DataDir)
	}
	addr, err := net.ResolveTCPAddr("tcp", target.Listen)
	if err != nil || addr.Port == 0 {
		return errors.New("status requires a valid hub.listen with a fixed port")
	}

	fmt.Fprintf(out, "Token Dashboard Hub (Agent CLI v%s)\n\n", buildVersion)
	if err := checkHealth(addr, target.ID); err != nil {
		fmt.Fprintf(out, "Status       Unavailable\nHub ID       %s (configured)\n", target.ID)
		return err
	}
	fmt.Fprintf(out, "Status       Running\nHub ID       %s\n", target.ID)

	urls, serveErr := hubinvite.ServeURLs(addr)
	if len(urls) == 0 {
		urls = directURLs(addr)
	}
	for _, u := range urls {
		fmt.Fprintf(out, "Hub URL      %s\n", u)
	}
	if len(urls) == 0 {
		fmt.Fprintln(out, "Hub URL      No remote URL detected")
		fmt.Fprintf(out, "Local URL    http://%s (this host only)\n", probeAddr(addr))
	}
	if serveErr != nil {
		fmt.Fprintln(out, "Tailscale    Could not read Serve configuration. Check 'tailscale serve status'.")
	}

	online, total, err := hubstore.DeviceCounts(target.DataDir, time.Now())
	if err != nil {
		fmt.Fprintln(out, "Connections  Unknown")
		return errors.New("cannot read saved devices; check dataDir and file permissions")
	}
	fmt.Fprintf(out, "Connections  %d/%d devices online\n", online, total)
	return nil
}

func probeAddr(addr *net.TCPAddr) string {
	if !addr.IP.IsUnspecified() && len(addr.IP) != 0 {
		return addr.String()
	}
	ip := net.IPv4(127, 0, 0, 1)
	if addr.IP.Equal(net.IPv6unspecified) {
		ip = net.IPv6loopback
	}
	return (&net.TCPAddr{IP: ip, Port: addr.Port}).String()
}

func checkHealth(addr *net.TCPAddr, id string) error {
	// Check only the configured listener; do not follow redirects or use HTTP_PROXY.
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get("http://" + probeAddr(addr) + "/healthz")
	if err != nil {
		return errors.New("cannot reach the Hub; check the service and hub.listen")
	}
	defer resp.Body.Close()
	var health struct {
		Status string
		HubID  string
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if resp.StatusCode != http.StatusOK || err != nil || len(body) > 4096 || json.Unmarshal(body, &health) != nil || health.Status != "ok" {
		return errors.New("invalid Hub health response")
	}
	if health.HubID != id {
		return errors.New("the running Hub ID does not match the configuration")
	}
	return nil
}

// A wildcard is a bind address, never a destination for another machine.
func directURLs(addr *net.TCPAddr) []string {
	if addr.IP.IsLoopback() {
		return nil
	}
	if len(addr.IP) != 0 && !addr.IP.IsUnspecified() {
		return []string{"http://" + addr.String()}
	}
	addrs, _ := net.InterfaceAddrs()
	var urls []string
	for _, a := range addrs {
		ip, _, err := net.ParseCIDR(a.String())
		if err != nil || !ip.IsGlobalUnicast() || (addr.IP.To4() != nil && ip.To4() == nil) {
			continue
		}
		urls = append(urls, "http://"+(&net.TCPAddr{IP: ip, Port: addr.Port}).String())
	}
	return urls
}
