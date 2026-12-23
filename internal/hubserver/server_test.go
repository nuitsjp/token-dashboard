package hubserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

func TestManagementOnEitherUsageCredential(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := t.TempDir()
	store, err := hubstore.Open(dir, "top")
	if err != nil {
		t.Fatal(err)
	}
	manager := fleet.New(ctx, fleet.Config{HubID: "top", Dir: dir})
	srv, err := New(Config{IngestToken: "upload", ReadToken: "display", Fleet: manager}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.0.2.10:1234"
		srv.Handler().ServeHTTP(w, r)
	}))
	defer ts.Close()
	for header, token := range map[string]string{hubwire.IngestHeader: "upload", hubwire.ReadHeader: "display"} {
		c, _, err := websocket.Dial(ctx, ts.URL+hubwire.Path, &websocket.DialOptions{
			HTTPHeader: http.Header{header: {"Bearer " + token}},
		})
		if err != nil {
			t.Fatal(err)
		}
		msg, err := hubwire.Read(ctx, c)
		c.CloseNow()
		var perms hubwire.Permissions
		if err != nil || msg.Type != hubwire.Ready || json.Unmarshal(msg.Payload, &perms) != nil ||
			!perms.Devices || !perms.Manage || perms.Read != (header == hubwire.ReadHeader) || perms.Send != (header == hubwire.IngestHeader) {
			t.Fatalf("permissions for %s: %+v, %v", header, perms, err)
		}
	}
}

func TestServerAuthErrorsAndTokenNonDisclosure(t *testing.T) {
	const (
		ingestSecret = "super-secret-ingest-token-123"
		readSecret   = "super-secret-read-token-456"
	)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	store, err := hubstore.Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	store.SetHost(hubstore.Host{NodeID: "private-id", NodeName: "Home-Mini", HubName: "Home", Version: "2.0.13"})
	srv, err := New(Config{IngestToken: ingestSecret, ReadToken: readSecret, MaxBodyBytes: 512}, store, logger)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	res, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.StatusCode)
	}
	for _, header := range []http.Header{
		{}, {hubwire.IngestHeader: {"Bearer " + readSecret}}, {hubwire.ReadHeader: {"Bearer " + ingestSecret}},
	} {
		_, resp, err := websocket.Dial(ctx, ts.URL+hubwire.Path, &websocket.DialOptions{HTTPHeader: header})
		if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatal("expected unauthorized")
		}
		body, _ := io.ReadAll(resp.Body)
		if bytes.Contains(body, []byte(ingestSecret)) || bytes.Contains(body, []byte(readSecret)) {
			t.Fatal("secret in response")
		}
	}
	dial := func() *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, ts.URL+hubwire.Path, &websocket.DialOptions{HTTPHeader: http.Header{hubwire.IngestHeader: {"Bearer " + ingestSecret}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		msg, err := hubwire.Read(ctx, c)
		if err != nil || msg.Type != hubwire.Ready {
			t.Fatalf("ready: %v", err)
		}
		var ready hubwire.SessionReady
		want := hubwire.HubIdentity{HubID: "home-ubuntu", NodeName: "Home-Mini", HubName: "Home", Version: "2.0.13"}
		if json.Unmarshal(msg.Payload, &ready) != nil || ready.Permissions != (hubwire.Permissions{Send: true}) ||
			ready.Hub == nil || *ready.Hub != want || bytes.Contains(msg.Payload, []byte("private-id")) {
			t.Fatalf("unexpected upload-only session: %s", msg.Payload)
		}
		return c
	}
	for _, data := range []string{`{"type":"usage.push","payload":{}}{}`, strings.Repeat("a", 600)} {
		c := dial()
		if err := c.Write(ctx, websocket.MessageText, []byte(data)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Read(ctx); err == nil {
			t.Fatal("malformed or oversized message accepted")
		}
	}
	c := dial()
	req := hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{{NodeID: "loop-node", Via: []string{"home-ubuntu"}, UpdatedAt: time.Now().UTC()}}}
	if err := hubwire.Write(ctx, c, hubwire.Push, "1", req); err != nil {
		t.Fatal(err)
	}
	result, err := hubwire.Read(ctx, c)
	var receipt hubwire.Receipt
	if err != nil || json.Unmarshal(result.Payload, &receipt) != nil || receipt.Code != "cycle" {
		t.Fatal("expected cycle rejection")
	}
	if strings.Contains(logBuf.String(), ingestSecret) || strings.Contains(logBuf.String(), readSecret) {
		t.Fatal("secret in log")
	}
}

func TestServerWebSocketHeartbeat(t *testing.T) {
	store, err := hubstore.Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{IngestToken: "ingest-tok", ReadToken: "read-tok", HeartbeatInterval: 30 * time.Millisecond}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ping := make(chan struct{}, 1)
	c, _, err := websocket.Dial(ctx, ts.URL+hubwire.Path, &websocket.DialOptions{
		HTTPHeader: http.Header{hubwire.ReadHeader: {"Bearer read-tok"}},
		OnPingReceived: func(context.Context, []byte) bool {
			select {
			case ping <- struct{}{}:
			default:
			}
			return true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	for _, kind := range []string{hubwire.Ready, hubwire.Snapshot} {
		if m, err := hubwire.Read(ctx, c); err != nil || m.Type != kind {
			t.Fatalf("want %s: %v", kind, err)
		}
	}
	closed := c.CloseRead(ctx)
	select {
	case <-closed.Done():
		t.Fatal("no heartbeat")
	case <-ping:
	}
}
