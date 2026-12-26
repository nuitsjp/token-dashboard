package main

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/analytics"
	"token-monitor-turzx/internal/hub"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
	"token-monitor-turzx/internal/notifications"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/tray"
	"token-monitor-turzx/internal/turzx"
	"token-monitor-turzx/internal/updates"
	"token-monitor-turzx/internal/usage"
)

// Exercise the desktop and Hub with the same year of data. Fixed, exactly
// representable costs keep floating-point summation order out of the results.
func benchmarkSnapshot(now time.Time) hubstore.StreamSnapshot {
	remaining := 65.0
	limits := hubstore.Limits{Providers: []hubstore.ProviderLimit{{Provider: "codex", AccountLabel: "personal", PlanLabel: "Pro", Windows: []hubstore.Window{{Kind: "primary", Label: "5h", ShowMeter: true, RemainingPercent: &remaining}}}}}
	s := hubstore.StreamSnapshot{HubID: "root", GeneratedAt: now, Limits: limits}
	for i := range 5 {
		n := hubstore.NodeSnapshot{NodeID: fmt.Sprintf("pc-%d", i), UpdatedAt: now, LastSeenAt: now, Limits: &limits, LimitsUpdatedAt: &now, Days: make(map[string]hubstore.DailyUsage, 365)}
		for j := range 365 {
			part := hubstore.Breakdown{Tokens: hubstore.TokenCounts{Input: int64(1000 + i + j), Output: 150}, CostUSD: 0.25}
			n.Days[now.AddDate(0, 0, -j).Format(time.DateOnly)] = hubstore.DailyUsage{Tokens: part.Tokens, CostUSD: part.CostUSD, Clients: map[string]hubstore.Breakdown{"codex": part}, Models: map[string]hubstore.Breakdown{"gpt-5": part}, ClientModels: map[string]map[string]hubstore.Breakdown{"codex": {"gpt-5": part}}}
		}
		s.Nodes = append(s.Nodes, n)
	}
	return s
}

func benchmarkJSON(b *testing.B, v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		b.Fatal(err)
	}
	return data
}

func BenchmarkDesktop(b *testing.B) {
	now := time.Now().UTC()
	s := benchmarkSnapshot(now)
	stats := usage.BuildStatsFromSnapshot(s, now)
	state := usage.NewState()
	state.SetSource("Hub")
	state.Set(stats)
	alerts := notifications.New(nil, nil)
	api := analytics.New(state, alerts)
	b.Run("Aggregate", func(b *testing.B) {
		for b.Loop() {
			usage.BuildStatsFromSnapshot(s, now)
		}
	})
	b.Run("FirstDashboard", func(b *testing.B) {
		for b.Loop() {
			state.Set(usage.BuildStatsFromSnapshot(s, now))
			api.GetDashboard("")
		}
	})
	b.Run("DashboardPoll", func(b *testing.B) {
		api.GetDashboard("")
		for b.Loop() {
			api.GetDashboard("")
		}
	})
	b.Run("Tray", func(b *testing.B) {
		for b.Loop() {
			tray.Summarize(stats)
		}
	})
	b.Run("CheckAlerts", func(b *testing.B) {
		cfg := settings.NotificationConfig{Enabled: true, LimitCriticalPercent: 5, LimitWarnPercent: 20, NodeOfflineMinutes: 5}
		for b.Loop() {
			alerts.Evaluate(stats, cfg, now)
		}
	})
	version := api.GetDashboard("").HistoryVersion
	for _, tc := range []struct {
		name string
		get  func() any
	}{
		{"DashboardJSON", func() any { return api.GetDashboard("") }},
		{"DashboardRepeatJSON", func() any { return api.GetDashboard(version) }},
		{"ServiceRepeatJSON", func() any { return state.Publish(version) }},
		{"TrayJSON", func() any { return api.Get() }},
		{"WidgetJSON", func() any { return api.GetWidget() }},
		{"ServiceJSON", func() any { return state.Publish("") }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var data []byte
			for b.Loop() {
				data = benchmarkJSON(b, tc.get())
			}
			b.ReportMetric(float64(len(data)), "wire-B/op")
		})
	}
}

