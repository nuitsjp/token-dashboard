package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/antigravity"
	"token-monitor-turzx/internal/dirwatch"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/tokscale"
)

const (
	defaultPollInterval      = 30 * time.Second
	defaultMinGraphGap       = 10 * time.Second
	defaultLimitsInterval    = 2 * time.Minute
	defaultHeartbeatInterval = 2 * time.Minute
	defaultReconcileInterval = 30 * time.Minute
	defaultCommandTimeout    = 45 * time.Second
	defaultSettleDelay       = 2 * time.Second
	defaultCursorRetry       = 45 * time.Second
	maxCursorRetry           = 10 * time.Minute
	pricingRefreshInterval   = 6 * time.Hour
	workerIdleTimeout        = 45 * time.Second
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
	ReconcileInterval time.Duration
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

// Collector runs tokscale on log changes (and periodic reconciliation) to build
// hubstore.NodeSnapshot records and passes them to a sink.
type Collector struct {
	cfg        Config
	executable string
	configDir  string
	scanFile   string
	sink       func(hubstore.NodeSnapshot) error
	logger     *slog.Logger
	now        func() time.Time
}

type burnSample struct {
	at     time.Time
	tokens int64
	cost   float64
}

type collectorScan struct {
	Home        string              `json:"home,omitempty"`
	ClientPaths map[string][]string `json:"clientPaths"`
	Clients     []string            `json:"clients"`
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
	if cfg.ReconcileInterval <= 0 {
		if cfg.PollInterval < 2*time.Second {
			cfg.ReconcileInterval = max(cfg.PollInterval*10, 5*time.Second)
		} else {
			cfg.ReconcileInterval = defaultReconcileInterval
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
		scanFile:   filepath.Join(cfg.DataDir, "collector-scan.json"),
		sink:       sink,
		logger:     logger,
		now:        func() time.Time { return time.Now().UTC() },
	}, nil
}

// Run collects usage on startup and updates incrementally on log changes until ctx is canceled.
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

	worker := tokscale.NewWorker(c.executable, c.configDir, c.cfg.Env, workerIdleTimeout)
	defer worker.Close()

	var (
		dirtyMu      sync.Mutex
		dirtyClients = make(map[string]bool)
		dirtyFull    bool
		dirtyNotify  = make(chan struct{}, 1)
	)
	markDirty := func(clients ...string) {
		dirtyMu.Lock()
		if len(clients) == 0 {
			dirtyFull = true
		} else {
			for _, cl := range clients {
				dirtyClients[cl] = true
			}
		}
		dirtyMu.Unlock()
		select {
		case dirtyNotify <- struct{}{}:
		default:
		}
	}
	takeDirty := func() (clients []string, full bool) {
		dirtyMu.Lock()
		defer dirtyMu.Unlock()
		full = dirtyFull
		dirtyFull = false
		if len(dirtyClients) > 0 {
			clients = make([]string, 0, len(dirtyClients))
			for cl := range dirtyClients {
				clients = append(clients, cl)
			}
			slices.Sort(clients)
			clear(dirtyClients)
		}
		return clients, full
	}

	var bgWG sync.WaitGroup
	defer bgWG.Wait()

	if !c.cfg.LocalReaderActive && c.cfg.HistoryHome == "" {
		agInterval := max(c.cfg.PollInterval*2, 60*time.Second)
		if c.cfg.PollInterval < 2*time.Second {
			agInterval = c.cfg.PollInterval
		}
		agChanged := make(chan struct{}, 1)
		bgWG.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-agChanged:
					markDirty("antigravity")
				}
			}
		})
		bgWG.Go(func() {
			runAG := func(callCtx context.Context, args ...string) ([]byte, error) {
				if len(args) >= 2 && args[0] == "antigravity" && args[1] == "status" {
					out, err := worker.AntigravityStatus(callCtx)
					if err == nil || !errors.Is(err, tokscale.ErrUnsupported) {
						return out, err
					}
				}
				return c.runTokscale(callCtx, args...)
			}
			// Exporting the entire IDE history can exceed the graph timeout.
			// Killing an export mid-write leaves tokscale's sync.lock behind.
			antigravity.Run(ctx, agInterval, runAG, c.logger, agChanged)
		})
	}

	var (
		watchCancel  context.CancelFunc
		watchWG      sync.WaitGroup
		watchedCount int
		knownClients = make(map[string]bool)
		clientPaths  = make(map[string][]string)
	)
	stopWatchers := func() {
		if watchCancel != nil {
			watchCancel()
			watchWG.Wait()
			watchCancel = nil
		}
		watchedCount = 0
	}
	defer stopWatchers()

	startWatchers := func(pathsByClient map[string][]string) {
		stopWatchers()
		if len(pathsByClient) == 0 {
			return
		}
		dirToClients := make(map[string][]string)
		for cl, dirs := range pathsByClient {
			for _, dir := range dirs {
				if dir == "" {
					continue
				}
				clean := filepath.Clean(dir)
				if !slices.Contains(dirToClients[clean], cl) {
					dirToClients[clean] = append(dirToClients[clean], cl)
				}
			}
		}
		if len(dirToClients) == 0 {
			return
		}
		wCtx, cancel := context.WithCancel(ctx)
		watchCancel = cancel
		for dir, cls := range dirToClients {
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				continue
			}
			watchedCount++
			watchDir := dir
			watchClients := append([]string(nil), cls...)
			watchWG.Go(func() {
				if err := dirwatch.Watch(wCtx, watchDir, func() {
					markDirty(watchClients...)
				}); err != nil && wCtx.Err() == nil {
					c.logger.Warn("collector_watch_stopped", "path", watchDir, "cause", err)
				}
			})
		}
	}

	discoverWatchPaths := func() map[string][]string {
		if c.cfg.HistoryHome != "" {
			return nil
		}
		raw, err := c.runCmdEnv(ctx, []string{"TOKEN_DASHBOARD_PATHS_ONLY=1"}, "clients", "--json")
		if err != nil {
			return nil
		}
		parsed, err := ParseClientWatchPaths(raw)
		if err != nil {
			return nil
		}
		return parsed
	}

	// Restore cached watch locations or discover once without scanning sessions.
	if saved, err := loadCollectorScan(c.scanFile); err == nil && saved.Home == c.cfg.HistoryHome && len(saved.ClientPaths) > 0 {
		clientPaths = saved.ClientPaths
		for _, cl := range saved.Clients {
			knownClients[cl] = true
		}
		startWatchers(clientPaths)
	} else {
		if discovered := discoverWatchPaths(); len(discovered) > 0 {
			clientPaths = discovered
			startWatchers(clientPaths)
		}
	}

	var (
		lastDays          map[string]hubstore.DailyUsage
		byClient          map[string]map[string]hubstore.DailyUsage
		lastLimits        *hubstore.Limits
		lastLimitsAt      *time.Time
		limitsDirty       bool
		publishedDays     map[string]hubstore.DailyUsage
		lastPublishedAt   time.Time
		lastPublishedBurn *hubstore.BurnRate
		samples           []burnSample
		lastFullLocalDate string
		lastPricingSync   time.Time
		lastGraphAt       time.Time
	)

	if c.pricingCacheFresh() {
		lastPricingSync = c.now().UTC()
	}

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

	updateScanClients := func(found []string) {
		if len(found) == 0 {
			return
		}
		added := false
		for _, cl := range found {
			if !knownClients[cl] {
				knownClients[cl] = true
				added = true
			}
		}
		if !added {
			return
		}
		if discovered := discoverWatchPaths(); len(discovered) > 0 {
			clientPaths = discovered
			startWatchers(clientPaths)
		}
		allKnown := make([]string, 0, len(knownClients))
		for cl := range knownClients {
			allKnown = append(allKnown, cl)
		}
		slices.Sort(allKnown)
		_ = saveCollectorScan(c.scanFile, collectorScan{
			Home:        c.cfg.HistoryHome,
			ClientPaths: clientPaths,
			Clients:     allKnown,
		})
	}

	readGraphFull := func() {
		now := c.now().UTC()
		needOnlinePricing := c.cfg.HistoryHome == "" && (lastPricingSync.IsZero() || now.Sub(lastPricingSync) >= pricingRefreshInterval)
		var raw []byte
		var err error
		if c.cfg.HistoryHome != "" {
			raw, err = c.runCmdEnv(ctx, []string{"TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1"}, "--offline", "--home", c.cfg.HistoryHome, "graph", "--no-spinner")
		} else if !needOnlinePricing {
			cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CommandTimeout)
			raw, err = worker.Graph(cmdCtx, tokscale.GraphRequest{})
			cancel()
			if errors.Is(err, tokscale.ErrUnsupported) {
				raw, err = c.runCmdEnv(ctx, []string{"TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1"}, "--offline", "graph", "--no-spinner")
			}
		} else {
			raw, err = c.runCmdEnv(ctx, []string{"TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1"}, "graph", "--no-spinner")
			if err == nil {
				lastPricingSync = now
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				reportResult(false)
				c.logger.Warn("collector_graph_failed", "cause", err)
			}
			return
		}
		days, parsedByClient, clients, err := ParseGraphByClient(raw)
		if err != nil {
			reportResult(false)
			c.logger.Warn("collector_graph_parse_failed", "cause", err)
			return
		}
		lastDays = days
		byClient = parsedByClient
		lastFullLocalDate = time.Now().Format(time.DateOnly)
		lastGraphAt = c.now().UTC()
		samples = recordBurnSample(samples, lastGraphAt, days)
		updateScanClients(clients)
		publish(true)
	}

	readGraphIncremental := func(targetClients []string) {
		nowLocal := time.Now()
		todayStr := nowLocal.Format(time.DateOnly)
		if c.cfg.HistoryHome != "" || lastDays == nil || byClient == nil || len(targetClients) == 0 || lastFullLocalDate != todayStr {
			readGraphFull()
			return
		}
		yesterday := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()-1, 0, 0, 0, 0, nowLocal.Location())
		sinceDate := yesterday.Format(time.DateOnly)
		sinceUnix := yesterday.Unix()

		cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CommandTimeout)
		raw, err := worker.Graph(cmdCtx, tokscale.GraphRequest{
			Clients:          targetClients,
			Since:            sinceDate,
			Home:             c.cfg.HistoryHome,
			IncrementalSince: sinceUnix,
		})
		cancel()
		if errors.Is(err, tokscale.ErrUnsupported) {
			args := []string{"--offline"}
			if c.cfg.HistoryHome != "" {
				args = append(args, "--home", c.cfg.HistoryHome)
			}
			args = append(args, "graph", "--no-spinner", "--since", sinceDate, "-c", strings.Join(targetClients, ","))
			extraEnv := []string{
				"TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1",
				"TOKEN_DASHBOARD_INCREMENTAL_SINCE=" + strconv.FormatInt(sinceUnix, 10),
			}
			raw, err = c.runCmdEnv(ctx, extraEnv, args...)
		}
		if err != nil {
			if ctx.Err() == nil {
				reportResult(false)
				c.logger.Warn("collector_graph_failed", "cause", err)
			}
			return
		}
		_, partialByClient, _, err := ParseGraphByClient(raw)
		if err != nil {
			reportResult(false)
			c.logger.Warn("collector_graph_parse_failed", "cause", err)
			return
		}
		// Replace [sinceDate..] entries for only the rescanned clients; older dates
		// and untouched clients stay intact in memory and HubStore.
		for _, cl := range targetClients {
			existing := byClient[cl]
			if existing == nil {
				existing = make(map[string]hubstore.DailyUsage)
				byClient[cl] = existing
			}
			for date := range existing {
				if date >= sinceDate {
					delete(existing, date)
				}
			}
			for date, day := range partialByClient[cl] {
				if date >= sinceDate {
					existing[date] = day
				}
			}
		}
		lastDays = MergeClientDays(byClient)
		lastGraphAt = c.now().UTC()
		samples = recordBurnSample(samples, lastGraphAt, lastDays)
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

	// Cursor sync runs with exponential backoff so persistent API errors never
	// spam subprocesses or logs every 30 seconds.
	var (
		cursorEnabled   = c.cfg.HistoryHome == ""
		cursorDelay     = defaultCursorRetry
		cursorLastError string
		cursorTimer     *time.Timer
		cursorCh        <-chan time.Time
	)
	if c.cfg.PollInterval < 2*time.Second {
		cursorDelay = c.cfg.PollInterval
	}
	scheduleCursor := func(d time.Duration) {
		if cursorTimer == nil {
			cursorTimer = time.NewTimer(d)
			cursorCh = cursorTimer.C
		} else {
			cursorTimer.Reset(d)
		}
	}
	runCursorSync := func() {
		if !cursorEnabled {
			return
		}
		synced, disabled, cause := c.syncCursor(ctx)
		if disabled {
			cursorEnabled = false
			cursorCh = nil
			return
		}
		if synced {
			cursorLastError = ""
			cursorDelay = defaultCursorRetry
			if c.cfg.PollInterval < 2*time.Second {
				cursorDelay = c.cfg.PollInterval
			}
			markDirty("cursor")
			scheduleCursor(cursorDelay)
			return
		}
		if cause != nil {
			msg := cause.Error()
			if msg != cursorLastError {
				cursorLastError = msg
				c.logger.Warn("collector_cursor_sync_warn", "cause", cause, "retry", cursorDelay)
			}
		}
		scheduleCursor(cursorDelay)
		cursorDelay = min(cursorDelay*2, maxCursorRetry)
	}
	defer func() {
		if cursorTimer != nil {
			cursorTimer.Stop()
		}
	}()

	// Initial collection on startup.
	if cursorEnabled {
		runCursorSync()
		// Consume any dirty marker from startup cursor sync since readGraphFull runs immediately.
		_, _ = takeDirty()
	}
	readGraphFull()

	var (
		limitsTimer *time.Timer
		limitsCh    <-chan time.Time
	)
	if c.cfg.CollectLimits && c.cfg.HistoryHome == "" {
		c.readLimits(ctx, applyLimits)
		limitsTimer = time.NewTimer(c.cfg.LimitsInterval)
		limitsCh = limitsTimer.C
		defer limitsTimer.Stop()
	}

	settleDelay := defaultSettleDelay
	minGraphGap := min(defaultMinGraphGap, c.cfg.PollInterval)
	if c.cfg.PollInterval < 2*time.Second {
		settleDelay = min(150*time.Millisecond, c.cfg.PollInterval)
	}

	var (
		settleCh    <-chan time.Time
		graphReady  <-chan time.Time
		graphWanted bool
	)

	// When no directory watcher is active (e.g., fake test binaries or absent log dirs),
	// fall back to periodic PollInterval collection.
	var pollCh <-chan time.Time
	if watchedCount == 0 {
		pollTicker := time.NewTicker(c.cfg.PollInterval)
		defer pollTicker.Stop()
		pollCh = pollTicker.C
	}

	heartbeatTicker := time.NewTicker(c.cfg.HeartbeatInterval)
	defer heartbeatTicker.Stop()

	reconcileTicker := time.NewTicker(c.cfg.ReconcileInterval)
	defer reconcileTicker.Stop()

	midnight := time.NewTimer(untilLocalMidnight(time.Now()))
	defer midnight.Stop()

	dispatchGraph := func() {
		if !graphWanted {
			return
		}
		if wait := minGraphGap - c.now().UTC().Sub(lastGraphAt); wait > 0 && !lastGraphAt.IsZero() {
			if graphReady == nil {
				graphReady = time.After(wait)
			}
			return
		}
		graphWanted = false
		clients, full := takeDirty()
		if full || len(clients) == 0 {
			readGraphFull()
		} else {
			readGraphIncremental(clients)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-dirtyNotify:
			if settleCh == nil {
				settleCh = time.After(settleDelay)
			}
		case <-settleCh:
			settleCh = nil
			graphWanted = true
			dispatchGraph()
		case <-graphReady:
			graphReady = nil
			dispatchGraph()
		case <-pollCh:
			readGraphFull()
		case <-heartbeatTicker.C:
			if lastDays != nil {
				// Refresh burn-rate decay and emit a lightweight empty-Days heartbeat
				// without spawning tokscale while idle.
				samples = recordBurnSample(samples, c.now().UTC(), lastDays)
				publish(true)
			}
		case <-reconcileTicker.C:
			readGraphFull()
		case <-midnight.C:
			midnight.Reset(untilLocalMidnight(time.Now()))
			readGraphFull()
		case <-cursorCh:
			runCursorSync()
		case <-limitsCh:
			c.readLimits(ctx, applyLimits)
			limitsTimer.Reset(c.cfg.LimitsInterval)
		case limits := <-c.cfg.DesktopLimits:
			applyLimits(limits)
		}
	}
}

