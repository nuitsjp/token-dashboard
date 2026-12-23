package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/antigravity"
	"token-monitor-turzx/internal/hubstore"
)

const (
	defaultPollInterval      = 30 * time.Second
	defaultLimitsInterval    = 2 * time.Minute
	defaultHeartbeatInterval = 2 * time.Minute
	defaultCommandTimeout    = 45 * time.Second
	burnRateWindow           = 15 * time.Minute
)

// Config configures a local tokscale Collector.
type Config struct {
	NodeID            string
	NodeName          string
	Timezone          string
	DataDir           string
	TokscalePath      string
	CollectLimits     bool
	PollInterval      time.Duration
	LimitsInterval    time.Duration
	HeartbeatInterval time.Duration
	CommandTimeout    time.Duration
	Env               []string
	// The desktop Local reader syncs Antigravity when it shares this cache.
	LocalReaderActive bool
	OnResult          func(ok bool)
	// In service mode, only the offline graph runs in Session 0. A signed-in
	// desktop sends parsed limits, never credentials or a command to execute.
	HistoryHome   string
	DesktopLimits <-chan hubstore.Limits
}

// Collector runs tokscale periodically to build hubstore.NodeSnapshot records and passes them to a sink.
type Collector struct {
	cfg        Config
	executable string
	configDir  string
	sink       func(hubstore.NodeSnapshot) error
	logger     *slog.Logger
	now        func() time.Time
}

type burnSample struct {
	at     time.Time
	tokens int64
	cost   float64
}

// New constructs a Collector and resolves the tokscale executable path.
func New(cfg Config, sink func(hubstore.NodeSnapshot) error, logger *slog.Logger) (*Collector, error) {
	if err := hubstore.ValidateID(cfg.NodeID); err != nil {
		return nil, fmt.Errorf("invalid nodeId: %w", err)
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, errors.New("dataDir is required")
	}
	if sink == nil {
		return nil, errors.New("collector sink is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	exe, err := ResolveTokscale(cfg.TokscalePath)
	if err != nil {
		return nil, err
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	if cfg.LimitsInterval <= 0 {
		cfg.LimitsInterval = defaultLimitsInterval
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = min(cfg.PollInterval*4, defaultHeartbeatInterval)
		if cfg.HeartbeatInterval < cfg.PollInterval {
			cfg.HeartbeatInterval = cfg.PollInterval
		}
	}
	if cfg.CommandTimeout <= 0 {
		cfg.CommandTimeout = defaultCommandTimeout
	}
	if cfg.Timezone == "" {
		cfg.Timezone = detectTimezone()
	}
	return &Collector{
		cfg:        cfg,
		executable: exe,
		configDir:  filepath.Join(cfg.DataDir, "tokscale"),
		sink:       sink,
		logger:     logger,
		now:        func() time.Time { return time.Now().UTC() },
	}, nil
}

// Run collects usage on startup and periodically until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	reportResult := func(ok bool) {
		if ctx.Err() == nil && c.cfg.OnResult != nil {
			c.cfg.OnResult(ok)
		}
	}
	if err := os.MkdirAll(c.configDir, 0o700); err != nil {
		reportResult(false)
		c.logger.Warn("collector_config_dir_failed", "cause", err)
		return
	}
	if !c.cfg.LocalReaderActive && c.cfg.HistoryHome == "" {
		var wg sync.WaitGroup
		wg.Go(func() {
			// Exporting the entire IDE history can exceed the graph timeout.
			// Killing an export mid-write leaves tokscale's sync.lock behind.
			antigravity.Run(ctx, c.cfg.PollInterval, c.runTokscale, c.logger, nil)
		})
		defer wg.Wait()
	}

	var (
		lastDays          map[string]hubstore.DailyUsage
		lastLimits        *hubstore.Limits
		lastLimitsAt      *time.Time
		limitsDirty       bool
		publishedDays     map[string]hubstore.DailyUsage
		lastPublishedAt   time.Time
		lastPublishedBurn *hubstore.BurnRate
		samples           []burnSample
		cursorEnabled     = c.cfg.HistoryHome == ""
	)

	publish := func(reportGraph bool) {
		if lastDays == nil {
			return
		}
		now := c.now().UTC()
		burn := computeBurnRate(samples, now)
		days := changedDays(publishedDays, lastDays)
		burnChanged := lastPublishedBurn == nil ||
			lastPublishedBurn.TokensPerMin != burn.TokensPerMin ||
			lastPublishedBurn.CostUSDPerHour != burn.CostUSDPerHour
		// Skip idle publishes inside the heartbeat window so unchanged nodes avoid
		// redundant Hub writes and WebSocket fan-out while staying well inside OnlineWindow.
		if publishedDays != nil && len(days) == 0 && !limitsDirty && !burnChanged && now.Sub(lastPublishedAt) < c.cfg.HeartbeatInterval {
			if reportGraph {
				reportResult(true)
			}
			return
		}
		snap := hubstore.NodeSnapshot{
			SchemaVersion: hubstore.SchemaVersion,
			NodeID:        c.cfg.NodeID,
			NodeName:      c.cfg.NodeName,
			Timezone:      c.cfg.Timezone,
			UpdatedAt:     now,
			LastSeenAt:    now,
			Days:          days,
			BurnRate:      burn,
		}
		if limitsDirty {
			snap.LimitsUpdatedAt = lastLimitsAt
			snap.Limits = lastLimits
		}
		if err := c.sink(snap); err != nil {
			reportResult(false)
			c.logger.Warn("collector_publish_failed", "cause", err)
			return
		}
		publishedDays = lastDays
		lastPublishedAt = now
		lastPublishedBurn = burn
		limitsDirty = false
		if reportGraph {
			reportResult(true)
		}
	}

	readGraph := func() {
		if cursorEnabled {
			cursorEnabled = c.syncCursor(ctx)
		}
		args := []string{"graph", "--no-spinner"}
		if home := c.cfg.HistoryHome; home != "" {
			args = append([]string{"--offline", "--home", home}, args...)
		}
		raw, err := c.runCmd(ctx, args...)
		if err != nil {
			if ctx.Err() == nil {
				reportResult(false)
				c.logger.Warn("collector_graph_failed", "cause", err)
			}
			return
		}
		days, _, err := ParseGraph(raw)
		if err != nil {
			reportResult(false)
			c.logger.Warn("collector_graph_parse_failed", "cause", err)
			return
		}
		lastDays = days
		samples = recordBurnSample(samples, c.now().UTC(), days)
		publish(true)
	}

	applyLimits := func(limits hubstore.Limits) {
		if !c.cfg.CollectLimits {
			return
		}
		merged := mergeCollectorLimits(lastLimits, limits)
		now := c.now().UTC()
		lastLimits = &merged
		lastLimitsAt = &now
		limitsDirty = true
		publish(false)
	}

	// Initial collection on startup.
	readGraph()

	pollTicker := time.NewTicker(c.cfg.PollInterval)
	defer pollTicker.Stop()

	var limitsCh <-chan time.Time
	if c.cfg.CollectLimits && c.cfg.HistoryHome == "" {
		c.readLimits(ctx, applyLimits)
		limitsTicker := time.NewTicker(c.cfg.LimitsInterval)
		defer limitsTicker.Stop()
		limitsCh = limitsTicker.C
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-pollTicker.C:
			readGraph()
		case <-limitsCh:
			c.readLimits(ctx, applyLimits)
		case limits := <-c.cfg.DesktopLimits:
			applyLimits(limits)
		}
	}
}

