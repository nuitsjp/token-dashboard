package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/usage"
)

func TestReceiverSnapshotAndUpdateMerge(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.Local)
	rem := 72.0
	var reqPath, reqAuth, legacyHeader atomic.Value

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqPath.Store(r.URL.Path)
		reqAuth.Store(r.Header.Get("Authorization"))
		legacyHeader.Store(r.Header.Get("x-token-monitor-stream"))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		snap := hubstore.StreamSnapshot{
			HubID:       "home-ubuntu",
			GeneratedAt: now.UTC(),
			Nodes: []hubstore.NodeSnapshot{{
				SchemaVersion: 1,
				NodeID:        "work-win-b",
				NodeName:      "Work B",
				Via:           []string{"work-hub"},
				UpdatedAt:     now.UTC(),
				LastSeenAt:    now.UTC(),
				Days: map[string]hubstore.DailyUsage{
					"2026-12-10": {Tokens: hubstore.TokenCounts{Input: 1000, Output: 200}, CostUSD: 0.40},
					"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 300, Output: 50}, CostUSD: 0.10},
				},
			}},
			Limits: hubstore.Limits{Providers: []hubstore.ProviderLimit{{
				Provider: "claude", AccountLabel: "acct", PlanLabel: "Max",
				Windows: []hubstore.Window{{Kind: "session", Label: "5-hour", ShowMeter: true, RemainingPercent: &rem}},
			}}},
		}
		b, _ := json.Marshal(snap)
		fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", b)
		flusher.Flush()

		upd := hubstore.StreamUpdate{
			HubID:       "home-ubuntu",
			GeneratedAt: now.Add(time.Second).UTC(),
			Nodes: []hubstore.NodeSnapshot{{
				SchemaVersion: 1,
				NodeID:        "work-win-b",
				NodeName:      "Work B",
				Via:           []string{"work-hub"},
				UpdatedAt:     now.Add(time.Second).UTC(),
				LastSeenAt:    now.Add(time.Second).UTC(),
				Days: map[string]hubstore.DailyUsage{
					"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 700, Output: 100}, CostUSD: 0.25},
				},
			}},
			Limits: snap.Limits,
		}
		b2, _ := json.Marshal(upd)
		fmt.Fprintf(w, "event: update\ndata: %s\n\n", b2)
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()

	state := usage.NewState()
	r := New(func() (string, string, error) { return srv.URL, "read-secret", nil }, state, slog.Default())
	r.now = func() time.Time { return now }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if latest := state.Latest(); latest != nil && latest.Periods.Today.TotalTokens == 800 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done

	if reqPath.Load() != "/api/v1/stream" {
		t.Fatalf("expected /api/v1/stream, got %v", reqPath.Load())
	}
	if reqAuth.Load() != "Bearer read-secret" {
		t.Fatalf("unexpected auth header: %v", reqAuth.Load())
	}
	if legacyHeader.Load() != "" {
		t.Fatalf("legacy header must not be sent, got %v", legacyHeader.Load())
	}
	latest := state.Latest()
	if latest == nil {
		t.Fatalf("expected latest stats")
	}
	if latest.Periods.Today.TotalTokens != 800 || latest.Periods.AllTime.TotalTokens != 2000 {
		t.Fatalf("unexpected periods after delta merge: %+v", latest.Periods)
	}
	if latest.Details == nil || len(latest.Details.Nodes) != 1 || latest.Details.HubID != "home-ubuntu" {
		t.Fatalf("unexpected details: %+v", latest.Details)
	}
	if !strings.EqualFold(latest.Details.Nodes[0].Status, "online") {
		t.Fatalf("expected online node status, got %q", latest.Details.Nodes[0].Status)
	}
}
