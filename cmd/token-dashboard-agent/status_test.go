package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"token-monitor-turzx/internal/agentconfig"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
)

func TestStatusWithoutServiceEnvironment(t *testing.T) {
	dir := t.TempDir()
	store, err := hubstore.Open(dir, "private")
	if err != nil {
		t.Fatal(err)
	}
	hub, err := hubserver.New(hubserver.Config{IngestToken: "send-secret", ReadToken: "read-secret"}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(hub.Handler())
	defer ts.Close()

	t.Setenv("PATH", dir) // No Tailscale installed.
	t.Setenv(agentconfig.EnvReadToken, "")
	t.Setenv(agentconfig.EnvIngestToken, "")
	path := filepath.Join(dir, "agent.json")
	data := fmt.Sprintf(`{"hubId":"private","dataDir":%q,"hub":{"enabled":true,"listen":%q},"upstream":{"url":"https://secret.invalid","ingestToken":"secret"}}`, filepath.ToSlash(dir), ts.Listener.Addr().String())
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := agentconfig.Load(path); err == nil {
		t.Fatal("daemon must still require its tokens")
	}
	var out bytes.Buffer
	check := func(count string) {
		t.Helper()
		out.Reset()
		if err := showStatus(path, &out); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{buildVersion, "Running", "private", "No remote URL detected", ts.URL + " (this host only)", count + " devices online"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("missing %q in %s", want, out.String())
			}
		}
		if strings.Contains(out.String(), "secret") {
			t.Fatal("status disclosed upstream configuration")
		}
	}
	check("0/0")
	_, err = store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{{NodeID: "pc", UpdatedAt: time.Now().UTC()}}})
	if err != nil {
		t.Fatal(err)
	}
	check("1/1")
	ts.Close()
	out.Reset()
	if err := showStatus(path, &out); err == nil || !strings.Contains(out.String(), "Unavailable") || strings.Contains(out.String(), "Running") {
		t.Fatalf("stopped hub reported as running: %q, %v", out.String(), err)
	}
}

func TestHealthMustIdentifyConfiguredHub(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
	}{
		{"mismatch", `{"status":"ok","hubId":"other"}`, 200},
		{"unhealthy", `{"status":"down","hubId":"private"}`, 200},
		{"not json", "secret", 200},
		{"trailing data", `{"status":"ok","hubId":"private"}secret`, 200},
		{"error", `{"status":"ok","hubId":"private"}`, 500},
		{"redirect", "", 302},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/healthz" || r.Method != "GET" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected request")
				}
				w.Header().Set("Location", "/secret")
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer ts.Close()
			if err := checkHealth(ts.Listener.Addr().(*net.TCPAddr), "private"); err == nil || strings.Contains(err.Error(), "secret") {
				t.Fatalf("health error = %v", err)
			}
		})
	}
}

func TestServeURLsOnlyMatchingHTTPSRoot(t *testing.T) {
	var cfg serveConfig
	if err := json.Unmarshal([]byte(`{
	"TCP":{"443":{"HTTPS":true},"9443":{"HTTPS":true},"80":{"HTTP":true}},
	"Web":{
	"home.example.ts.net:9443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:17321/"}}},
	"other.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:17322"}}},
	"remote.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://192.168.0.2:17321"}}},
	"path.example.ts.net:443":{"Handlers":{"/sub":{"Proxy":"17321"}}},
	"plain.example.ts.net:80":{"Handlers":{"/":{"Proxy":"127.0.0.1:17321"}}},
	"hidden@name:443":{"Handlers":{"/":{"Proxy":"17321"}}}
	},
	"Foreground":{"session":{"TCP":{"443":{"HTTPS":true}},"Web":{"home.example.ts.net:443":{"Handlers":{"/":{"Proxy":"localhost:17321"}}}}}}
	}`), &cfg); err != nil {
		t.Fatal(err)
	}
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 17321}
	urls := cfg.urls(addr)
	slices.Sort(urls)
	if !slices.Equal(urls, []string{"https://home.example.ts.net", "https://home.example.ts.net:9443"}) {
		t.Fatalf("unexpected URLs %v", urls)
	}
}

func TestProxyMustMatchListener(t *testing.T) {
	for _, tc := range []struct {
		listen, proxy string
		want          bool
	}{
		{"127.0.0.1:17321", "17321", true},
		{"[::1]:17321", "http://[::1]:17321", true},
		{"127.0.0.2:17321", "localhost:17321", false},
		{"0.0.0.0:17321", "http://127.0.0.1:17321", true},
		{"0.0.0.0:17321", "http://[::1]:17321", false},
		{"0.0.0.0:17321", "http://0.0.0.0:17321", false},
		{"127.0.0.1:17321", "http://user@127.0.0.1:17321", false},
		{"127.0.0.1:17321", "http://127.0.0.1:17321/other", false},
	} {
		addr, err := net.ResolveTCPAddr("tcp", tc.listen)
		if err != nil {
			t.Fatal(err)
		}
		if matchesProxy(tc.proxy, addr) != tc.want {
			t.Errorf("listen %s, proxy %s, want %t", tc.listen, tc.proxy, tc.want)
		}
	}
}

func TestListenerURLs(t *testing.T) {
	for _, tc := range []struct{ listen, probe string }{
		{":17321", "127.0.0.1:17321"},
		{"0.0.0.0:17321", "127.0.0.1:17321"},
		{"[::]:17321", "[::1]:17321"},
		{"[::1]:17321", "[::1]:17321"},
		{"192.168.1.15:17321", "192.168.1.15:17321"},
	} {
		addr, err := net.ResolveTCPAddr("tcp", tc.listen)
		if err != nil {
			t.Fatal(err)
		}
		if got := probeAddr(addr); got != tc.probe {
			t.Errorf("probeAddr(%s) = %s", tc.listen, got)
		}
		urls := directURLs(addr)
		if tc.listen == "192.168.1.15:17321" && !slices.Equal(urls, []string{"http://192.168.1.15:17321"}) {
			t.Errorf("direct URLs %v", urls)
		}
		for _, u := range urls {
			if u == "http://0.0.0.0:17321" || u == "http://[::]:17321" || u == "http://[::1]:17321" || u == "http://127.0.0.1:17321" {
				t.Errorf("unexpected remote URL %s", u)
			}
		}
	}
}
