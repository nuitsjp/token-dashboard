// Package collector collects local daily token usage (by client and model), burn rate, and optional
// usage limits from tokscale and publishes them as hubstore.NodeSnapshot values.
package collector

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

type tokGraph struct {
	Summary struct {
		Clients []string `json:"clients"`
	} `json:"summary"`
	Contributions []tokContribution `json:"contributions"`
}

type tokContribution struct {
	Date   string `json:"date"`
	Totals struct {
		Cost float64 `json:"cost"`
	} `json:"totals"`
	TokenBreakdown struct {
		Input      int64 `json:"input"`
		Output     int64 `json:"output"`
		CacheRead  int64 `json:"cacheRead"`
		CacheWrite int64 `json:"cacheWrite"`
		Reasoning  int64 `json:"reasoning"`
	} `json:"tokenBreakdown"`
	Clients []struct {
		Client  string `json:"client"`
		ModelID string `json:"modelId"`
		Tokens  *struct {
			Input      int64 `json:"input"`
			Output     int64 `json:"output"`
			CacheRead  int64 `json:"cacheRead"`
			CacheWrite int64 `json:"cacheWrite"`
			Reasoning  int64 `json:"reasoning"`
		} `json:"tokens"`
		Cost *float64 `json:"cost"`
	} `json:"clients"`
}

type tokAccount struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type tokProvider struct {
	Provider string      `json:"provider"`
	Account  *tokAccount `json:"account"`
	Plan     string      `json:"plan"`
	Email    string      `json:"email"`
	Metrics  []tokMetric `json:"metrics"`
}

func accountLabelOf(email string, acct *tokAccount) string {
	if s := strings.TrimSpace(email); s != "" {
		return s
	}
	if acct == nil {
		return ""
	}
	if s := strings.TrimSpace(acct.Label); s != "" {
		return s
	}
	return strings.TrimSpace(acct.ID)
}

type tokMetric struct {
	Label            string   `json:"label"`
	UsedPercent      *float64 `json:"used_percent"`
	RemainingPercent *float64 `json:"remaining_percent"`
	ResetsAt         *string  `json:"resets_at"`
}

// ParseGraph converts `tokscale graph --no-spinner` JSON output into per-day DailyUsage records
// preserving 5-way token breakdowns, per-client breakdowns, and per-model breakdowns.
func ParseGraph(raw []byte) (map[string]hubstore.DailyUsage, []string, error) {
	days, _, clients, err := ParseGraphByClient(raw)
	return days, clients, err
}

// ParseGraphByClient parses `tokscale graph` JSON into both daily totals and a
// per-client daily breakdown map (client -> date -> DailyUsage) so incremental
// single-client rescans can be merged without rescanning untouched clients.
func ParseGraphByClient(raw []byte) (map[string]hubstore.DailyUsage, map[string]map[string]hubstore.DailyUsage, []string, error) {
	var g tokGraph
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, nil, nil, fmt.Errorf("parse tokscale graph: %w", err)
	}
	days := make(map[string]hubstore.DailyUsage, len(g.Contributions))
	byClient := make(map[string]map[string]hubstore.DailyUsage)
	for _, c := range g.Contributions {
		if c.Date == "" {
			continue
		}
		day := hubstore.DailyUsage{
			Tokens: hubstore.TokenCounts{
				Input:      nonNeg(c.TokenBreakdown.Input),
				Output:     nonNeg(c.TokenBreakdown.Output),
				CacheRead:  nonNeg(c.TokenBreakdown.CacheRead),
				CacheWrite: nonNeg(c.TokenBreakdown.CacheWrite),
				Reasoning:  nonNeg(c.TokenBreakdown.Reasoning),
			},
			CostUSD: nonNegFloat(c.Totals.Cost),
		}
		if len(c.Clients) > 0 {
			clients := make(map[string]hubstore.Breakdown)
			models := make(map[string]hubstore.Breakdown)
			var clientModels map[string]map[string]hubstore.Breakdown
			for _, item := range c.Clients {
				var tc hubstore.TokenCounts
				if item.Tokens != nil {
					tc = hubstore.TokenCounts{
						Input:      nonNeg(item.Tokens.Input),
						Output:     nonNeg(item.Tokens.Output),
						CacheRead:  nonNeg(item.Tokens.CacheRead),
						CacheWrite: nonNeg(item.Tokens.CacheWrite),
						Reasoning:  nonNeg(item.Tokens.Reasoning),
					}
				}
				cost := 0.0
				if item.Cost != nil {
					cost = nonNegFloat(*item.Cost)
				}
				if item.Client != "" {
					b := clients[item.Client]
					b.Tokens = addTokens(b.Tokens, tc)
					b.CostUSD += cost
					clients[item.Client] = b

					cDays := byClient[item.Client]
					if cDays == nil {
						cDays = make(map[string]hubstore.DailyUsage)
						byClient[item.Client] = cDays
					}
					cd := cDays[c.Date]
					cd.Tokens = addTokens(cd.Tokens, tc)
					cd.CostUSD += cost
					if cd.Clients == nil {
						cd.Clients = make(map[string]hubstore.Breakdown, 1)
					}
					cb := cd.Clients[item.Client]
					cb.Tokens = addTokens(cb.Tokens, tc)
					cb.CostUSD += cost
					cd.Clients[item.Client] = cb
					if item.ModelID != "" {
						if cd.Models == nil {
							cd.Models = make(map[string]hubstore.Breakdown)
						}
						mb := cd.Models[item.ModelID]
						mb.Tokens = addTokens(mb.Tokens, tc)
						mb.CostUSD += cost
						cd.Models[item.ModelID] = mb
						if clientModels == nil {
							clientModels = make(map[string]map[string]hubstore.Breakdown)
						}
						clientModels[item.Client] = cd.Models
					}
					cDays[c.Date] = cd
				}
				if item.ModelID != "" {
					b := models[item.ModelID]
					b.Tokens = addTokens(b.Tokens, tc)
					b.CostUSD += cost
					models[item.ModelID] = b
				}
			}
			if len(clients) > 0 {
				day.Clients = clients
			}
			if len(models) > 0 {
				day.Models = models
			}
			day.ClientModels = clientModels
		} else {
			cDays := byClient[""]
			if cDays == nil {
				cDays = make(map[string]hubstore.DailyUsage)
				byClient[""] = cDays
			}
			cDays[c.Date] = day
		}
		days[c.Date] = day
	}
	return days, byClient, g.Summary.Clients, nil
}

