// Package localusage reads local token usage from tokscale.
package localusage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"token-monitor-turzx/internal/antigravity"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/tokscale"
	"token-monitor-turzx/internal/usage"
)

// Intervals are the waits of the reader. Tests shorten them so as not to wait for real time.
type Intervals struct {
	// Settle gathers the changes that follow the first one into one update.
	Settle time.Duration
	// Graph is the least time between the starts of two graph runs.
	Graph time.Duration
	// Poll is the Cursor and Antigravity sync interval and the graph retry delay.
	Poll time.Duration
	// Limits is the period of usage limits, and the least time between two reads of them. The
	// providers rate-limit these reads, so changes of the logs do not read them.
	Limits time.Duration
	// MaxSyncDelay caps the growing wait after Cursor sync failures.
	MaxSyncDelay time.Duration
}

// DefaultIntervals are the intervals of the app.
var DefaultIntervals = Intervals{Settle: 2 * time.Second, Graph: 10 * time.Second, Poll: 45 * time.Second, Limits: 2 * time.Minute, MaxSyncDelay: 10 * time.Minute}

// Reader keeps the state current with usage from a local tokscale executable.
type Reader struct {
	executable string
	configDir  string
	scanFile   string
	intervals  Intervals
	state      *usage.State
	logger     *slog.Logger
}

// New creates a local tokscale reader. configDir holds the tokscale settings and caches,
// and scanFile the scan locations to watch.
func New(executable, configDir, scanFile string, intervals Intervals, state *usage.State, logger *slog.Logger) *Reader {
	return &Reader{executable: executable, configDir: configDir, scanFile: scanFile, intervals: intervals, state: state, logger: logger}
}

type job int

const (
	graphJob job = iota
	usageJob
	syncJob
	scanJob
	todayJob
)

type result struct {
	job         job
	started     time.Time
	periods     usage.Periods
	days        map[string]hubstore.DailyUsage
	byClient    map[string]map[string]hubstore.DailyUsage
	incremental bool
	sinceDate   string
	targets     []string
	clients     []string
	limits      usage.Limits
	cursor      cursorOutcome
	paths       []string
	clientPaths map[string][]string
	err         error
}

// afterScan is what the next successful graph does with its clients after `clients --json`.
type afterScan int

const (
	scanDone afterScan = iota
	// scanSave saves the new paths with the graph's clients.
	scanSave
	// scanAdopt takes the graph's clients as known without saving, after a failed scan,
	// so that the same tools do not start another scan.
	scanAdopt
)

// loop is the state of one Run. Only the Run goroutine touches it.
type loop struct {
	r       *Reader
	ctx     context.Context
	wg      sync.WaitGroup
	results chan result
	worker  *tokscale.Worker

	periods       *usage.Periods
	details       *usage.Details
	byClient      map[string]map[string]hubstore.DailyUsage
	lastFullDate  string
	limits        *usage.Limits
	published     *usage.Stats
	preview       usage.Periods
	pending       string

	changed      chan struct{}
	dirtyMu      sync.Mutex
	dirtyClients map[string]bool
	dirtyFull    bool
	stopWatch    context.CancelFunc
	paths        []string
	clientPaths  map[string][]string
	known        map[string]bool
	afterScan    afterScan

	// The full graph waits for watch paths. Cursor refreshes independently.
	busy        bool
	scanWanted  bool
	graphWanted bool
	lastGraph   time.Time
	graphReady  <-chan time.Time

	usageRunning bool
	usageWanted  bool
	usageTick    <-chan time.Time

	syncDelay time.Duration
	syncTick  <-chan time.Time
}

