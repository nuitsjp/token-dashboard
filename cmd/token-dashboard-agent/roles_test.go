package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"token-monitor-turzx/internal/agentconfig"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
)

// Use the real child-initiated WebSocket. Only the OS clipboard, local pipe
// and installer are replaced with test functions.
func TestRemoteAgentOverUploadOnlyLink(t *testing.T) {
	previous := buildVersion
	buildVersion = "1.0.0"
	defer func() { buildVersion = previous }()
	for _, env := range []string{agentconfig.EnvIngestToken, agentconfig.EnvReadToken, agentconfig.EnvUpstreamIngestToken} {
		t.Setenv(env, "")
	}
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	rootDir := t.TempDir()
	store, err := hubstore.Open(rootDir, "top")
	if err != nil {
		t.Fatal(err)
	}
	worker := fleet.NewWorker("2.0.0", nil)
	changed := make(chan struct{}, 1)
	worker.OnChange = func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	root := fleet.Attach(worker, ctx, fleet.Config{HubID: "top", Dir: rootDir, Store: store})
	server, err := hubserver.New(hubserver.Config{Fleet: root, IngestToken: "send", ReadToken: "read"}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.0.2.1:54321"
		server.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()
	desktop := fleet.NewService(nil, "2.0.0", nil)
	fleet.Route(desktop, func(ctx context.Context, req fleet.Request) (fleet.Reply, error) {
		return fleet.Dispatch(ctx, worker, req)
	})
	var clipboard string
	desktop.WriteClipboard = func(s string) bool { clipboard = s; return true }
	listen, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listen.Addr().String()
	listen.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.json")
	body := fmt.Sprintf(`{"dataDir":%q,"hubId":"child","hub":{"enabled":true,"listen":%q},"upstream":{"enabled":true,"url":%q,"ingestToken":"send"}}`, filepath.ToSlash(dir), addr, ts.URL)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := agentconfig.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	installed := make(chan string, 1)
	exit := make(chan error, 1)
	go func() {
		exit <- runRoles(ctx, path, cfg, slog.Default(), func(_ context.Context, v string) error { installed <- v; return nil })
	}()
	wait := func(ready bool) fleet.RemoteDevice {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case err := <-exit:
				t.Fatal("early exit", err)
			case <-changed:
				for _, d := range desktop.RemoteConfigStatus().Devices {
					if d.ID == "hub:child" && (d.State == "ready") == ready {
						return d
					}
				}
			}
		}
	}
	d := wait(true)
	view, err := desktop.GetRemoteConfig(ctx, d.ID, "")
	if err != nil || !view.CanInviteRead || view.UpstreamURL != ts.URL {
		t.Fatal(view, err)
	}
	if got, err := desktop.TestRemoteConnection(ctx, d.ID, "previous", ts.URL, "send", "read"); err != nil || got != "Connected" {
		t.Fatal(got, err)
	}
	if err := desktop.CopyRemoteConnectionString(ctx, d.ID, "", ts.URL, true); err == nil || clipboard != "" {
		t.Fatal("accepted an unlisted address")
	}
	req := fleet.RemoteConfigSave{TargetID: d.ID, Instance: "previous", HubEnabled: true, NodeName: "renamed", HubName: "child-hub", UpstreamEnabled: true, UpstreamURL: ts.URL}
	busy := req
	busy.HubListen = ts.Listener.Addr().String()
	if _, err := desktop.SaveRemoteConfig(ctx, busy); err == nil {
		t.Fatal("accepted occupied port")
	}
	if unchanged, err := agentconfig.Load(path); err != nil || unchanged.Hub.Listen != addr || unchanged.NodeName != cfg.NodeName {
		t.Fatal("rejected change overwrote the file", err)
	}
	// A same-port rebind cannot be checked while the old listener is active.
	// An unavailable interface must leave the parent session usable for repair.
	failed := req
	failed.NodeName = "reconfiguring"
	_, port, _ := net.SplitHostPort(addr)
	failed.HubListen = net.JoinHostPort("192.0.2.19", port)
	if _, err := desktop.SaveRemoteConfig(ctx, failed); err != nil {
		t.Fatal(err)
	}
	for d.Name != failed.NodeName {
		d = wait(true)
	}
	req.HubListen = addr
	view, err = desktop.SaveRemoteConfig(ctx, req)
	if err != nil || view.NodeName != "renamed" || view.Instance != d.Instance {
		t.Fatal(view, err)
	}
	data, _ := json.Marshal(view)
	if strings.Contains(string(data), cfg.Hub.IngestToken) || strings.Contains(string(data), cfg.Hub.ReadToken) {
		t.Fatal("secret in view")
	}
	for d.Name != "renamed" {
		d = wait(true)
	}
	overview, err := fleet.Dispatch(ctx, worker, fleet.Request{Method: "overview", Version: "2.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fleet.Dispatch(ctx, worker, fleet.Request{Method: "startDevice", Target: d.ID, Version: "2.0.0", Plan: overview.Overview.Plan})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case v := <-installed:
		if v != "2.0.0" {
			t.Fatal(v)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	req.UpstreamEnabled = false
	if _, err := desktop.SaveRemoteConfig(ctx, req); err != nil {
		t.Fatal("disconnect lost its response", err)
	}
	wait(false)
	res, err := http.Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	cancel()
	if err := <-exit; err != nil {
		t.Fatal(err)
	}
}