func (c *Collector) syncCursor(ctx context.Context) bool {
	raw, err := c.runCmd(ctx, "cursor", "sync", "--json")
	if err != nil {
		return true
	}
	_, disabled, err := parseCursorSync(raw)
	if !disabled && err != nil {
		c.logger.Warn("collector_cursor_sync_warn", "cause", err)
	}
	return !disabled
}

func (c *Collector) readLimits(ctx context.Context, apply func(hubstore.Limits)) {
	raw, err := c.runCmd(ctx, "usage", "--json")
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Warn("collector_limits_failed", "cause", err)
		}
		return
	}
	limits, err := ParseLimits(raw)
	if err != nil {
		c.logger.Warn("collector_limits_parse_failed", "cause", err)
		return
	}
	apply(limits)
}

// RunDesktop runs only the operations that depend on the signed-in user's
// credentials or IDE. The service is the single reader of the usage graph.
func RunDesktop(ctx context.Context, executable, dir string, collectLimits bool, send func(hubstore.Limits), logger *slog.Logger) {
	c := &Collector{
		cfg: Config{CommandTimeout: defaultCommandTimeout}, executable: executable,
		configDir: filepath.Join(dir, "tokscale"), logger: logger,
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { antigravity.Run(ctx, defaultPollInterval, c.runTokscale, logger, nil) })
	if collectLimits {
		wg.Go(func() {
			tick := time.NewTicker(defaultLimitsInterval)
			defer tick.Stop()
			for {
				c.readLimits(ctx, send)
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
			}
		})
	}
	tick := time.NewTicker(defaultPollInterval)
	defer tick.Stop()
	for c.syncCursor(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Compare against the last successful publication. Omitted dates are retained
// by the Hub, and an empty update still renews lastSeenAt.
func changedDays(previous, current map[string]hubstore.DailyUsage) map[string]hubstore.DailyUsage {
	if previous == nil {
		return current
	}
	changes := make(map[string]hubstore.DailyUsage)
	for date, day := range current {
		old, ok := previous[date]
		if !ok || old.Tokens != day.Tokens || old.CostUSD != day.CostUSD ||
			!maps.Equal(old.Clients, day.Clients) || !maps.Equal(old.Models, day.Models) {
			changes[date] = day
		}
	}
	return changes
}

func (c *Collector) runCmd(ctx context.Context, args ...string) ([]byte, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CommandTimeout)
	defer cancel()
	return c.runTokscale(cmdCtx, args...)
}

func (c *Collector) runTokscale(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.executable, args...)
	baseEnv := c.cfg.Env
	if len(baseEnv) == 0 {
		baseEnv = os.Environ()
	}
	cmd.Env = append(append([]string(nil), baseEnv...), "TOKSCALE_CONFIG_DIR="+c.configDir)
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tokscale %v: %w", args, err)
	}
	return out, nil
}