// Run watches local logs, syncs Cursor and Antigravity and reads usage until ctx is canceled.
// It returns after every watcher and tokscale process has stopped.
func (r *Reader) Run(ctx context.Context) {
	started := time.Now()
	startup := [...]string{graphJob: "graph", usageJob: "usage", syncJob: "cursor", scanJob: "clients", todayJob: "today"}
	ctx, cancel := context.WithCancel(ctx)
	idle := 45 * time.Second
	if r.intervals.Graph <= time.Second {
		idle = 2 * time.Second
	}
	worker := tokscale.NewWorker(r.executable, r.configDir, nil, idle)
	l := &loop{
		r: r, ctx: ctx, results: make(chan result), worker: worker,
		syncDelay: r.intervals.Poll, changed: make(chan struct{}, 1),
		dirtyClients: make(map[string]bool),
	}
	defer worker.Close()
	defer l.wg.Wait()
	defer cancel()
	if err := os.MkdirAll(r.configDir, 0o700); err != nil {
		r.state.ReadResult(false)
		r.logger.Warn("local_usage_unavailable", "cause", err)
		return
	}

	// The saved scan locations spare the costly `clients --json` at each start.
	if saved, err := loadScan(r.scanFile); err == nil {
		l.known = set(saved.Clients)
		l.watch(saved.Paths, saved.ClientPaths)
	} else {
		if !errors.Is(err, fs.ErrNotExist) {
			r.logger.Warn("local_usage_scan_unreadable", "cause", err)
		}
		l.scanWanted = true
	}

	agChanged := make(chan struct{}, 1)
	l.wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-agChanged:
				l.markDirty("antigravity")
			}
		}
	})
	l.wg.Go(func() {
		runAG := func(callCtx context.Context, args ...string) ([]byte, error) {
			if len(args) >= 2 && args[0] == "antigravity" && args[1] == "status" {
				if out, err := worker.AntigravityStatus(callCtx); err == nil || !errors.Is(err, tokscale.ErrUnsupported) {
					return out, err
				}
			}
			return r.run(callCtx, args...)
		}
		antigravity.Run(ctx, r.intervals.Poll, runAG, r.logger, agChanged)
	})

	if l.scanWanted {
		l.pending = "discovering"
	}
	cachePath := filepath.Join(filepath.Dir(r.scanFile), "dashboard-summary.json")
	if cached, ok := readSummary(cachePath, started); ok {
		l.preview, l.pending = cached, "cached"
	} else {
		l.start(func(ctx context.Context) result {
			periods, _, _, err := r.readGraph(ctx, "--offline", "graph", "--today", "--no-spinner")
			return result{job: todayJob, periods: periods, err: err}
		})
	}
	l.publish()
	l.graphWanted = true
	l.syncCursor()
	l.requestUsage()
	l.dispatch()
	var settle, graphRetry <-chan time.Time
	midnight := time.After(untilMidnight(time.Now()))
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.changed:
			if settle == nil {
				settle = time.After(r.intervals.Settle)
			}
		case <-settle:
			settle = nil
			l.graphWanted = true
		case <-l.graphReady:
			l.graphReady = nil
		case <-graphRetry:
			graphRetry = nil
			l.graphWanted = true
		case <-midnight:
			if l.periods == nil {
				l.preview = usage.Periods{}
				l.pending = ""
				l.publish()
			}
			midnight = time.After(untilMidnight(time.Now()))
			l.recordDirty()
			l.graphWanted = true
		case <-l.usageTick:
			l.requestUsage()
		case <-l.syncTick:
			l.syncTick = nil
			l.syncCursor()
		case res := <-l.results:
			if l.published == nil && startup[res.job] != "" {
				r.logger.Info("local_startup_step", "command", startup[res.job], "elapsed_ms", time.Since(started).Milliseconds())
				startup[res.job] = ""
			}
			switch res.job {
			case todayJob:
				if l.periods == nil && res.err == nil && res.periods.Today.TotalTokens > 0 {
					l.preview.Today.TotalTokens = res.periods.Today.TotalTokens
					l.pending = "today"
					l.publish()
				}
			case graphJob:
				l.busy = false
				if !res.started.IsZero() {
					l.lastGraph = res.started
				}
				if res.err != nil {
					r.state.ReadResult(false)
					r.logger.Warn("local_usage_graph_failed", "cause", res.err)
					l.recordDirty()
					graphRetry = time.After(r.intervals.Poll)
				} else {
					var periods usage.Periods
					var days map[string]hubstore.DailyUsage
					if res.incremental && l.byClient != nil {
						for _, cl := range res.targets {
							existing := l.byClient[cl]
							if existing == nil {
								existing = make(map[string]hubstore.DailyUsage)
								l.byClient[cl] = existing
							}
							for date := range existing {
								if date >= res.sinceDate {
									delete(existing, date)
								}
							}
							for date, day := range res.byClient[cl] {
								if date >= res.sinceDate {
									existing[date] = day
								}
							}
						}
						days = mergeClientDays(l.byClient)
						periods = periodsFromDays(days, time.Now())
					} else {
						periods = res.periods
						days = res.days
						l.byClient = res.byClient
						l.lastFullDate = time.Now().Format(time.DateOnly)
					}
					if l.periods == nil || !reflect.DeepEqual(*l.periods, periods) {
						if err := saveSummary(cachePath, periods, time.Now()); err != nil {
							r.logger.Warn("dashboard_summary_save_failed", "cause", err)
						}
					}
					l.periods = &periods
					l.details = localDetails(days)
					if l.limits != nil {
						r.state.ReadResult(true)
					}
					l.publish()
					if !res.incremental {
						l.checkClients(res.clients)
					}
				}
			case usageJob:
				l.usageRunning = false
				if res.err != nil {
					if l.limits == nil {
						r.state.ReadResult(false)
					}
					r.logger.Warn("local_usage_limits_failed", "cause", res.err)
				} else {
					if l.limits == nil && l.periods != nil {
						r.state.ReadResult(true)
					}
					merged := mergeLimits(l.limits, res.limits)
					l.limits = &merged
					l.publish()
				}
				if l.usageWanted {
					l.usageWanted = false
					l.requestUsage()
				}
			case syncJob:
				l.handleSync(res)
			case scanJob:
				if l.pending == "discovering" {
					l.pending = ""
					l.publish()
				}
				l.busy = false
				if res.err != nil {
					r.logger.Warn("local_usage_scan_failed", "cause", res.err)
					l.afterScan = scanAdopt
				} else {
					l.watch(res.paths, res.clientPaths)
					l.afterScan = scanSave
				}
				l.recordDirty()
				l.graphWanted = true
			}
		}
		l.dispatch()
	}
}

