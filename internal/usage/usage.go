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
	nodes   []hubstore.NodeSnapshot
}

// Scope uses the connected Hub ID for direct devices, and a relaying Hub ID for
// its entire subtree. Each node contributes at most once, even on a multi-hop path.
func (s *Stats) Scope(hub, device string, now time.Time) *Stats {
	if hub == "" && device == "" {
		return s
	}
	if s == nil || s.Details == nil || s.Details.HubID == "" {
		return nil
	}
	selected := make(map[string]hubstore.NodeSnapshot)
	for _, node := range s.nodes {
		if device != "" && device != node.NodeID {
			continue
		}
		if hub == "" || (hub == s.Details.HubID && len(node.Via) == 0) || slices.Contains(node.Via, hub) {
			selected[node.NodeID] = node
		}
	}
	if len(selected) == 0 {
		return nil
	}
	result := BuildStatsFromHub(s.Details.HubID, slices.Collect(maps.Values(selected)), hubstore.MergeLimits(selected), now)
	result.Details.GeneratedAt = s.Details.GeneratedAt
	return result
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

// BreakdownEntry holds tokens and estimated cost for a single client or model.
type BreakdownEntry struct {
	Tokens  TokenBreakdown `json:"tokens"`
	CostUSD float64        `json:"costUsd"`
}

// DayPoint holds aggregated metrics for a single calendar date (YYYY-MM-DD).
type DayPoint struct {
	Date    string                    `json:"date"`
	Tokens  TokenBreakdown            `json:"tokens"`
	CostUSD float64                   `json:"costUsd"`
	Clients map[string]BreakdownEntry `json:"clients,omitempty"`
	Models  map[string]BreakdownEntry `json:"models,omitempty"`
}

// ModelSummary aggregates all-time usage for a single AI model.
type ModelSummary struct {
	ModelID     string         `json:"modelId"`
	Tokens      TokenBreakdown `json:"tokens"`
	TotalTokens int64          `json:"totalTokens"`
	CostUSD     float64        `json:"costUsd"`
}

// ClientSummary aggregates all-time usage for a single AI coding tool.
type ClientSummary struct {
	Client      string         `json:"client"`
	Tokens      TokenBreakdown `json:"tokens"`
	TotalTokens int64          `json:"totalTokens"`
	CostUSD     float64        `json:"costUsd"`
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

// Details carries rich multi-node, daily-history, model, cache, and burn-rate analytics.
type Details struct {
	hubs         map[string]hubstore.Host
	HubID        string          `json:"hubId,omitempty"`
	GeneratedAt  time.Time       `json:"generatedAt"`
	Nodes        []NodeSummary   `json:"nodes"`
	Daily        []DayPoint      `json:"daily"`
	Models       []ModelSummary  `json:"models"`
	Clients      []ClientSummary `json:"clients"`
	Tokens       TokenBreakdown  `json:"tokens"`
	CacheHitRate float64         `json:"cacheHitRate"`
	BurnRate     *BurnRate       `json:"burnRate,omitempty"`
	OnlineNodes  int             `json:"onlineNodes"`
	TotalNodes   int             `json:"totalNodes"`
}

// BuildStatsFromHub aggregates per-node Hub snapshots into display Periods, Limits, and rich Details
// using the caller's local timezone (now.Location()) for Today and Month boundaries.
func BuildStatsFromHub(hubID string, nodes []hubstore.NodeSnapshot, mergedLimits hubstore.Limits, now time.Time) *Stats {
	today := now.Format("2006-01-02")
	monthPrefix := today[:len("2006-01-")]

	var periods Periods
	dayMap := make(map[string]*DayPoint)
	modelMap := make(map[string]*ModelSummary)
	clientMap := make(map[string]*ClientSummary)
	var allTokens TokenBreakdown
	var nodeSummaries []NodeSummary

	addPeriod := func(p *Period, tokens TokenBreakdown, cost float64, clients map[string]hubstore.Breakdown) {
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

	sortedNodes := append([]hubstore.NodeSnapshot(nil), nodes...)
	slices.SortFunc(sortedNodes, func(a, b hubstore.NodeSnapshot) int {
		return strings.Compare(a.NodeID, b.NodeID)
	})

	for _, n := range sortedNodes {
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

		for date, d := range n.Days {
			dt := fromStoreTokens(d.Tokens)
			noReason := dt.TotalWithoutReasoning()
			allTokens = addTokenBreakdown(allTokens, dt)

			addPeriod(&periods.AllTime, dt, d.CostUSD, d.Clients)
			ns.AllTimeTokens += noReason
			ns.AllTimeCostUSD += d.CostUSD

			if strings.HasPrefix(date, monthPrefix) {
				addPeriod(&periods.Month, dt, d.CostUSD, d.Clients)
				ns.MonthTokens += noReason
				ns.MonthCostUSD += d.CostUSD
			}
			if date == today {
				addPeriod(&periods.Today, dt, d.CostUSD, d.Clients)
				ns.TodayTokens += noReason
				ns.TodayCostUSD += d.CostUSD
			}

			dp, ok := dayMap[date]
			if !ok {
				dp = &DayPoint{Date: date}
				dayMap[date] = dp
			}
			dp.Tokens = addTokenBreakdown(dp.Tokens, dt)
			dp.CostUSD += d.CostUSD
			for cName, cb := range d.Clients {
				if dp.Clients == nil {
					dp.Clients = make(map[string]BreakdownEntry)
				}
				cbt := fromStoreTokens(cb.Tokens)
				cur := dp.Clients[cName]
				cur.Tokens = addTokenBreakdown(cur.Tokens, cbt)
				cur.CostUSD += cb.CostUSD
				dp.Clients[cName] = cur

				cs, ok := clientMap[cName]
				if !ok {
					cs = &ClientSummary{Client: cName}
					clientMap[cName] = cs
				}
				cs.Tokens = addTokenBreakdown(cs.Tokens, cbt)
				cs.TotalTokens += cbt.TotalWithoutReasoning()
				cs.CostUSD += cb.CostUSD
			}
			for mName, mb := range d.Models {
				if dp.Models == nil {
					dp.Models = make(map[string]BreakdownEntry)
				}
				mbt := fromStoreTokens(mb.Tokens)
				cur := dp.Models[mName]
				cur.Tokens = addTokenBreakdown(cur.Tokens, mbt)
				cur.CostUSD += mb.CostUSD
				dp.Models[mName] = cur

				ms, ok := modelMap[mName]
				if !ok {
					ms = &ModelSummary{ModelID: mName}
					modelMap[mName] = ms
				}
				ms.Tokens = addTokenBreakdown(ms.Tokens, mbt)
				ms.TotalTokens += mbt.TotalWithoutReasoning()
				ms.CostUSD += mb.CostUSD
			}
		}
		nodeSummaries = append(nodeSummaries, ns)
	}

	daily := make([]DayPoint, 0, len(dayMap))
	for _, dp := range dayMap {
		daily = append(daily, *dp)
	}
	slices.SortFunc(daily, func(a, b DayPoint) int { return strings.Compare(a.Date, b.Date) })

	models := make([]ModelSummary, 0, len(modelMap))
	for _, m := range modelMap {
		models = append(models, *m)
	}
	slices.SortFunc(models, func(a, b ModelSummary) int {
		if a.CostUSD != b.CostUSD {
			if a.CostUSD > b.CostUSD {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ModelID, b.ModelID)
	})

	clients := make([]ClientSummary, 0, len(clientMap))
	for _, c := range clientMap {
		clients = append(clients, *c)
	}
	slices.SortFunc(clients, func(a, b ClientSummary) int {
		if a.CostUSD != b.CostUSD {
			if a.CostUSD > b.CostUSD {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Client, b.Client)
	})

	var cacheHitRate float64
	if denom := allTokens.Input + allTokens.CacheRead; denom > 0 {
		cacheHitRate = float64(allTokens.CacheRead) / float64(denom) * 100.0
	}

	stats := &Stats{
		Periods: periods,
		Limits:  FromStoreLimits(mergedLimits),
		Details: &Details{
			HubID:        hubID,
			GeneratedAt:  now.UTC(),
			Nodes:        nodeSummaries,
			Daily:        daily,
			Models:       models,
			Clients:      clients,
			Tokens:       allTokens,
			CacheHitRate: cacheHitRate,
			TotalNodes:   len(nodeSummaries),
		},
	}
	if hubID != "" {
		// The WebSocket receiver replaces whole days but reuses its map for later deltas.
		// Keep this snapshot stable while the UI is reading an earlier generation.
		for i := range sortedNodes {
			sortedNodes[i].Days = maps.Clone(sortedNodes[i].Days)
		}
		stats.nodes = sortedNodes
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
	var nextStoreNodes []hubstore.NodeSnapshot
	if len(s.latest.nodes) > 0 {
		nextStoreNodes = slices.Clone(s.latest.nodes)
	}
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
		for j := range nextStoreNodes {
			if nextStoreNodes[j].NodeID == n.NodeID {
				nextStoreNodes[j].LastSeenAt = seen
				if !n.UpdatedAt.IsZero() {
					nextStoreNodes[j].UpdatedAt = n.UpdatedAt
				}
				break
			}
		}
	}
	nextDetails := *d
	nextDetails.Nodes = nextNodes
	nextStats := *s.latest
	nextStats.Details = &nextDetails
	nextStats.nodes = nextStoreNodes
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

// Publication is the desktop projection of the worker. Nodes are needed for
// per-device and per-Hub queries, but are never part of the public Stats JSON.
type Publication struct {
	Source          string
	Latest, Initial *Stats
	Pending         string
	Nodes           []hubstore.NodeSnapshot
}

func (s *State) Publish() Publication {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Publication{Source: s.source, Latest: s.latest, Initial: s.initial, Pending: s.pending}
	if p.Latest != nil {
		p.Nodes = p.Latest.nodes
	}
	return p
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
		if p.Latest != nil {
			p.Latest.nodes = p.Nodes
		}
		s.source, s.latest, s.initial, s.pending = p.Source, p.Latest, p.Initial, p.Pending
		s.notifyLocked()
	}
}
