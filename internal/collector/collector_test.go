package collector

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

func TestChangedDaysRetainsCorrectionsAndSkipsUnchangedDates(t *testing.T) {
	old := hubstore.DailyUsage{
		Tokens: hubstore.TokenCounts{Input: 10}, CostUSD: 1,
		Clients: map[string]hubstore.Breakdown{"agent": {CostUSD: 1}},
		Models:  map[string]hubstore.Breakdown{"model": {CostUSD: 1}},
	}
	previous := map[string]hubstore.DailyUsage{
		"2026-04-01": old, "2026-04-02": old, "2026-04-03": old, "2026-04-04": old,
		"2026-04-05": old, "2026-04-06": old,
	}
	current := maps.Clone(previous)
	delete(current, "2026-04-01")
	cost := old
	cost.CostUSD = 0.75
	current["2026-04-02"] = cost
	tool := old
	tool.Clients = map[string]hubstore.Breakdown{"new": {CostUSD: 1}}
	current["2026-04-03"] = tool
	model := old
	model.Models = map[string]hubstore.Breakdown{"other": {CostUSD: 1}}
	current["2026-04-04"] = model
	tokens := old
	tokens.Tokens.Output = 1
	current["2026-04-05"] = tokens
	current["2026-04-07"] = hubstore.DailyUsage{}
	if initial := changedDays(nil, current); len(initial) != len(current) {
		t.Fatalf("initial publication omitted days: %v", initial)
	}
	delta := changedDays(previous, current)
	if len(delta) != 5 {
		t.Fatalf("expected four corrections and a new day: %v", delta)
	}
	for _, date := range []string{"2026-04-02", "2026-04-03", "2026-04-04", "2026-04-05", "2026-04-07"} {
		if _, ok := delta[date]; !ok {
			t.Errorf("missing correction or new day: %s", date)
		}
	}
}

func TestParseGraphPreservesTokensClientsModels(t *testing.T) {
	raw := []byte(`{
  "summary": { "clients": ["claude", "codex"] },
  "contributions": [
    {
      "date": "2026-12-11",
      "totals": { "cost": 0.45 },
      "tokenBreakdown": { "input": 1000, "output": 200, "cacheRead": 500, "cacheWrite": 50, "reasoning": 30 },
      "clients": [
        {
          "client": "claude",
          "modelId": "claude-sonnet-4-5",
          "tokens": { "input": 600, "output": 100, "cacheRead": 500, "cacheWrite": 50, "reasoning": 0 },
          "cost": 0.25
        },
        {
          "client": "codex",
          "modelId": "gpt-5",
          "tokens": { "input": 400, "output": 100, "cacheRead": 0, "cacheWrite": 0, "reasoning": 30 },
          "cost": 0.20
        }
      ]
    }
  ]
}`)
	days, clients, err := ParseGraph(raw)
	if err != nil {
		t.Fatalf("ParseGraph: %v", err)
	}
	if len(clients) != 2 {
		t.Fatalf("expected 2 summary clients, got %v", clients)
	}
	day := days["2026-12-11"]
	if day.Tokens.Input != 1000 || day.Tokens.Reasoning != 30 || day.CostUSD != 0.45 {
		t.Fatalf("unexpected day totals: %+v", day)
	}
	if day.Clients["claude"].Tokens.CacheRead != 500 || day.Clients["codex"].Tokens.Reasoning != 30 {
		t.Fatalf("unexpected clients breakdown: %+v", day.Clients)
	}
	if day.Models["claude-sonnet-4-5"].CostUSD != 0.25 || day.Models["gpt-5"].Tokens.Input != 400 {
		t.Fatalf("unexpected models breakdown: %+v", day.Models)
	}
}

func TestParseLimitsAndBurnRate(t *testing.T) {
	raw := []byte(`[
  {
    "provider": "claude",
    "plan": "Max",
    "email": "user@example.com",
    "metrics": [
      { "label": "5-hour", "used_percent": 25.0, "remaining_percent": 75.0, "resets_at": "2026-12-11T15:00:00Z" }
    ]
  }
]`)
	limits, err := ParseLimits(raw)
	if err != nil {
		t.Fatalf("ParseLimits: %v", err)
	}
	if len(limits.Providers) != 1 || limits.Providers[0].Windows[0].Kind != "session" || *limits.Providers[0].Windows[0].RemainingPercent != 75 {
		t.Fatalf("unexpected limits: %+v", limits)
	}

	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	samples := recordBurnSample(nil, t0, map[string]hubstore.DailyUsage{
		"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 1000}, CostUSD: 1.0},
	})
	samples = recordBurnSample(samples, t0.Add(2*time.Minute), map[string]hubstore.DailyUsage{
		"2026-12-11": {Tokens: hubstore.TokenCounts{Input: 2200}, CostUSD: 1.5},
	})
	br := computeBurnRate(samples, t0.Add(2*time.Minute))
	if br.TokensPerMin != 600 || br.CostUSDPerHour != 15 {
		t.Fatalf("unexpected burn rate: %+v", br)
	}
}