// mergeLimits adds to next the providers that the previous read had and next lacks, so that a
// provider whose limits were skipped, for example by its rate limit, stays on the display with its
// last values.
func mergeLimits(previous *usage.Limits, next usage.Limits) usage.Limits {
	if previous == nil {
		return next
	}
	key := func(p usage.Provider) string { return p.Provider + "\x00" + p.AccountLabel }
	have := map[string]bool{}
	for _, p := range next.Providers {
		have[key(p)] = true
	}
	merged := usage.Limits{Providers: append([]usage.Provider(nil), next.Providers...)}
	for _, p := range previous.Providers {
		if !have[key(p)] {
			merged.Providers = append(merged.Providers, p)
		}
	}
	return merged
}

// requestUsage starts reading usage limits, or queues one read while another runs.
// The next periodic read counts from this start.
func (l *loop) requestUsage() {
	if l.usageRunning {
		l.usageWanted = true
		return
	}
	l.usageRunning = true
	l.usageTick = time.After(l.r.intervals.Limits)
	l.start(func(ctx context.Context) result {
		limits, err := l.r.readLimits(ctx)
		return result{job: usageJob, limits: limits, err: err}
	})
}

func (l *loop) syncCursor() {
	l.start(func(ctx context.Context) result {
		outcome, err := l.r.syncCursor(ctx)
		return result{job: syncJob, cursor: outcome, err: err}
	})
}

func (l *loop) dispatch() {
	if l.busy {
		return
	}
	if l.scanWanted {
		l.scanWanted, l.busy = false, true
		l.start(func(ctx context.Context) result {
			paths, clientPaths, err := l.r.watchPaths(ctx)
			return result{job: scanJob, paths: paths, clientPaths: clientPaths, err: err}
		})
		return
	}
	if !l.graphWanted {
		return
	}
	if wait := l.r.intervals.Graph - time.Since(l.lastGraph); wait > 0 {
		if l.graphReady == nil {
			l.graphReady = time.After(wait)
		}
		return
	}
	l.graphWanted, l.busy = false, true
	l.lastGraph = time.Now()
	targets, full := l.takeDirty()
	nowLocal := time.Now()
	todayStr := nowLocal.Format(time.DateOnly)
	canIncremental := !full && len(targets) > 0 && l.byClient != nil && l.lastFullDate == todayStr
	l.start(func(ctx context.Context) result {
		started := time.Now()
		if canIncremental {
			yesterday := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()-1, 0, 0, 0, 0, nowLocal.Location())
			sinceDate := yesterday.Format(time.DateOnly)
			raw, err := l.worker.Graph(ctx, tokscale.GraphRequest{
				Clients:          targets,
				Since:            sinceDate,
				IncrementalSince: yesterday.Unix(),
			})
			if err == nil {
				_, partialByClient, clients, parseErr := parseGraphByClientBytes(raw)
				return result{
					job: graphJob, started: started, byClient: partialByClient, incremental: true,
					sinceDate: sinceDate, targets: targets, clients: clients, err: parseErr,
				}
			}
			if !errors.Is(err, tokscale.ErrUnsupported) {
				return result{job: graphJob, started: started, err: err}
			}
		}
		if raw, err := l.worker.Graph(ctx, tokscale.GraphRequest{}); err == nil {
			days, byClient, clients, parseErr := parseGraphByClientBytes(raw)
			if parseErr != nil {
				return result{job: graphJob, started: started, err: parseErr}
			}
			return result{job: graphJob, started: started, periods: periodsFromDays(days, time.Now()), days: days, byClient: byClient, clients: clients}
		} else if !errors.Is(err, tokscale.ErrUnsupported) {
			return result{job: graphJob, started: started, err: err}
		}
		started = time.Now()
		periods, days, clients, err := l.r.readPeriods(ctx)
		return result{job: graphJob, started: started, periods: periods, days: days, clients: clients, err: err}
	})
}