func (c *Collector) pricingCacheFresh() bool {
	path := filepath.Join(c.configDir, "cache", "pricing-litellm.json")
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return c.now().UTC().Sub(info.ModTime().UTC()) < pricingRefreshInterval
}

func (c *Collector) syncCursor(ctx context.Context) (synced bool, disabled bool, cause error) {
	raw, err := c.runCmd(ctx, "cursor", "sync", "--json")
	if err != nil {
		return false, false, err
	}
	return parseCursorSync(raw)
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
		now: func() time.Time { return time.Now().UTC() },
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { antigravity.Run(ctx, 60*time.Second, c.runTokscale, logger, nil) })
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
	delay := defaultCursorRetry
	lastErr := ""
	for {
		synced, disabled, cause := c.syncCursor(ctx)
		if disabled {
			return
		}
		if synced {
			delay = defaultCursorRetry
			lastErr = ""
		} else {
			if cause != nil && cause.Error() != lastErr {
				lastErr = cause.Error()
				logger.Warn("collector_cursor_sync_warn", "cause", cause, "retry", delay)
			}
			delay = min(delay*2, maxCursorRetry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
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
	return c.runCmdEnv(ctx, nil, args...)
}

func (c *Collector) runCmdEnv(ctx context.Context, extraEnv []string, args ...string) ([]byte, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, c.cfg.CommandTimeout)
	defer cancel()
	return c.runTokscaleEnv(cmdCtx, extraEnv, args...)
}

func (c *Collector) runTokscale(ctx context.Context, args ...string) ([]byte, error) {
	return c.runTokscaleEnv(ctx, nil, args...)
}

func (c *Collector) runTokscaleEnv(ctx context.Context, extraEnv []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.executable, args...)
	baseEnv := c.cfg.Env
	if len(baseEnv) == 0 {
		baseEnv = os.Environ()
	}
	env := append(append([]string(nil), baseEnv...), "TOKSCALE_CONFIG_DIR="+c.configDir)
	env = append(env, extraEnv...)
	if !envHasKey(env, "RAYON_NUM_THREADS") && runtime.GOMAXPROCS(0) > 2 {
		env = append(env, "RAYON_NUM_THREADS=2")
	}
	cmd.Env = env
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tokscale %v: %w", args, err)
	}
	return out, nil
}

func envHasKey(env []string, key string) bool {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

func loadCollectorScan(path string) (collectorScan, error) {
	var s collectorScan
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	return s, err
}

func saveCollectorScan(path string, s collectorScan) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func untilLocalMidnight(now time.Time) time.Duration {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 1, 0, now.Location()).Sub(now)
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