// MergeClientDays combines per-client daily records back into unified daily totals.
func MergeClientDays(byClient map[string]map[string]hubstore.DailyUsage) map[string]hubstore.DailyUsage {
	days := make(map[string]hubstore.DailyUsage)
	for client, clientDays := range byClient {
		for date, cd := range clientDays {
			day := days[date]
			day.Tokens = addTokens(day.Tokens, cd.Tokens)
			day.CostUSD += cd.CostUSD
			if len(cd.Clients) > 0 {
				if day.Clients == nil {
					day.Clients = make(map[string]hubstore.Breakdown)
				}
				for k, v := range cd.Clients {
					cur := day.Clients[k]
					cur.Tokens = addTokens(cur.Tokens, v.Tokens)
					cur.CostUSD += v.CostUSD
					day.Clients[k] = cur
				}
			}
			if len(cd.Models) > 0 {
				if day.Models == nil {
					day.Models = make(map[string]hubstore.Breakdown)
				}
				for k, v := range cd.Models {
					cur := day.Models[k]
					cur.Tokens = addTokens(cur.Tokens, v.Tokens)
					cur.CostUSD += v.CostUSD
					day.Models[k] = cur
				}
				if client != "" {
					if day.ClientModels == nil {
						day.ClientModels = make(map[string]map[string]hubstore.Breakdown)
					}
					day.ClientModels[client] = cd.Models
				}
			}
			days[date] = day
		}
	}
	return days
}

type tokScanPath struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

type tokClientsPayload struct {
	Clients []struct {
		Client          string        `json:"client"`
		SessionsPath    string        `json:"sessionsPath"`
		AdditionalPaths []tokScanPath `json:"additionalPaths"`
		HeadlessPaths   []tokScanPath `json:"headlessPaths"`
		LegacyPaths     []tokScanPath `json:"legacyPaths"`
	} `json:"clients"`
}

// ParseClientWatchPaths extracts existing local directories grouped by client ID
// from `tokscale clients --json`. Sync-driven caches (cursor, antigravity) are
// excluded because their dedicated sync jobs signal updates directly.
func ParseClientWatchPaths(raw []byte) (map[string][]string, error) {
	var payload tokClientsPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse tokscale clients: %w", err)
	}
	out := make(map[string][]string)
	for _, client := range payload.Clients {
		if client.Client == "" || client.Client == "cursor" || client.Client == "antigravity" {
			continue
		}
		candidates := []string{client.SessionsPath}
		for _, list := range [][]tokScanPath{client.AdditionalPaths, client.HeadlessPaths, client.LegacyPaths} {
			for _, p := range list {
				candidates = append(candidates, p.Path)
			}
		}
		seen := make(map[string]bool)
		for _, p := range candidates {
			if p == "" {
				continue
			}
			clean := filepath.Clean(p)
			if seen[clean] {
				continue
			}
			if info, err := os.Stat(clean); err == nil && info.IsDir() {
				seen[clean] = true
				out[client.Client] = append(out[client.Client], clean)
			}
		}
	}
	return out, nil
}