func ResolveTokscale(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		if info, err := os.Stat(explicit); err != nil || info.IsDir() {
			if err == nil {
				err = os.ErrInvalid
			}
			return "", fmt.Errorf("tokscale executable not found at configured path: %w", err)
		}
		return explicit, nil
	}
	name := "tokscale"
	if runtime.GOOS == "windows" {
		name = "tokscale.exe"
	}
	if self, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(self), name)
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			return sibling, nil
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("tokscale executable (%s) not found beside binary or in PATH", name)
}

func detectTimezone() string {
	loc := time.Local.String()
	if loc != "" && loc != "Local" {
		return loc
	}
	if tz := os.Getenv("TZ"); tz != "" {
		return tz
	}
	return time.Now().Format("-07:00")
}

func recordBurnSample(samples []burnSample, now time.Time, days map[string]hubstore.DailyUsage) []burnSample {
	var totalTokens int64
	var totalCost float64
	for _, d := range days {
		totalTokens += d.Tokens.Input + d.Tokens.Output + d.Tokens.CacheRead + d.Tokens.CacheWrite + d.Tokens.Reasoning
		totalCost += d.CostUSD
	}
	samples = append(samples, burnSample{at: now, tokens: totalTokens, cost: totalCost})
	cutoff := now.Add(-burnRateWindow)
	keep := 0
	for keep < len(samples)-1 && samples[keep].at.Before(cutoff) {
		keep++
	}
	return samples[keep:]
}

func computeBurnRate(samples []burnSample, now time.Time) *hubstore.BurnRate {
	if len(samples) < 2 {
		return &hubstore.BurnRate{
			TokensPerMin:   0,
			CostUSDPerHour: 0,
			WindowMinutes:  int(burnRateWindow / time.Minute),
			ComputedAt:     now,
		}
	}
	oldest := samples[0]
	newest := samples[len(samples)-1]
	elapsedMin := newest.at.Sub(oldest.at).Minutes()
	if elapsedMin <= 0 {
		return &hubstore.BurnRate{
			TokensPerMin:   0,
			CostUSDPerHour: 0,
			WindowMinutes:  int(burnRateWindow / time.Minute),
			ComputedAt:     now,
		}
	}
	dt := newest.tokens - oldest.tokens
	if dt < 0 {
		dt = 0
	}
	dc := newest.cost - oldest.cost
	if dc < 0 {
		dc = 0
	}
	return &hubstore.BurnRate{
		TokensPerMin:   float64(dt) / elapsedMin,
		CostUSDPerHour: (dc / elapsedMin) * 60.0,
		WindowMinutes:  int(burnRateWindow / time.Minute),
		ComputedAt:     now,
	}
}

func mergeCollectorLimits(prev *hubstore.Limits, next hubstore.Limits) hubstore.Limits {
	if prev == nil {
		return next
	}
	key := func(p hubstore.ProviderLimit) string { return p.Provider + "\x00" + p.AccountLabel }
	have := make(map[string]bool, len(next.Providers))
	for _, p := range next.Providers {
		have[key(p)] = true
	}
	merged := hubstore.Limits{Providers: append([]hubstore.ProviderLimit(nil), next.Providers...)}
	for _, p := range prev.Providers {
		if !have[key(p)] {
			merged.Providers = append(merged.Providers, p)
		}
	}
	return merged
}
