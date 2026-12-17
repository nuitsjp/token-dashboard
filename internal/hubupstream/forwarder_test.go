package hubupstream

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

func waitCondition(t *testing.T, timeout time.Duration, check func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", msg)
}

func TestForwarderInitialSyncRetryAndTokenNonDisclosure(t *testing.T) {
	const upstreamToken = "super-secret-upstream-token-999"

	lowerDir := t.TempDir()
	lowerStore, err := hubstore.Open(lowerDir, "work-hub")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	if _, err := lowerStore.Ingest(hubstore.IngestRequest{
		Nodes: []hubstore.NodeSnapshot{{
			NodeID:    "work-win-b",
			NodeName:  "Work B",
			Via:       []string{"sub-hub"},
			UpdatedAt: now,
			Days: map[string]hubstore.DailyUsage{
				"2026-12-10": {Tokens: hubstore.TokenCounts{Input: 100}, CostUSD: 0.1},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// A temporary outage and an upstream credential rotation must not discard
	// pending dates. Later updates may contain only a different day.
	var attempts atomic.Int32
	var mu sync.Mutex
	var received []hubstore.IngestRequest
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hubwire.Path || r.Header.Get(hubwire.IngestHeader) != "Bearer "+upstreamToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch attempts.Add(1) {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 2:
			w.WriteHeader(http.StatusUnauthorized)
			return
		case 3:
			w.WriteHeader(http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if hubwire.Write(r.Context(), c, hubwire.Ready, "", hubwire.Permissions{Send: true}) != nil {
			return
		}
		for {
			m, err := hubwire.Read(r.Context(), c)
			if err != nil {
				return
			}
			var req hubstore.IngestRequest
			if m.Type != hubwire.Push || json.Unmarshal(m.Payload, &req) != nil {
				t.Error("invalid usage push")
				return
			}
			mu.Lock()
			received = append(received, req)
			lostReply := len(received) == 1
			mu.Unlock()
			// Drop the connection just after storing the initial history.
			if lostReply {
				return
			}
			if hubwire.Write(r.Context(), c, hubwire.Result, m.ID, hubwire.Receipt{Code: "accepted"}) != nil {
				return
			}
		}
	}))
	defer ts.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	fwd, err := New(Config{
		BaseURL:     ts.URL + "/",
		IngestToken: upstreamToken,
		HubID:       "work-hub",
		FirstDelay:  20 * time.Millisecond,
		MaxDelay:    60 * time.Millisecond,
	}, lowerStore, logger)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fwd.Run(ctx)
	}()

	// Add a second day while the initial snapshot is waiting for retry.
	waitCondition(t, 3*time.Second, func() bool { return attempts.Load() > 0 }, "initial sync attempt")
	if _, err := lowerStore.Ingest(hubstore.IngestRequest{
		Nodes: []hubstore.NodeSnapshot{{
			NodeID:    "work-win-b",
			Via:       []string{"sub-hub"},
			UpdatedAt: now.Add(time.Minute),
			Days: map[string]hubstore.DailyUsage{
				"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 250}, CostUSD: 0.25},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	waitCondition(t, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, batch := range received {
			for _, n := range batch.Nodes {
				if n.NodeID == "work-win-b" && n.Days["2026-12-11"].Tokens.Input == 250 {
					return true
				}
			}
		}
		return false
	}, "merged retry delivery to upstream")

	cancel()
	<-done

	mu.Lock()
	if len(received) < 3 || received[0].Nodes[0].Days["2026-12-10"].Tokens.Input != 100 || received[1].Nodes[0].Days["2026-12-10"].Tokens.Input != 100 {
		t.Fatal("unacknowledged day was not replayed before the new day")
	}
	var mergedDays = map[string]int64{}
	var lastVia []string
	for _, batch := range received {
		for _, n := range batch.Nodes {
			for d, u := range n.Days {
				mergedDays[d] = u.Tokens.Input
			}
			lastVia = n.Via
		}
	}
	mu.Unlock()

	if mergedDays["2026-12-10"] != 100 || mergedDays["2026-12-11"] != 250 {
		t.Fatalf("expected both days delivered, got %+v", mergedDays)
	}
	if len(lastVia) != 2 || lastVia[0] != "sub-hub" || lastVia[1] != "work-hub" {
		t.Fatalf("expected via [sub-hub work-hub], got %+v", lastVia)
	}
	if strings.Contains(logBuf.String(), upstreamToken) || strings.Contains(logBuf.String(), ts.URL) {
		t.Fatalf("logs leaked secret token or target URL: %s", logBuf.String())
	}
}

func TestForwarderIsolatesCyclicNodeInSameBatch(t *testing.T) {
	upperStore, err := hubstore.Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	upperSrv, err := hubserver.New(hubserver.Config{
		IngestToken: "up-in",
		ReadToken:   "up-read",
	}, upperStore, nil)
	if err != nil {
		t.Fatal(err)
	}
	upperTS := httptest.NewServer(upperSrv.Handler())
	defer upperTS.Close()

	lowerStore, err := hubstore.Open(t.TempDir(), "work-hub")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	// Pre-populate both a cyclic node and a healthy node so they enter the initial batch together.
	if _, err := lowerStore.Ingest(hubstore.IngestRequest{
		Nodes: []hubstore.NodeSnapshot{
			{
				NodeID:    "cyclic-node",
				Via:       []string{"home-ubuntu"},
				UpdatedAt: now,
				Days:      map[string]hubstore.DailyUsage{"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 10}, CostUSD: 0.01}},
			},
			{
				NodeID:    "healthy-node",
				UpdatedAt: now,
				Days:      map[string]hubstore.DailyUsage{"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 500}, CostUSD: 0.5}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	fwd, err := New(Config{
		BaseURL:     upperTS.URL,
		IngestToken: "up-in",
		HubID:       "work-hub",
		FirstDelay:  20 * time.Millisecond,
		MaxDelay:    60 * time.Millisecond,
	}, lowerStore, nil)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fwd.Run(ctx)
	}()

	waitCondition(t, 3*time.Second, func() bool {
		snap := upperStore.Snapshot()
		return len(snap.Nodes) == 1 && snap.Nodes[0].NodeID == "healthy-node"
	}, "healthy node isolated and delivered despite cyclic node in same batch")

	cancel()
	<-done

	snap := upperStore.Snapshot()
	if len(snap.Nodes) != 1 || snap.Nodes[0].NodeID != "healthy-node" || len(snap.Nodes[0].Via) != 1 || snap.Nodes[0].Via[0] != "work-hub" {
		t.Fatalf("unexpected upper store snapshot: %+v", snap.Nodes)
	}
}

func TestForwarderBacksOffAndLogsReasonOnPushTimeout(t *testing.T) {
	store, err := hubstore.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	store.SetHost(hubstore.Host{NodeID: "slow-node"})
	if _, err := store.Ingest(hubstore.IngestRequest{
		Nodes: []hubstore.NodeSnapshot{{
			NodeID:    "slow-node",
			UpdatedAt: time.Now().UTC(),
			Days:      map[string]hubstore.DailyUsage{"2026-12-18": {Tokens: hubstore.TokenCounts{Input: 42}}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var disconnects atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			CompressionMode: websocket.CompressionContextTakeover,
		})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = hubwire.Write(r.Context(), c, hubwire.Ready, "", hubwire.Permissions{Send: true})
		// Read the push but never send usage.result so the client hits push_timeout.
		_, _ = hubwire.Read(r.Context(), c)
		<-r.Context().Done()
		disconnects.Add(1)
	}))
	defer ts.Close()

	var logBuf bytes.Buffer
	var logMu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(&lockedWriter{mu: &logMu, buf: &logBuf}, nil))
	fwd, err := New(Config{
		BaseURL:         ts.URL,
		IngestToken:     "tok",
		FirstDelay:      20 * time.Millisecond,
		MaxDelay:        80 * time.Millisecond,
		TransferTimeout: 60 * time.Millisecond,
	}, store, logger)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fwd.Run(ctx)
	}()

	waitCondition(t, 3*time.Second, func() bool {
		logMu.Lock()
		defer logMu.Unlock()
		return strings.Count(logBuf.String(), "hub_link_disconnected") >= 2
	}, "at least two push timeout disconnects")
	cancel()
	<-done

	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	if !strings.Contains(logs, `"reason":"push_timeout"`) {
		t.Fatalf("expected push_timeout reason in logs, got: %s", logs)
	}
	if !strings.Contains(logs, `"retryIn":"40ms"`) {
		t.Fatalf("expected exponential backoff after timeout without exchange, got: %s", logs)
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
