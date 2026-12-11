package hubserver

import (
	"bufio"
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

	"token-monitor-turzx/internal/hubstore"
)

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
	srv, err := New(Config{
		IngestToken:  ingestSecret,
		ReadToken:    readSecret,
		MaxBodyBytes: 512,
	}, store, logger)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. /healthz works without auth
	res, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", res.StatusCode)
	}
	res.Body.Close()

	// 2. Missing / wrong bearer token -> 401
	for _, tc := range []struct {
		method, path, auth string
	}{
		{http.MethodPost, "/api/v1/ingest", ""},
		{http.MethodPost, "/api/v1/ingest", "Bearer " + readSecret},
		{http.MethodGet, "/api/v1/stream", ""},
		{http.MethodGet, "/api/v1/stream", "Bearer " + ingestSecret},
	} {
		req, _ := http.NewRequest(tc.method, ts.URL+tc.path, strings.NewReader(`{"nodes":[]}`))
		if tc.auth != "" {
			req.Header.Set("Authorization", tc.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s expected 401, got %d", tc.method, tc.path, resp.StatusCode)
		}
		if strings.Contains(string(body), ingestSecret) || strings.Contains(string(body), readSecret) {
			t.Fatalf("response leaked secret token")
		}
	}

	// 3. Trailing JSON garbage -> 400
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest", strings.NewReader(`{"nodes":[]}{"extra":1}`))
	req.Header.Set("Authorization", "Bearer "+ingestSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("trailing json expected 400, got %d", resp.StatusCode)
	}

	// 4. Oversized body -> 413
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest", strings.NewReader(`{"nodes":[{"nodeId":"`+strings.Repeat("a", 600)+`"}]}`))
	req.Header.Set("Authorization", "Bearer "+ingestSecret)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body expected 413, got %d", resp.StatusCode)
	}

	// 5. Cycle in via -> 409
	payload, _ := json.Marshal(hubstore.IngestRequest{
		Nodes: []hubstore.NodeSnapshot{{
			NodeID: "loop-node", Via: []string{"home-ubuntu"}, UpdatedAt: time.Now().UTC(), Days: map[string]hubstore.DailyUsage{},
		}},
	})
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+ingestSecret)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("via cycle expected 409, got %d", resp.StatusCode)
	}

	if strings.Contains(logBuf.String(), ingestSecret) || strings.Contains(logBuf.String(), readSecret) {
		t.Fatalf("logs leaked secret token")
	}
}

func TestServerSSEHeartbeat(t *testing.T) {
	store, err := hubstore.Open(t.TempDir(), "home-ubuntu")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(Config{
		IngestToken:       "ingest-tok",
		ReadToken:         "read-tok",
		HeartbeatInterval: 30 * time.Millisecond,
	}, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/stream", nil)
	req.Header.Set("Authorization", "Bearer read-tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	sawSnapshot := false
	sawHeartbeat := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "event: snapshot" {
			sawSnapshot = true
		}
		if line == ": hb" {
			sawHeartbeat = true
			break
		}
	}
	if !sawSnapshot || !sawHeartbeat {
		t.Fatalf("expected snapshot and heartbeat, got snapshot=%v heartbeat=%v", sawSnapshot, sawHeartbeat)
	}
}
