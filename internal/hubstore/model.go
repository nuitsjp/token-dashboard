// Package hubstore manages per-node usage history persistence, merging, and limit deduplication.
package hubstore

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"time"
)

const SchemaVersion = 1

var (
	// ErrInvalidInput indicates a malformed request or invalid field value.
	ErrInvalidInput = errors.New("invalid input")
	// ErrCycleDetected indicates that the Hub's own hubId appears in a node's via path.
	ErrCycleDetected = errors.New("cycle detected in via path")
)

var validIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidateID checks that a nodeId or hubId uses only lowercase ASCII alphanumerics, dots, underscores, or hyphens.
func ValidateID(id string) error {
	if !validIDPattern.MatchString(id) {
		return fmt.Errorf("%w: identifier must match ^[a-z0-9][a-z0-9._-]{0,63}$", ErrInvalidInput)
	}
	return nil
}

// TokenCounts holds the token breakdown, including unclassified historical usage for a day, tool, or model.
type TokenCounts struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite   int64 `json:"cacheWrite"`
	Reasoning    int64 `json:"reasoning"`
	Unclassified int64 `json:"unclassified,omitempty"`
}

func (t TokenCounts) totalWithoutReasoning() int64 {
	return t.Input + t.Output + t.CacheRead + t.CacheWrite + t.Unclassified
}

func (t TokenCounts) validate() error {
	if t.Input < 0 || t.Output < 0 || t.CacheRead < 0 || t.CacheWrite < 0 || t.Reasoning < 0 || t.Unclassified < 0 {
		return fmt.Errorf("%w: token counts must be non-negative", ErrInvalidInput)
	}
	return nil
}

// Breakdown holds token counts and estimated USD cost for a client or model.
type Breakdown struct {
	Tokens  TokenCounts `json:"tokens"`
	CostUSD float64     `json:"costUsd"`
}

func (b Breakdown) validate() error {
	if err := b.Tokens.validate(); err != nil {
		return err
	}
	return validateCost(b.CostUSD)
}

// DailyUsage holds one calendar day's usage totals and optional client/model breakdowns.
type DailyUsage struct {
	Tokens  TokenCounts          `json:"tokens"`
	CostUSD float64              `json:"costUsd"`
	Clients map[string]Breakdown `json:"clients,omitempty"`
	Models  map[string]Breakdown `json:"models,omitempty"`
	// ClientModels is the model breakdown of each client. Days recorded by older versions lack it.
	ClientModels map[string]map[string]Breakdown `json:"clientModels,omitempty"`
}

// Equal reports whether two records of a day hold the same usage.
func (d DailyUsage) Equal(o DailyUsage) bool {
	return d.Tokens == o.Tokens &&
		d.CostUSD == o.CostUSD &&
		maps.Equal(d.Clients, o.Clients) &&
		maps.Equal(d.Models, o.Models) &&
		maps.EqualFunc(d.ClientModels, o.ClientModels, maps.Equal[map[string]Breakdown, map[string]Breakdown])
}