// ParseLimits converts `tokscale usage --json` output into hubstore.Limits.
func ParseLimits(raw []byte) (hubstore.Limits, error) {
	var providers []tokProvider
	if err := json.Unmarshal(raw, &providers); err != nil {
		return hubstore.Limits{}, fmt.Errorf("parse tokscale usage: %w", err)
	}
	out := hubstore.Limits{Providers: make([]hubstore.ProviderLimit, 0, len(providers))}
	// A Hub selects one provider row per account. Combine duplicate rows
	// before sending so row order cannot hide a depleted window.
	indices := make(map[[3]string]int)
	for _, p := range providers {
		accountLabel := accountLabelOf(p.Email, p.Account)
		key := [3]string{p.Provider, accountLabel, p.Plan}
		i, found := indices[key]
		if !found {
			i = len(out.Providers)
			indices[key] = i
			out.Providers = append(out.Providers, hubstore.ProviderLimit{
				Provider:     p.Provider,
				AccountLabel: accountLabel,
				PlanLabel:    p.Plan,
				Windows:      make([]hubstore.Window, 0, len(p.Metrics)),
			})
		}
		converted := &out.Providers[i]
		for _, m := range p.Metrics {
			reset, err := parseReset(m.ResetsAt)
			if err != nil {
				return hubstore.Limits{}, err
			}
			w := hubstore.Window{
				Kind:             kindOf(m.Label),
				Label:            m.Label,
				ShowMeter:        m.UsedPercent != nil || m.RemainingPercent != nil,
				UsedPercent:      m.UsedPercent,
				RemainingPercent: m.RemainingPercent,
				ResetsAt:         reset,
			}
			addWindow(converted, w)
		}
	}
	return out, nil
}

func addWindow(p *hubstore.ProviderLimit, w hubstore.Window) {
	for i, old := range p.Windows {
		if old.Kind == w.Kind && old.Label == w.Label {
			if remaining(w) < remaining(old) {
				p.Windows[i] = w
			}
			return
		}
	}
	p.Windows = append(p.Windows, w)
}

func remaining(w hubstore.Window) float64 {
	if w.RemainingPercent != nil {
		return *w.RemainingPercent
	}
	if w.UsedPercent != nil {
		return 100 - *w.UsedPercent
	}
	return 101 // Prefer any measured percentage over a missing value.
}

func parseCursorSync(raw []byte) (synced bool, disabled bool, err error) {
	var resp struct {
		Synced bool    `json:"synced"`
		Error  *string `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false, false, fmt.Errorf("parse cursor sync: %w", err)
	}
	if resp.Synced {
		if resp.Error != nil {
			return true, false, errors.New(*resp.Error)
		}
		return true, false, nil
	}
	if resp.Error == nil {
		return false, false, errors.New("cursor sync failed")
	}
	if *resp.Error == "Not authenticated" || strings.Contains(*resp.Error, "Cursor session expired") {
		return false, true, errors.New(*resp.Error)
	}
	return false, false, errors.New(*resp.Error)
}

func addTokens(a, b hubstore.TokenCounts) hubstore.TokenCounts {
	return hubstore.TokenCounts{
		Input:      a.Input + b.Input,
		Output:     a.Output + b.Output,
		CacheRead:  a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite,
		Reasoning:  a.Reasoning + b.Reasoning,
	}
}

func nonNeg(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func nonNegFloat(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

func kindOf(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	for suffix, kind := range map[string]string{
		"5-hour":  "session",
		"5h":      "session",
		"session": "session",
		"daily":   "daily",
		"weekly":  "weekly",
		"monthly": "billing",
	} {
		if strings.HasSuffix(l, suffix) {
			return kind
		}
	}
	return ""
}

func parseReset(value *string) (*time.Time, error) {
	if value == nil || *value == "" {
		return nil, nil
	}
	if parsed, err := time.Parse(time.RFC3339, *value); err == nil {
		u := parsed.UTC()
		return &u, nil
	}
	if parsed, err := time.ParseInLocation("2006-01-02", *value, time.Local); err == nil {
		u := parsed.UTC()
		return &u, nil
	}
	return nil, fmt.Errorf("parse resets_at: unsupported date format")
}