func TestCollectorCollectLimitsToggleAndErrorResilience(t *testing.T) {
	// Build a tiny fake tokscale helper binary from this test's helper process.
	fakeExe := buildFakeTokscale(t)
	logFile := filepath.Join(t.TempDir(), "invocations.log")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-ide"), 0o700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var snapshots []hubstore.NodeSnapshot

	col, err := New(Config{
		NodeID:        "work-win-b",
		NodeName:      "Work B",
		DataDir:       t.TempDir(),
		TokscalePath:  fakeExe,
		CollectLimits: false,
		PollInterval:  100 * time.Millisecond,
		Env:           append(os.Environ(), "FAKE_TOKSCALE_LOG="+logFile),
	}, func(snap hubstore.NodeSnapshot) error {
		mu.Lock()
		snapshots = append(snapshots, snap)
		mu.Unlock()
		return nil
	}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		col.Run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(snapshots)
		mu.Unlock()
		log, _ := os.ReadFile(logFile)
		if n >= 2 && containsLine(string(log), "antigravity sync --no-spinner") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if len(snapshots) < 2 {
		t.Fatalf("expected a new snapshot after an unchanged poll, got %d", len(snapshots))
	}
	if !snapshots[1].LastSeenAt.After(snapshots[0].LastSeenAt) || len(snapshots[1].Days) != 0 {
		t.Fatal("an idle collector must renew lastSeenAt without resending unchanged days")
	}
	if snapshots[0].Limits != nil {
		t.Fatalf("expected nil limits when collectLimits=false, got %+v", snapshots[0].Limits)
	}
	if snapshots[0].Days["2026-12-11"].Models["claude-sonnet-4-5"].Tokens.Input != 100 {
		t.Fatalf("expected parsed model tokens, got %+v", snapshots[0].Days)
	}
	invocations, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read invocations: %v", err)
	}
	if !containsLine(string(invocations), "antigravity sync --no-spinner") {
		t.Fatalf("expected Antigravity sync with limits disabled and no Cursor account: %s", invocations)
	}
	if containsLine(string(invocations), "usage --json") {
		t.Fatalf("usage --json must not be called when collectLimits=false: %s", string(invocations))
	}

	// The desktop can also display Local while forwarding this collector.
	// Only the reader should synchronize their shared Antigravity cache.
	t.Run("shared Local cache", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		logFile := filepath.Join(t.TempDir(), "shared.log")
		cfg := col.cfg
		cfg.LocalReaderActive = true
		cfg.Env = append(os.Environ(), "FAKE_TOKSCALE_LOG="+logFile)
		shared, err := New(cfg, func(hubstore.NodeSnapshot) error {
			cancel()
			return nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		shared.Run(ctx)
		log, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		if !containsLine(string(log), "graph --no-spinner") || containsLine(string(log), "antigravity status --json") {
			t.Fatalf("expected graph without a second IDE sync worker: %s", log)
		}
	})
}

func containsLine(text, want string) bool {
	for _, line := range splitLines(text) {
		if line == want {
			return true
		}
	}
	return false
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := range len(s) {
		if s[i] == '\n' {
			line := s[start:i]
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			out = append(out, line)
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func buildFakeTokscale(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	out := filepath.Join(dir, "fake-tokscale"+ext)
	code := `package main
import (
	"fmt"
	"os"
	"strings"
)
func main() {
	if logPath := os.Getenv("FAKE_TOKSCALE_LOG"); logPath != "" {
		f, _ := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if f != nil {
			fmt.Fprintln(f, strings.Join(os.Args[1:], " "))
			f.Close()
		}
	}
	if len(os.Args) >= 2 && os.Args[1] == "cursor" {
		fmt.Println("{\"synced\":false,\"error\":\"Not authenticated\"}")
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "antigravity" {
		if os.Args[2] == "status" {
			fmt.Println("{\"detectedConnections\":1}")
			return
		}
		// A failed IDE sync must not stop graph collection.
		os.Exit(1)
	}
	for _, arg := range os.Args[1:] {
		if arg == "graph" {
			fmt.Println("{\"summary\":{\"clients\":[\"claude\"]},\"contributions\":[{\"date\":\"2026-12-11\",\"totals\":{\"cost\":0.1},\"tokenBreakdown\":{\"input\":100,\"output\":20,\"cacheRead\":0,\"cacheWrite\":0,\"reasoning\":0},\"clients\":[{\"client\":\"claude\",\"modelId\":\"claude-sonnet-4-5\",\"tokens\":{\"input\":100,\"output\":20,\"cacheRead\":0,\"cacheWrite\":0,\"reasoning\":0},\"cost\":0.1}]}]}")
			return
		}
	}
	fmt.Println("[]")
}
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, src)
	if outBytes, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake tokscale: %v\n%s", err, string(outBytes))
	}
	_ = json.Valid([]byte("{}"))
	return out
}

func TestParseDuplicateQuotaBeforeSending(t *testing.T) {
	full := `{"provider":"Antigravity","metrics":[{"label":"weekly","remaining_percent":100},{"label":"5h","remaining_percent":100}]}`
	low := `{"provider":"Antigravity","metrics":[{"label":"weekly","used_percent":87}]}`
	other := `{"provider":"Antigravity","email":"other","metrics":[{"label":"weekly","remaining_percent":90}]}`
	for _, pair := range []string{full + "," + low, low + "," + full} {
		limits, err := ParseLimits([]byte("[" + pair + "," + other + "]"))
		if err != nil || len(limits.Providers) != 2 {
			t.Fatalf("unexpected providers: %+v %v", limits, err)
		}
		w := limits.Providers[0].Windows
		if len(w) != 2 || w[0].UsedPercent == nil || *w[0].UsedPercent != 87 || w[1].Label != "5h" {
			t.Fatalf("unexpected windows: %+v", w)
		}
	}
}

func TestParseLimitsUsesAccountLabelWhenEmailMissing(t *testing.T) {
	raw := `[
		{"provider":"Antigravity","account":{"id":"gemini-models","label":"Gemini Models"},"email":null,"metrics":[{"label":"5h","remaining_percent":76.5}]},
		{"provider":"Antigravity","account":{"id":"claude-and-gpt-models","label":"Claude and GPT models"},"email":null,"metrics":[{"label":"5h","remaining_percent":100}]},
		{"provider":"Antigravity","account":{"id":"fallback-id","label":""},"email":null,"metrics":[{"label":"5h","remaining_percent":90}]},
		{"provider":"Codex","account":{"id":"acct-1","label":"Work"},"email":"u@example.com","metrics":[{"label":"5h","remaining_percent":80}]}
	]`
	limits, err := ParseLimits([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(limits.Providers) != 4 {
		t.Fatalf("expected 4 distinct providers, got %+v", limits.Providers)
	}
	want := []string{"Gemini Models", "Claude and GPT models", "fallback-id", "u@example.com"}
	for i, w := range want {
		if got := limits.Providers[i].AccountLabel; got != w {
			t.Fatalf("provider[%d].AccountLabel = %q, want %q", i, got, w)
		}
	}
}

func TestCollectorThrottlesIdlePublishesAndOmitsUnchangedLimits(t *testing.T) {
	fakeExe := buildFakeTokscale(t)
	logFile := filepath.Join(t.TempDir(), "invocations.log")
	limitsCh := make(chan hubstore.Limits, 1)

	var mu sync.Mutex
	var snapshots []hubstore.NodeSnapshot
	var okResults int

	col, err := New(Config{
		NodeID:            "idle-node",
		NodeName:          "Idle Node",
		DataDir:           t.TempDir(),
		TokscalePath:      fakeExe,
		CollectLimits:     true,
		HistoryHome:       t.TempDir(), // Skip background usage/cursor/antigravity calls; feed limits via DesktopLimits.
		DesktopLimits:     limitsCh,
		PollInterval:      40 * time.Millisecond,
		HeartbeatInterval: 220 * time.Millisecond,
		OnResult: func(ok bool) {
			if ok {
				mu.Lock()
				okResults++
				mu.Unlock()
			}
		},
		Env: append(os.Environ(), "FAKE_TOKSCALE_LOG="+logFile),
	}, func(snap hubstore.NodeSnapshot) error {
		mu.Lock()
		snapshots = append(snapshots, snap)
		mu.Unlock()
		return nil
	}, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		col.Run(ctx)
	}()

	// Wait for initial graph publish.
	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", msg)
	}
	waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(snapshots) >= 1
	}, "initial graph snapshot")

	// Feed a limits update once; it must be published immediately with Limits attached.
	rem := 70.0
	limitsCh <- hubstore.Limits{Providers: []hubstore.ProviderLimit{{
		Provider: "claude", AccountLabel: "user@example.com", PlanLabel: "Max",
		Windows: []hubstore.Window{{Kind: "session", Label: "5h", ShowMeter: true, RemainingPercent: &rem}},
	}}}

	// Wait until the subsequent idle heartbeat fires after HeartbeatInterval.
	waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(snapshots) >= 3
	}, "limits publish followed by idle heartbeat")

	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if snapshots[0].Limits != nil {
		t.Fatalf("initial graph publish should not have limits: %+v", snapshots[0].Limits)
	}
	if snapshots[1].Limits == nil || snapshots[1].LimitsUpdatedAt == nil {
		t.Fatalf("second publish must include updated limits: %+v", snapshots[1])
	}
	if snapshots[2].Limits != nil || snapshots[2].LimitsUpdatedAt != nil {
		t.Fatalf("subsequent idle heartbeat must omit unchanged limits, got %+v", snapshots[2])
	}
	if len(snapshots[2].Days) != 0 {
		t.Fatalf("idle heartbeat must omit unchanged days, got %+v", snapshots[2].Days)
	}
	gap := snapshots[2].LastSeenAt.Sub(snapshots[1].LastSeenAt)
	if gap < 180*time.Millisecond {
		t.Fatalf("idle heartbeat fired too early: gap=%v (heartbeat=220ms)", gap)
	}
	// Multiple graph polls should have succeeded and reported ok even while idle publishes were skipped.
	if okResults < 4 {
		t.Fatalf("expected skipped idle polls to still report ok result, got okResults=%d", okResults)
	}
}
