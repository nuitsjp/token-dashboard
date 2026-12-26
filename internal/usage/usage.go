// Package usage holds the latest statistics and rich multi-node analytics in memory.
package usage

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

// Stats is the display and analytics snapshot derived from local collection or a Token Dashboard Hub.
type Stats struct {
	Periods Periods  `json:"periods"`
	Limits  Limits   `json:"limits"`
	Details *Details `json:"details,omitempty"`
}

type Periods struct {
	Today   Period `json:"today"`
	Month   Period `json:"month"`
	AllTime Period `json:"allTime"`
}

type Period struct {
	TotalTokens int64   `json:"totalTokens"`
	CostUSD     float64 `json:"costUsd"`
	*ClientBreakdown
}

// ClientBreakdown preserves missing attribution separately from reported zeroes.
type ClientBreakdown struct {
	Clients     map[string]int64   `json:"clients,omitempty"`
	ClientCosts map[string]float64 `json:"clientCosts,omitempty"`
}

type Limits struct {
	Providers []Provider `json:"providers"`
}

type Provider struct {
	Provider     string   `json:"provider"`
	AccountLabel string   `json:"accountLabel"`
	PlanLabel    string   `json:"planLabel"`
	Windows      []Window `json:"windows"`
}

type Window struct {
	Kind             string     `json:"kind"`
	Label            string     `json:"label"`
	ShowMeter        bool       `json:"showMeter"`
	RemainingPercent *float64   `json:"remainingPercent"`
	UsedPercent      *float64   `json:"usedPercent"`
	ResetsAt         *time.Time `json:"resetsAt"`
	// WindowMinutes is the length of the window; nil when the source does not report it.
	WindowMinutes *float64 `json:"windowMinutes"`
	Tone          string   `json:"tone,omitempty"`
}

// TokenBreakdown holds the token breakdown, including unclassified historical usage.
type TokenBreakdown struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite   int64 `json:"cacheWrite"`
	Reasoning    int64 `json:"reasoning"`
	Unclassified int64 `json:"unclassified,omitempty"`
}

// TotalWithoutReasoning returns the sum excluding reasoning used by TURZX displays.
func (t TokenBreakdown) TotalWithoutReasoning() int64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite + t.Unclassified
}

// Total returns the sum including reasoning tokens.
func (t TokenBreakdown) Total() int64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite + t.Unclassified + t.Reasoning
}

// DayPoint holds aggregated metrics for a single calendar date (YYYY-MM-DD).
type DayPoint struct {
	Date    string         `json:"date"`
	Tokens  TokenBreakdown `json:"tokens"`
	CostUSD float64        `json:"costUsd"`
}

// BurnRate describes recent token and cost consumption velocity.
type BurnRate struct {
	TokensPerMin   float64   `json:"tokensPerMin"`
	CostUSDPerHour float64   `json:"costUsdPerHour"`
	WindowMinutes  int       `json:"windowMinutes"`
	ComputedAt     time.Time `json:"computedAt"`
}