func (d DailyUsage) validate() error {
	if err := d.Tokens.validate(); err != nil {
		return err
	}
	if err := validateCost(d.CostUSD); err != nil {
		return err
	}
	for k, v := range d.Clients {
		if k == "" {
			return fmt.Errorf("%w: empty client key", ErrInvalidInput)
		}
		if err := v.validate(); err != nil {
			return err
		}
	}
	for k, v := range d.Models {
		if k == "" {
			return fmt.Errorf("%w: empty model key", ErrInvalidInput)
		}
		if err := v.validate(); err != nil {
			return err
		}
	}
	for client, models := range d.ClientModels {
		if client == "" {
			return fmt.Errorf("%w: empty client key", ErrInvalidInput)
		}
		for model, v := range models {
			if model == "" {
				return fmt.Errorf("%w: empty model key", ErrInvalidInput)
			}
			if err := v.validate(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d DailyUsage) clone() DailyUsage {
	out := d
	out.Clients = maps.Clone(d.Clients)
	out.Models = maps.Clone(d.Models)
	if d.ClientModels != nil {
		out.ClientModels = make(map[string]map[string]Breakdown, len(d.ClientModels))
		for k, v := range d.ClientModels {
			out.ClientModels[k] = maps.Clone(v)
		}
	}
	return out
}

// Limits holds provider rate-limit snapshots.
type Limits struct {
	Providers []ProviderLimit `json:"providers"`
}

func (l *Limits) clone() *Limits {
	if l == nil {
		return nil
	}
	out := &Limits{Providers: make([]ProviderLimit, len(l.Providers))}
	for i, p := range l.Providers {
		out.Providers[i] = p.clone()
	}
	return out
}

// ProviderLimit describes rate-limit windows for one provider account.
type ProviderLimit struct {
	Provider     string   `json:"provider"`
	AccountLabel string   `json:"accountLabel"`
	PlanLabel    string   `json:"planLabel"`
	Windows      []Window `json:"windows"`
}

func (p ProviderLimit) clone() ProviderLimit {
	out := ProviderLimit{
		Provider:     p.Provider,
		AccountLabel: p.AccountLabel,
		PlanLabel:    p.PlanLabel,
		Windows:      make([]Window, len(p.Windows)),
	}
	for i, w := range p.Windows {
		out.Windows[i] = w.clone()
	}
	return out
}

// Window describes a single quota/rate-limit window.
type Window struct {
	Kind             string     `json:"kind"`
	Label            string     `json:"label"`
	ShowMeter        bool       `json:"showMeter"`
	RemainingPercent *float64   `json:"remainingPercent"`
	UsedPercent      *float64   `json:"usedPercent"`
	ResetsAt         *time.Time `json:"resetsAt"`
	WindowMinutes    *float64   `json:"windowMinutes"`
}

func (w Window) clone() Window {
	out := w
	if w.RemainingPercent != nil {
		v := *w.RemainingPercent
		out.RemainingPercent = &v
	}
	if w.UsedPercent != nil {
		v := *w.UsedPercent
		out.UsedPercent = &v
	}
	if w.ResetsAt != nil {
		v := w.ResetsAt.UTC()
		out.ResetsAt = &v
	}
	if w.WindowMinutes != nil {
		v := *w.WindowMinutes
		out.WindowMinutes = &v
	}
	return out
}

// BurnRate holds recent token and cost consumption rates.
type BurnRate struct {
	TokensPerMin   float64   `json:"tokensPerMin"`
	CostUSDPerHour float64   `json:"costUsdPerHour"`
	WindowMinutes  int       `json:"windowMinutes"`
	ComputedAt     time.Time `json:"computedAt"`
}

func (b *BurnRate) validate() error {
	if b == nil {
		return nil
	}
	if math.IsNaN(b.TokensPerMin) || math.IsInf(b.TokensPerMin, 0) || b.TokensPerMin < 0 {
		return fmt.Errorf("%w: invalid burnRate.tokensPerMin", ErrInvalidInput)
	}
	if math.IsNaN(b.CostUSDPerHour) || math.IsInf(b.CostUSDPerHour, 0) || b.CostUSDPerHour < 0 {
		return fmt.Errorf("%w: invalid burnRate.costUsdPerHour", ErrInvalidInput)
	}
	if b.WindowMinutes < 0 {
		return fmt.Errorf("%w: invalid burnRate.windowMinutes", ErrInvalidInput)
	}
	return nil
}

func (b *BurnRate) clone() *BurnRate {
	if b == nil {
		return nil
	}
	out := *b
	out.ComputedAt = out.ComputedAt.UTC()
	return &out
}

// Host identifies a Hub's physical device separately from its routing ID.
type Host struct {
	Version          string `json:"version,omitempty"`
	CollectorEnabled bool   `json:"collectorEnabled,omitempty"`
	NodeID           string `json:"nodeId,omitempty"`
	NodeName         string `json:"nodeName"`
	HubName          string `json:"hubName,omitempty"`
	DisplaySource    string `json:"displaySource,omitempty"`
}

// NodeSnapshot represents one node's persisted or transmitted state.
type NodeSnapshot struct {
	Version         string                `json:"version,omitempty"`
	DisplaySource   string                `json:"displaySource,omitempty"`
	ViaHosts        map[string]Host       `json:"viaHosts,omitempty"`
	SchemaVersion   int                   `json:"schemaVersion"`
	NodeID          string                `json:"nodeId"`
	NodeName        string                `json:"nodeName,omitempty"`
	Timezone        string                `json:"timezone,omitempty"`
	Via             []string              `json:"via,omitempty"`
	UpdatedAt       time.Time             `json:"updatedAt"`
	LastSeenAt      time.Time             `json:"lastSeenAt"`
	Days            map[string]DailyUsage `json:"days"`
	LimitsUpdatedAt *time.Time            `json:"limitsUpdatedAt,omitempty"`
	Limits          *Limits               `json:"limits,omitempty"`
	BurnRate        *BurnRate             `json:"burnRate,omitempty"`
}

// OnlineWindow is shared by the desktop and the local Hub status command.
const OnlineWindow = 5 * time.Minute

// SeenAt uses the last update for snapshots without a Hub receipt time.
func (n NodeSnapshot) SeenAt() time.Time {
	if n.LastSeenAt.IsZero() {
		return n.UpdatedAt
	}
	return n.LastSeenAt
}

// PeriodTotals keeps the connection diagram independent of daily history.
type PeriodTotals struct {
	Today int64 `json:"todayTokens"`
	Month int64 `json:"monthTokens"`
	All   int64 `json:"allTimeTokens"`
}

func (n NodeSnapshot) PeriodTotals(today string) PeriodTotals {
	var t PeriodTotals
	for date, day := range n.Days {
		v := day.Tokens.totalWithoutReasoning()
		t.All += v
		if date[:7] == today[:7] {
			t.Month += v
		}
		if date == today {
			t.Today = v
		}
	}
	return t
}

func (n NodeSnapshot) clone() NodeSnapshot {
	out := NodeSnapshot{
		Version: n.Version, DisplaySource: n.DisplaySource,
		ViaHosts:      maps.Clone(n.ViaHosts),
		SchemaVersion: n.SchemaVersion,
		NodeID:        n.NodeID,
		NodeName:      n.NodeName,
		Timezone:      n.Timezone,
		UpdatedAt:     n.UpdatedAt.UTC(),
		LastSeenAt:    n.LastSeenAt.UTC(),
		Days:          make(map[string]DailyUsage, len(n.Days)),
		Limits:        n.Limits.clone(),
		BurnRate:      n.BurnRate.clone(),
	}
	if len(n.Via) > 0 {
		out.Via = append([]string(nil), n.Via...)
	}
	for date, day := range n.Days {
		out.Days[date] = day.clone()
	}
	if n.LimitsUpdatedAt != nil {
		t := n.LimitsUpdatedAt.UTC()
		out.LimitsUpdatedAt = &t
	}
	return out
}

// IngestRequest is the usage.push payload.
type IngestRequest struct {
	Nodes []NodeSnapshot `json:"nodes"`
}

// StreamSnapshot is the initial WebSocket message payload containing all nodes and all stored days.
type StreamSnapshot struct {
	Host        Host           `json:"host,omitzero"`
	HubID       string         `json:"hubId"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Nodes       []NodeSnapshot `json:"nodes"`
	Limits      Limits         `json:"limits"`
}

// StreamUpdate is the incremental WebSocket message payload containing updated nodes with only their updated day entries.
type StreamUpdate struct {
	HubID       string         `json:"hubId"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Nodes       []NodeSnapshot `json:"nodes"`
	Limits      Limits         `json:"limits"`
}

// ValidateIngest validates all nodes in an ingest batch and rejects cycles containing hubID.
func ValidateIngest(hubID string, req IngestRequest) error {
	if len(req.Nodes) == 0 {
		return fmt.Errorf("%w: nodes must not be empty", ErrInvalidInput)
	}
	seen := make(map[string]struct{}, len(req.Nodes))
	for _, node := range req.Nodes {
		if err := ValidateID(node.NodeID); err != nil {
			return fmt.Errorf("%w: nodeId: %v", ErrInvalidInput, err)
		}
		if _, dup := seen[node.NodeID]; dup {
			return fmt.Errorf("%w: duplicate nodeId %q in batch", ErrInvalidInput, node.NodeID)
		}
		seen[node.NodeID] = struct{}{}
		if node.UpdatedAt.IsZero() {
			return fmt.Errorf("%w: updatedAt is required", ErrInvalidInput)
		}
		if node.DisplaySource != "" && node.DisplaySource != "local" && node.DisplaySource != "parent" {
			return fmt.Errorf("%w: invalid displaySource", ErrInvalidInput)
		}
		for id, host := range node.ViaHosts {
			if !slices.Contains(node.Via, id) || (host.NodeID != "" && ValidateID(host.NodeID) != nil) ||
				(host.DisplaySource != "" && host.DisplaySource != "local" && host.DisplaySource != "parent") {
				return fmt.Errorf("%w: invalid viaHosts", ErrInvalidInput)
			}
		}
		for _, hop := range node.Via {
			if err := ValidateID(hop); err != nil {
				return fmt.Errorf("%w: via: %v", ErrInvalidInput, err)
			}
			if hubID != "" && hop == hubID {
				return fmt.Errorf("%w: hubId %q already in via", ErrCycleDetected, hubID)
			}
		}
		for date, day := range node.Days {
			if err := validateDateKey(date); err != nil {
				return err
			}
			if err := day.validate(); err != nil {
				return fmt.Errorf("%w: day %s: %v", ErrInvalidInput, date, err)
			}
		}
		if node.Limits != nil {
			if node.LimitsUpdatedAt == nil || node.LimitsUpdatedAt.IsZero() {
				return fmt.Errorf("%w: limitsUpdatedAt is required when limits is provided", ErrInvalidInput)
			}
		}
		if err := node.BurnRate.validate(); err != nil {
			return err
		}
	}
	return nil
}

func validateDateKey(date string) error {
	if len(date) != len("2006-01-02") {
		return fmt.Errorf("%w: invalid date key %q", ErrInvalidInput, date)
	}
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil || parsed.Format("2006-01-02") != date {
		return fmt.Errorf("%w: invalid date key %q", ErrInvalidInput, date)
	}
	return nil
}

func validateCost(cost float64) error {
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return fmt.Errorf("%w: costUsd must be a non-negative finite number", ErrInvalidInput)
	}
	return nil
}