func (l *loop) recordDirty(clients ...string) {
	l.dirtyMu.Lock()
	if len(clients) == 0 {
		l.dirtyFull = true
	} else {
		for _, cl := range clients {
			l.dirtyClients[cl] = true
		}
	}
	l.dirtyMu.Unlock()
}

func (l *loop) markDirty(clients ...string) {
	l.recordDirty(clients...)
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

func (l *loop) takeDirty() (clients []string, full bool) {
	l.dirtyMu.Lock()
	defer l.dirtyMu.Unlock()
	full = l.dirtyFull
	l.dirtyFull = false
	if len(l.dirtyClients) > 0 {
		clients = make([]string, 0, len(l.dirtyClients))
		for cl := range l.dirtyClients {
			clients = append(clients, cl)
		}
		slices.Sort(clients)
		clear(l.dirtyClients)
	}
	return clients, full
}

// checkClients saves or adopts the clients of the graph that follows a scan. Otherwise a
// tool that is not known means a new tool, whose scan locations a new scan finds.
func (l *loop) checkClients(clients []string) {
	switch l.afterScan {
	case scanSave:
		if err := saveScan(l.r.scanFile, scan{Paths: l.paths, ClientPaths: l.clientPaths, Clients: clients}); err != nil {
			l.r.logger.Warn("local_usage_scan_save_failed", "cause", err)
		}
		fallthrough
	case scanAdopt:
		l.known, l.afterScan = set(clients), scanDone
		return
	}
	for _, client := range clients {
		if !l.known[client] {
			l.r.logger.Info("local_usage_new_client", "client", client)
			l.scanWanted = true
			return
		}
	}
}

// watch replaces the watched scan locations with paths.
func (l *loop) watch(paths []string, clientPaths map[string][]string) {
	if l.stopWatch != nil {
		l.stopWatch()
	}
	ctx, stop := context.WithCancel(l.ctx)
	l.stopWatch, l.paths, l.clientPaths = stop, paths, clientPaths
	pathClients := map[string][]string{}
	for cl, dirs := range clientPaths {
		for _, d := range dirs {
			if !slices.Contains(pathClients[d], cl) {
				pathClients[d] = append(pathClients[d], cl)
			}
		}
	}
	for _, path := range paths {
		watchPath := path
		watchClients := append([]string(nil), pathClients[path]...)
		l.wg.Go(func() {
			if err := watch(ctx, watchPath, func() {
				l.markDirty(watchClients...)
			}); err != nil && ctx.Err() == nil {
				l.r.logger.Warn("local_usage_watch_stopped", "path", watchPath, "cause", err)
			}
		})
	}
}

func set(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

func (l *loop) handleSync(res result) {
	logger := l.r.logger
	switch res.cursor {
	case cursorSynced:
		if res.err != nil {
			logger.Warn("cursor_sync_partial", "cause", res.err)
		}
		l.syncDelay = l.r.intervals.Poll
		l.syncTick = time.After(l.r.intervals.Poll)
		l.recordDirty("cursor")
		l.graphWanted = true
	case cursorUnused:
		// Cursor is not signed in. A restart checks again.
		logger.Info("cursor_sync_disabled", "cause", res.err)
	case cursorExpired:
		logger.Warn("cursor_sync_disabled", "cause", res.err)
	case cursorFailed:
		logger.Warn("cursor_sync_failed", "cause", res.err, "retry", l.syncDelay)
		l.syncTick = time.After(l.syncDelay)
		l.syncDelay = min(2*l.syncDelay, l.r.intervals.MaxSyncDelay)
	}
}

func localDetails(days map[string]hubstore.DailyUsage) *usage.Details {
	if days == nil {
		return nil
	}
	now := time.Now()
	host, _ := os.Hostname()
	if host == "" {
		host = "local"
	}
	built := usage.BuildStatsFromHub("", []hubstore.NodeSnapshot{{
		SchemaVersion: hubstore.SchemaVersion,
		NodeID:        "local",
		NodeName:      host,
		UpdatedAt:     now.UTC(),
		LastSeenAt:    now.UTC(),
		Days:          days,
	}}, hubstore.Limits{}, now)
	return built.Details
}

// Only the dashboard can show a previous reading while live data is pending.
type summary struct {
	Date    string
	Periods *usage.Periods
}

func saveSummary(path string, periods usage.Periods, now time.Time) error {
	periods.Today.ClientBreakdown = nil
	periods.Month.ClientBreakdown = nil
	periods.AllTime.ClientBreakdown = nil
	return saveJSON(path, summary{Date: now.Format(time.DateOnly), Periods: &periods})
}

func readSummary(path string, now time.Time) (usage.Periods, bool) {
	var s summary
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &s) != nil || s.Periods == nil || s.Date != now.Format(time.DateOnly) {
		return usage.Periods{}, false
	}
	return *s.Periods, true
}

func (l *loop) publish() {
	if l.periods == nil {
		stats := &usage.Stats{Periods: l.preview}
		if l.limits != nil {
			stats.Limits = *l.limits
		}
		pending := l.pending
		if pending == "" {
			pending = "periods"
		}
		l.r.state.SetInitial(stats, pending)
		return
	}
	if l.limits == nil {
		l.r.state.SetInitial(&usage.Stats{Periods: *l.periods, Details: l.details}, "limits")
		return
	}
	stats := &usage.Stats{Periods: *l.periods, Limits: *l.limits, Details: l.details}
	if samePublished(stats, l.published) {
		return
	}
	l.published = stats
	l.r.state.Set(stats)
}

func samePublished(a, b *usage.Stats) bool {
	if a == nil || b == nil {
		return false
	}
	if !reflect.DeepEqual(a.Periods, b.Periods) || !reflect.DeepEqual(a.Limits, b.Limits) {
		return false
	}
	if (a.Details == nil) != (b.Details == nil) {
		return false
	}
	if a.Details == nil {
		return true
	}
	da, db := *a.Details, *b.Details
	da.GeneratedAt, db.GeneratedAt = time.Time{}, time.Time{}
	if len(da.Nodes) == len(db.Nodes) {
		na := append([]usage.NodeSummary(nil), da.Nodes...)
		nb := append([]usage.NodeSummary(nil), db.Nodes...)
		for i := range na {
			na[i].UpdatedAt, na[i].LastSeenAt = time.Time{}, time.Time{}
			nb[i].UpdatedAt, nb[i].LastSeenAt = time.Time{}, time.Time{}
		}
		da.Nodes, db.Nodes = na, nb
	}
	return reflect.DeepEqual(da, db)
}

func (l *loop) start(run func(context.Context) result) {
	l.wg.Go(func() {
		res := run(l.ctx)
		select {
		case l.results <- res:
		case <-l.ctx.Done():
		}
	})
}

func untilMidnight(now time.Time) time.Duration {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 1, 0, now.Location()).Sub(now)
}