func BenchmarkHubReceive(b *testing.B) {
	now := time.Now().UTC()
	s := benchmarkSnapshot(now)
	initial := hubwire.Message{Type: hubwire.Snapshot, Payload: benchmarkJSON(b, s)}
	b.Run("Initial", func(b *testing.B) {
		r := hub.New(usage.NewState())
		for b.Loop() {
			if err := r.Receive(initial); err != nil {
				b.Fatal(err)
			}
		}
	})
	for _, kind := range []string{"Heartbeat", "Limits", "Today"} {
		b.Run(kind, func(b *testing.B) {
			r := hub.New(usage.NewState())
			if err := r.Receive(initial); err != nil {
				b.Fatal(err)
			}
			var updates [2]hubwire.Message
			for i := range updates {
				n := s.Nodes[0]
				n.LastSeenAt = now.Add(time.Duration(i+1) * time.Second)
				n.Days, n.Limits, n.LimitsUpdatedAt = nil, nil, nil
				limits := s.Limits
				switch kind {
				case "Today":
					n.Days = map[string]hubstore.DailyUsage{now.Format(time.DateOnly): {Tokens: hubstore.TokenCounts{Input: int64(2000 + i)}}}
				case "Limits":
					remaining := float64(55 + i)
					limits.Providers[0].Windows[0].RemainingPercent = &remaining
					n.Limits, n.LimitsUpdatedAt = &limits, &n.LastSeenAt
				}
				updates[i] = hubwire.Message{Type: hubwire.Update, Payload: benchmarkJSON(b, hubstore.StreamUpdate{HubID: s.HubID, Nodes: []hubstore.NodeSnapshot{n}, Limits: limits})}
			}
			i := 0
			for b.Loop() {
				if err := r.Receive(updates[i]); err != nil {
					b.Fatal(err)
				}
				i = 1 - i
			}
		})
	}
}

func BenchmarkHubStore(b *testing.B) {
	s := benchmarkSnapshot(time.Now().UTC())
	store, err := hubstore.Open(b.TempDir(), s.HubID)
	if err != nil {
		b.Fatal(err)
	}
	if _, err = store.Ingest(hubstore.IngestRequest{Nodes: s.Nodes}); err != nil {
		b.Fatal(err)
	}
	b.Run("Snapshot", func(b *testing.B) {
		for b.Loop() {
			store.Snapshot()
		}
	})
	b.Run("ReadDashboard", func(b *testing.B) {
		for b.Loop() {
			usage.BuildStatsFromView(store.ReadOnlySnapshot(), s.GeneratedAt, nil)
		}
	})
	b.Run("PushLoopback", func(b *testing.B) {
		srv, err := hubserver.New(hubserver.Config{IngestToken: "benchmark", ReadToken: "benchmark-read"}, store, nil)
		if err != nil {
			b.Fatal(err)
		}
		ts := httptest.NewServer(srv.Handler())
		defer ts.Close()
		ctx := b.Context()
		c, _, err := websocket.Dial(ctx, ts.URL+hubwire.Path, &websocket.DialOptions{HTTPHeader: http.Header{hubwire.IngestHeader: {"Bearer benchmark"}}})
		if err != nil {
			b.Fatal(err)
		}
		defer c.CloseNow()
		if m, err := hubwire.Read(ctx, c); err != nil || m.Type != hubwire.Ready {
			b.Fatalf("ready: %v %v", m, err)
		}
		req := hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{{NodeID: s.Nodes[0].NodeID, UpdatedAt: s.GeneratedAt}}}
		for b.Loop() {
			if err := hubwire.Write(ctx, c, hubwire.Push, "1", req); err != nil {
				b.Fatal(err)
			}
			m, err := hubwire.Read(ctx, c)
			var receipt hubwire.Receipt
			if err != nil || m.Type != hubwire.Result || json.Unmarshal(m.Payload, &receipt) != nil || receipt.Code != "accepted" {
				b.Fatalf("push: %s %v", m.Payload, err)
			}
		}
	})
}

func BenchmarkSettings(b *testing.B) {
	svc := settings.New(filepath.Join(b.TempDir(), "settings.json"), "test.app", func() ([]turzx.Device, error) { return nil, nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	req := settings.SaveRequest{Source: "Local", CycleSeconds: 30}
	if _, err := svc.Save(req); err != nil {
		b.Fatal(err)
	}
	b.Run("Read", func(b *testing.B) {
		for b.Loop() {
			if _, err := svc.Get(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Save", func(b *testing.B) {
		for b.Loop() {
			req.CycleSeconds = 40 - req.CycleSeconds
			if _, err := svc.Save(req); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkUpdateVerify(b *testing.B) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		b.Fatal(err)
	}
	data, err := updates.Sign(updates.Manifest{AppID: "app", Version: "1.2.3", OS: "windows", Arch: "amd64", Filename: "app.exe", Size: 1, SHA256: strings.Repeat("a", 64)}, priv)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := updates.Verify(data, pub); err != nil {
			b.Fatal(err)
		}
	}
}