// NodeSummary describes one reporting node's liveness, routing path, and usage totals.
type NodeSummary struct {
	version        string
	displaySource  string
	NodeID         string    `json:"nodeId"`
	NodeName       string    `json:"nodeName"`
	Timezone       string    `json:"timezone,omitempty"`
	Via            []string  `json:"via,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
	LastSeenAt     time.Time `json:"lastSeenAt"`
	Status         string    `json:"status"`
	TodayTokens    int64     `json:"todayTokens"`
	TodayCostUSD   float64   `json:"todayCostUsd"`
	MonthTokens    int64     `json:"monthTokens"`
	MonthCostUSD   float64   `json:"monthCostUsd"`
	AllTimeTokens  int64     `json:"allTimeTokens"`
	AllTimeCostUSD float64   `json:"allTimeCostUsd"`
	BurnRate       *BurnRate `json:"burnRate,omitempty"`
}

// Details carries multi-node, daily-history, and burn-rate analytics.
type Details struct {
	hubs        map[string]hubstore.Host
	history     *historyTable
	day         string        // local date used for Today and Month
	HubID       string        `json:"hubId,omitempty"`
	GeneratedAt time.Time     `json:"generatedAt"`
	Nodes       []NodeSummary `json:"nodes"`
	Daily       []DayPoint    `json:"daily"`
	BurnRate    *BurnRate     `json:"burnRate,omitempty"`
	OnlineNodes int           `json:"onlineNodes"`
	TotalNodes  int           `json:"totalNodes"`
}

// BuildStatsFromHub aggregates per-node Hub snapshots into display Periods, Limits, and rich Details
// using the caller's local timezone (now.Location()) for Today and Month boundaries.
func BuildStatsFromHub(hubID string, nodes []hubstore.NodeSnapshot, mergedLimits hubstore.Limits, now time.Time) *Stats {
	// Callers collecting local usage can keep updating their own day maps.
	nodes = slices.Clone(nodes)
	for i := range nodes {
		nodes[i].Days = maps.Clone(nodes[i].Days)
	}
	return buildStats(hubID, nodes, mergedLimits, now, nil)
}

func addPeriod(p *Period, tokens TokenBreakdown, cost float64, clients map[string]hubstore.Breakdown) {
	p.TotalTokens += tokens.TotalWithoutReasoning()
	p.CostUSD += cost
	if len(clients) > 0 {
		if p.ClientBreakdown == nil {
			p.ClientBreakdown = &ClientBreakdown{Clients: map[string]int64{}, ClientCosts: map[string]float64{}}
		}
		for name, b := range clients {
			bt := fromStoreTokens(b.Tokens)
			p.Clients[name] += bt.TotalWithoutReasoning()
			p.ClientCosts[name] += b.CostUSD
		}
	}
}

func addDay(periods *Periods, ns *NodeSummary, today, date string, d hubstore.DailyUsage, dt TokenBreakdown) {
	count := dt.TotalWithoutReasoning()
	addPeriod(&periods.AllTime, dt, d.CostUSD, d.Clients)
	ns.AllTimeTokens += count
	ns.AllTimeCostUSD += d.CostUSD
	if strings.HasPrefix(date, today[:len("2006-01-")]) {
		addPeriod(&periods.Month, dt, d.CostUSD, d.Clients)
		ns.MonthTokens += count
		ns.MonthCostUSD += d.CostUSD
	}
	if date == today {
		addPeriod(&periods.Today, dt, d.CostUSD, d.Clients)
		ns.TodayTokens += count
		ns.TodayCostUSD += d.CostUSD
	}
}

func buildStats(hubID string, sortedNodes []hubstore.NodeSnapshot, mergedLimits hubstore.Limits, now time.Time, unchanged *Stats) *Stats {
	today := now.Format("2006-01-02")

	var periods Periods
	var daily []DayPoint
	var history *historyTable
	if unchanged != nil && unchanged.Details.day == today {
		periods, daily, history = unchanged.Periods, unchanged.Details.Daily, unchanged.Details.history
	}
	var dayIndex map[string]int
	if history == nil {
		size := 0
		for _, n := range sortedNodes {
			size = max(size, len(n.Days))
		}
		dayIndex = make(map[string]int, size)
		daily = make([]DayPoint, 0, size)
	}
	nodeSummaries := make([]NodeSummary, 0, len(sortedNodes))

	slices.SortFunc(sortedNodes, func(a, b hubstore.NodeSnapshot) int {
		return strings.Compare(a.NodeID, b.NodeID)
	})

	for i, n := range sortedNodes {
		name := n.NodeName
		if name == "" {
			name = n.NodeID
		}
		ns := NodeSummary{
			version: n.Version, displaySource: n.DisplaySource,
			NodeID:     n.NodeID,
			NodeName:   name,
			Timezone:   n.Timezone,
			Via:        append([]string(nil), n.Via...),
			UpdatedAt:  n.UpdatedAt,
			LastSeenAt: n.SeenAt(),
		}
		if n.BurnRate != nil {
			ns.BurnRate = &BurnRate{
				TokensPerMin:   n.BurnRate.TokensPerMin,
				CostUSDPerHour: n.BurnRate.CostUSDPerHour,
				WindowMinutes:  n.BurnRate.WindowMinutes,
				ComputedAt:     n.BurnRate.ComputedAt,
			}
		}

		if history != nil {
			old := unchanged.Details.Nodes[i]
			ns.TodayTokens, ns.TodayCostUSD = old.TodayTokens, old.TodayCostUSD
			ns.MonthTokens, ns.MonthCostUSD = old.MonthTokens, old.MonthCostUSD
			ns.AllTimeTokens, ns.AllTimeCostUSD = old.AllTimeTokens, old.AllTimeCostUSD
			nodeSummaries = append(nodeSummaries, ns)
			continue
		}
		for date, d := range n.Days {
			dt := fromStoreTokens(d.Tokens)
			addDay(&periods, &ns, today, date, d, dt)

			idx, ok := dayIndex[date]
			if !ok {
				idx = len(daily)
				dayIndex[date] = idx
				daily = append(daily, DayPoint{Date: date})
			}
			dp := &daily[idx]
			dp.Tokens = addTokenBreakdown(dp.Tokens, dt)
			dp.CostUSD += d.CostUSD
		}
		nodeSummaries = append(nodeSummaries, ns)
	}

	if history == nil {
		slices.SortFunc(daily, func(a, b DayPoint) int { return strings.Compare(a.Date, b.Date) })
		history = newHistory(sortedNodes, "", nil)
	}

	stats := &Stats{
		Periods: periods,
		Limits:  FromStoreLimits(mergedLimits),
		Details: &Details{
			history:     history,
			day:         today,
			HubID:       hubID,
			GeneratedAt: now.UTC(),
			Nodes:       nodeSummaries,
			Daily:       daily,
			TotalNodes:  len(nodeSummaries),
		},
	}
	stats.Details.updateActivity(now)
	return stats
}

func (d *Details) updateActivity(now time.Time) {
	d.OnlineNodes = 0
	d.BurnRate = nil
	for i := range d.Nodes {
		n := &d.Nodes[i]
		n.Status = nodeStatus(n.LastSeenAt, now)
		if n.Status != "online" {
			continue
		}
		d.OnlineNodes++
		if n.BurnRate == nil {
			continue
		}
		if d.BurnRate == nil {
			d.BurnRate = &BurnRate{WindowMinutes: 15, ComputedAt: now.UTC()}
		}
		d.BurnRate.TokensPerMin += n.BurnRate.TokensPerMin
		d.BurnRate.CostUSDPerHour += n.BurnRate.CostUSDPerHour
	}
}

func (d *Details) refreshActivity(now time.Time) *Details {
	if d == nil {
		return nil
	}
	for _, n := range d.Nodes {
		if nodeStatus(n.LastSeenAt, now) != n.Status {
			next := *d
			next.Nodes = slices.Clone(d.Nodes)
			next.updateActivity(now)
			return &next
		}
	}
	return d
}

// TouchHubNodes applies a pure already-online heartbeat update in place without
// cloning or re-aggregating full multi-node history. It returns true when every
// node in update carried no day/limit/burn-rate/metadata changes and was already online.
func (s *State) TouchHubNodes(update hubstore.StreamUpdate, now time.Time) bool {
	if len(update.Nodes) == 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil || s.latest.Details == nil || s.latest.Details.HubID == "" || s.latest.Details.HubID != update.HubID {
		return false
	}
	d := s.latest.Details
	if d.day != now.Format(time.DateOnly) {
		return false
	}
	idxByID := make(map[string]int, len(d.Nodes))
	for i := range d.Nodes {
		idxByID[d.Nodes[i].NodeID] = i
	}
	for _, n := range update.Nodes {
		if len(n.Days) > 0 || n.Limits != nil {
			return false
		}
		i, ok := idxByID[n.NodeID]
		if !ok {
			return false
		}
		cur := &d.Nodes[i]
		if cur.Status != "online" {
			return false
		}
		name := n.NodeName
		if name == "" {
			name = n.NodeID
		}
		if cur.NodeName != name || cur.Timezone != n.Timezone ||
			cur.version != n.Version || cur.displaySource != n.DisplaySource ||
			!slices.Equal(cur.Via, n.Via) || !sameBurnRate(cur.BurnRate, n.BurnRate) {
			return false
		}
	}
	nextNodes := slices.Clone(d.Nodes)
	for _, n := range update.Nodes {
		i := idxByID[n.NodeID]
		seen := n.SeenAt()
		if seen.IsZero() {
			seen = now.UTC()
		}
		nextNodes[i].LastSeenAt = seen
		if !n.UpdatedAt.IsZero() {
			nextNodes[i].UpdatedAt = n.UpdatedAt
		}
	}
	nextDetails := *d
	nextDetails.Nodes = nextNodes
	nextStats := *s.latest
	nextStats.Details = &nextDetails
	s.latest = &nextStats
	return true
}

func sameBurnRate(a *BurnRate, b *hubstore.BurnRate) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.TokensPerMin == b.TokensPerMin &&
		a.CostUSDPerHour == b.CostUSDPerHour &&
		a.WindowMinutes == b.WindowMinutes
}

// RefreshActivity ages Hub nodes even when no node sends another update.
func (s *State) RefreshActivity(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.localDetails.refreshActivity(now); d != s.localDetails {
		s.localDetails = d
		s.notifyConnectionLocked()
	}
	if s.latest == nil || s.latest.Details == nil || s.latest.Details.HubID == "" {
		return
	}
	if d := s.latest.Details.refreshActivity(now); d != s.latest.Details {
		next := *s.latest
		next.Details = d
		s.latest = &next
		s.notifyLocked()
	}
}

// FromStoreLimits converts hubstore.Limits into usage.Limits.
func FromStoreLimits(in hubstore.Limits) Limits {
	out := Limits{Providers: make([]Provider, 0, len(in.Providers))}
	for _, p := range in.Providers {
		up := Provider{
			Provider:     p.Provider,
			AccountLabel: p.AccountLabel,
			PlanLabel:    p.PlanLabel,
			Windows:      make([]Window, 0, len(p.Windows)),
		}
		for _, w := range p.Windows {
			up.Windows = append(up.Windows, Window{
				Kind:             w.Kind,
				Label:            w.Label,
				ShowMeter:        w.ShowMeter,
				RemainingPercent: w.RemainingPercent,
				UsedPercent:      w.UsedPercent,
				ResetsAt:         w.ResetsAt,
				WindowMinutes:    w.WindowMinutes,
			})
		}
		out.Providers = append(out.Providers, up)
	}
	return out
}

func fromStoreTokens(t hubstore.TokenCounts) TokenBreakdown {
	return TokenBreakdown{
		Input:        t.Input,
		Output:       t.Output,
		CacheRead:    t.CacheRead,
		CacheWrite:   t.CacheWrite,
		Reasoning:    t.Reasoning,
		Unclassified: t.Unclassified,
	}
}

func addTokenBreakdown(a, b TokenBreakdown) TokenBreakdown {
	return TokenBreakdown{
		Input:        a.Input + b.Input,
		Output:       a.Output + b.Output,
		CacheRead:    a.CacheRead + b.CacheRead,
		CacheWrite:   a.CacheWrite + b.CacheWrite,
		Reasoning:    a.Reasoning + b.Reasoning,
		Unclassified: a.Unclassified + b.Unclassified,
	}
}

func nodeStatus(lastSeen, now time.Time) string {
	if lastSeen.IsZero() {
		return "offline"
	}
	age := now.Sub(lastSeen)
	switch {
	case age <= hubstore.OnlineWindow:
		return "online"
	case age <= 30*time.Minute:
		return "stale"
	default:
		return "offline"
	}
}

// State is the in-memory latest Stats. Nil means no snapshot has arrived yet.
type State struct {
	mu                sync.Mutex
	latest            *Stats
	initial           *Stats
	pending           string
	source            string
	links             Connection
	serviceConnection *Connection
	localDetails      *Details
	connectionChanged chan struct{}
	changed           chan struct{}
	subs              map[chan struct{}]struct{}
}

func NewState() *State {
	return &State{
		source:            "Local",
		connectionChanged: make(chan struct{}, 1),
		changed:           make(chan struct{}, 1),
		subs:              make(map[chan struct{}]struct{}),
	}
}

func (s *State) notifyLocked() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
	s.notifySubscribersLocked()
}

func (s *State) notifySubscribersLocked() {
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// SetInitial exposes one completed local read to the dashboard only. The USB
// scheduler and consumers of Latest/Snapshot still wait for a complete pair.
func (s *State) SetInitial(stats *Stats, pending string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initial, s.pending = stats, pending
	s.notifySubscribersLocked()
}

func (s *State) DashboardSnapshot() (*Stats, string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == nil {
		return s.initial, s.source, s.pending
	}
	return s.latest, s.source, ""
}

// Subscribe registers an independent non-blocking notification channel for state changes.
func (s *State) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
}

// Set replaces the latest Stats and signals Changed and all subscribers without blocking.
func (s *State) Set(stats *Stats) {
	s.mu.Lock()
	s.latest = stats
	s.initial, s.pending = nil, ""
	s.notifyLocked()
	s.mu.Unlock()
}

func (s *State) Latest() *Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest
}

// SetSource clears data from the previous source before the new reader starts.
func (s *State) SetSource(source string) {
	s.ResetSource(source, false, false)
}

// ResetSource drops the old display data while keeping results from live connections.
func (s *State) ResetSource(source string, keepParent, keepListener bool) {
	s.mu.Lock()
	s.source = source
	s.latest = nil
	s.initial, s.pending = nil, ""
	old := s.links
	s.links = Connection{Source: source}
	if keepParent {
		s.links.Upstream, s.links.SendOK = old.Upstream, old.SendOK
		if source == "Hub" {
			s.links.ReadOK = old.ReadOK
		}
	}
	if keepListener {
		s.links.ListenOK = old.ListenOK
	}
	s.serviceConnection = nil
	s.localDetails = nil
	s.notifyLocked()
	s.mu.Unlock()
}

func (s *State) Snapshot() (*Stats, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest, s.source
}

// Touch asks the display to redraw although the stats did not change.
func (s *State) Touch() {
	s.mu.Lock()
	s.notifyLocked()
	s.mu.Unlock()
}

// Changed receives after one or more Set calls; only the newest value matters.
func (s *State) Changed() <-chan struct{} { return s.changed }

// Publication sends the same compact table the desktop uses for filtering.
// The worker's full per-node day maps never need to cross the pipe.
type Publication struct {
	Source          string
	Latest, Initial *Stats
	Pending         string
	HistoryVersion  string
	History         *History `json:",omitempty"`
}

// WidgetDaily supplies the sparkline. The dashboard gets every date from History.
func (d *Details) WidgetDaily() []DayPoint {
	return d.Daily[max(0, len(d.Daily)-12):]
}

func desktopStats(stats *Stats) *Stats {
	if stats == nil || stats.Details == nil {
		return stats
	}
	view, details := *stats, *stats.Details
	details.Daily = details.WidgetDaily()
	view.Details = &details
	return &view
}

func (s *State) Publish(knownHistory string) Publication {
	s.mu.Lock()
	p := Publication{Source: s.source, Latest: s.latest, Initial: s.initial, Pending: s.pending}
	s.mu.Unlock()
	p.Latest, p.Initial = desktopStats(p.Latest), desktopStats(p.Initial)
	d := p.details()
	p.HistoryVersion = d.HistoryVersion()
	if p.HistoryVersion != knownHistory {
		p.History = d.History()
	}
	return p
}

// details is the part shown on the dashboard.
func (p *Publication) details() *Details {
	if p.Latest != nil {
		return p.Latest.Details
	}
	if p.Initial != nil {
		return p.Initial.Details
	}
	return nil
}

// Receive keeps connection-only changes independent of the display and alerts.
func (s *State) Receive(p *Publication, connection *Connection) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if connection != nil {
		s.serviceConnection = connection
		s.notifyConnectionLocked()
	}
	if p != nil {
		if d := p.details(); d != nil && d.history == nil && p.History != nil {
			table := p.History
			d.history = &historyTable{version: p.HistoryVersion, get: func() *History { return table }}
		}
		s.source, s.latest, s.initial, s.pending = p.Source, p.Latest, p.Initial, p.Pending
		s.notifyLocked()
	}
}