func (r *Reader) run(ctx context.Context, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, r.executable, args...)
	command.Env = append(os.Environ(), "TOKSCALE_CONFIG_DIR="+r.configDir)
	if args[0] == "graph" {
		command.Env = append(command.Env, "TOKEN_DASHBOARD_EXTERNAL_CURSOR_SYNC=1")
		if os.Getenv("RAYON_NUM_THREADS") == "" && runtime.GOMAXPROCS(0) > 2 {
			command.Env = append(command.Env, "RAYON_NUM_THREADS=2")
		}
	}
	if args[0] == "--offline" {
		now := time.Now()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		command.Env = append(command.Env, "TOKEN_DASHBOARD_RECENT_FROM="+strconv.FormatInt(start.Unix(), 10))
	}
	if args[0] == "clients" {
		// The bundled CLI can enumerate paths without parsing all sessions twice.
		command.Env = append(command.Env, "TOKEN_DASHBOARD_PATHS_ONLY=1")
		// Leave CPU time for WebView2 while the first scan checks the time zone.
		if os.Getenv("RAYON_NUM_THREADS") == "" && runtime.GOMAXPROCS(0) > 4 {
			command.Env = append(command.Env, "RAYON_NUM_THREADS=4")
		}
	}
	command.Stderr = io.Discard
	// A process that tokscale starts can keep the output open after tokscale is killed.
	// Without this, stopping the reader would wait for that process to end.
	command.WaitDelay = time.Second
	hideWindow(command)
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("tokscale %v: %w", args, err)
	}
	return output, nil
}
