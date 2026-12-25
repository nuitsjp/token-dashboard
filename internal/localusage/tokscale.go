package localusage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/usage"
)

type contribution struct {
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
}

type graph struct {
	Summary struct {
		Clients []string `json:"clients"`
	} `json:"summary"`
	Contributions []contribution `json:"contributions"`
}

type metric struct {
	Label            string   `json:"label"`
	UsedPercent      *float64 `json:"used_percent"`
	RemainingPercent *float64 `json:"remaining_percent"`
	ResetsAt         *string  `json:"resets_at"`
}

type account struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type provider struct {
	Provider string   `json:"provider"`
	Account  *account `json:"account"`
	Plan     string   `json:"plan"`
	Email    string   `json:"email"`
	Metrics  []metric `json:"metrics"`
}

func accountLabelOf(email string, acct *account) string {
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

type scanPath struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

type clients struct {
	Clients []struct {
		Client          string     `json:"client"`
		SessionsPath    string     `json:"sessionsPath"`
		AdditionalPaths []scanPath `json:"additionalPaths"`
		HeadlessPaths   []scanPath `json:"headlessPaths"`
		LegacyPaths     []scanPath `json:"legacyPaths"`
	} `json:"clients"`
}

type cursorOutcome int

const (
	cursorSynced cursorOutcome = iota
	// cursorUnused means no Cursor account is signed in.
	cursorUnused
	// cursorExpired means the saved session no longer works.
	cursorExpired
	// cursorFailed is any other failure, such as a network error.
	cursorFailed
)

// readPeriods reads Today, Month and All from the daily totals of one graph run,
// along with daily details and the tools that have usage.
func (r *Reader) readPeriods(ctx context.Context) (usage.Periods, map[string]hubstore.DailyUsage, []string, error) {
	return r.readGraph(ctx, "graph", "--no-spinner")
}
func (r *Reader) readGraph(ctx context.Context, args ...string) (usage.Periods, map[string]hubstore.DailyUsage, []string, error) {
	output, err := r.run(ctx, args...)
	if err != nil {
		return usage.Periods{}, nil, nil, err
	}
	return parseGraphBytes(output)
}

func parseGraphBytes(output []byte) (usage.Periods, map[string]hubstore.DailyUsage, []string, error) {
	var g graph
	if err := json.Unmarshal(output, &g); err != nil {
		return usage.Periods{}, nil, nil, fmt.Errorf("parse graph: %w", err)
	}
	return convertGraph(g, time.Now()), convertGraphDays(g), g.Summary.Clients, nil
}

func parseGraphByClientBytes(output []byte) (map[string]hubstore.DailyUsage, map[string]map[string]hubstore.DailyUsage, []string, error) {
	var g graph
	if err := json.Unmarshal(output, &g); err != nil {
		return nil, nil, nil, fmt.Errorf("parse graph: %w", err)
	}
	days := convertGraphDays(g)
	byClient := make(map[string]map[string]hubstore.DailyUsage)
	for i := range g.Contributions {
		c := &g.Contributions[i]
		if c.Date == "" {
			continue
		}
		if len(c.Clients) == 0 {
			cDays := byClient[""]
			if cDays == nil {
				cDays = make(map[string]hubstore.DailyUsage)
				byClient[""] = cDays
			}
			cDays[c.Date] = days[c.Date]
			continue
		}
		for _, item := range c.Clients {
			if item.Client == "" {
				continue
			}
			var tc hubstore.TokenCounts
			if item.Tokens != nil {
				tc = hubstore.TokenCounts{
					Input:      item.Tokens.Input,
					Output:     item.Tokens.Output,
					CacheRead:  item.Tokens.CacheRead,
					CacheWrite: item.Tokens.CacheWrite,
					Reasoning:  item.Tokens.Reasoning,
				}
			}
			var cost float64
			if item.Cost != nil {
				cost = *item.Cost
			}
			cDays := byClient[item.Client]
			if cDays == nil {
				cDays = make(map[string]hubstore.DailyUsage)
				byClient[item.Client] = cDays
			}
			cd := cDays[c.Date]
			cd.Tokens.Input += tc.Input
			cd.Tokens.Output += tc.Output
			cd.Tokens.CacheRead += tc.CacheRead
			cd.Tokens.CacheWrite += tc.CacheWrite
			cd.Tokens.Reasoning += tc.Reasoning
			cd.CostUSD += cost
			if cd.Clients == nil {
				cd.Clients = make(map[string]hubstore.Breakdown, 1)
			}
			cb := cd.Clients[item.Client]
			cb.Tokens.Input += tc.Input
			cb.Tokens.Output += tc.Output
			cb.Tokens.CacheRead += tc.CacheRead
			cb.Tokens.CacheWrite += tc.CacheWrite
			cb.Tokens.Reasoning += tc.Reasoning
			cb.CostUSD += cost
			cd.Clients[item.Client] = cb
			if item.ModelID != "" {
				if cd.Models == nil {
					cd.Models = make(map[string]hubstore.Breakdown)
				}
				mb := cd.Models[item.ModelID]
				mb.Tokens.Input += tc.Input
				mb.Tokens.Output += tc.Output
				mb.Tokens.CacheRead += tc.CacheRead
				mb.Tokens.CacheWrite += tc.CacheWrite
				mb.Tokens.Reasoning += tc.Reasoning
				mb.CostUSD += cost
				cd.Models[item.ModelID] = mb
			}
			cDays[c.Date] = cd
		}
	}
	return days, byClient, g.Summary.Clients, nil
}

func mergeClientDays(byClient map[string]map[string]hubstore.DailyUsage) map[string]hubstore.DailyUsage {
	days := make(map[string]hubstore.DailyUsage)
	for client, clientDays := range byClient {
		for date, cd := range clientDays {
			day := days[date]
			day.Tokens.Input += cd.Tokens.Input
			day.Tokens.Output += cd.Tokens.Output
			day.Tokens.CacheRead += cd.Tokens.CacheRead
			day.Tokens.CacheWrite += cd.Tokens.CacheWrite
			day.Tokens.Reasoning += cd.Tokens.Reasoning
			day.CostUSD += cd.CostUSD
			if len(cd.Clients) > 0 {
				if day.Clients == nil {
					day.Clients = make(map[string]hubstore.Breakdown)
				}
				for k, v := range cd.Clients {
					cur := day.Clients[k]
					cur.Tokens.Input += v.Tokens.Input
					cur.Tokens.Output += v.Tokens.Output
					cur.Tokens.CacheRead += v.Tokens.CacheRead
					cur.Tokens.CacheWrite += v.Tokens.CacheWrite
					cur.Tokens.Reasoning += v.Tokens.Reasoning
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
					cur.Tokens.Input += v.Tokens.Input
					cur.Tokens.Output += v.Tokens.Output
					cur.Tokens.CacheRead += v.Tokens.CacheRead
					cur.Tokens.CacheWrite += v.Tokens.CacheWrite
					cur.Tokens.Reasoning += v.Tokens.Reasoning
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

func periodsFromDays(days map[string]hubstore.DailyUsage, now time.Time) usage.Periods {
	today := now.Format(time.DateOnly)
	month := today[:len("2006-01-")]
	var periods usage.Periods
	add := func(total *usage.Period, d hubstore.DailyUsage) {
		total.TotalTokens += d.Tokens.Input + d.Tokens.Output + d.Tokens.CacheRead + d.Tokens.CacheWrite
		total.CostUSD += d.CostUSD
		if len(d.Clients) > 0 {
			if total.ClientBreakdown == nil {
				total.ClientBreakdown = &usage.ClientBreakdown{Clients: map[string]int64{}, ClientCosts: map[string]float64{}}
			}
			for cl, b := range d.Clients {
				total.Clients[cl] += b.Tokens.Input + b.Tokens.Output + b.Tokens.CacheRead + b.Tokens.CacheWrite
				total.ClientCosts[cl] += b.CostUSD
			}
		}
	}
	for date, d := range days {
		add(&periods.AllTime, d)
		if strings.HasPrefix(date, month) {
			add(&periods.Month, d)
		}
		if date == today {
			add(&periods.Today, d)
		}
	}
	return periods
}

func convertGraphDays(g graph) map[string]hubstore.DailyUsage {
	days := make(map[string]hubstore.DailyUsage, len(g.Contributions))
	for i := range g.Contributions {
		c := &g.Contributions[i]
		if c.Date == "" {
			continue
		}
		day := hubstore.DailyUsage{
			Tokens: hubstore.TokenCounts{
				Input:      c.TokenBreakdown.Input,
				Output:     c.TokenBreakdown.Output,
				CacheRead:  c.TokenBreakdown.CacheRead,
				CacheWrite: c.TokenBreakdown.CacheWrite,
				Reasoning:  c.TokenBreakdown.Reasoning,
			},
			CostUSD: c.Totals.Cost,
		}
		if len(c.Clients) > 0 {
			clients := make(map[string]hubstore.Breakdown)
			models := make(map[string]hubstore.Breakdown)
			clientModels := make(map[string]map[string]hubstore.Breakdown)
			for _, item := range c.Clients {
				var tc hubstore.TokenCounts
				if item.Tokens != nil {
					tc = hubstore.TokenCounts{
						Input:      item.Tokens.Input,
						Output:     item.Tokens.Output,
						CacheRead:  item.Tokens.CacheRead,
						CacheWrite: item.Tokens.CacheWrite,
						Reasoning:  item.Tokens.Reasoning,
					}
				}
				var cost float64
				if item.Cost != nil {
					cost = *item.Cost
				}
				if item.Client != "" {
					cur := clients[item.Client]
					cur.Tokens.Input += tc.Input
					cur.Tokens.Output += tc.Output
					cur.Tokens.CacheRead += tc.CacheRead
					cur.Tokens.CacheWrite += tc.CacheWrite
					cur.Tokens.Reasoning += tc.Reasoning
					cur.CostUSD += cost
					clients[item.Client] = cur
				}
				if item.ModelID != "" {
					cur := models[item.ModelID]
					cur.Tokens.Input += tc.Input
					cur.Tokens.Output += tc.Output
					cur.Tokens.CacheRead += tc.CacheRead
					cur.Tokens.CacheWrite += tc.CacheWrite
					cur.Tokens.Reasoning += tc.Reasoning
					cur.CostUSD += cost
					models[item.ModelID] = cur
				}
				if item.Client != "" && item.ModelID != "" {
					byModel := clientModels[item.Client]
					if byModel == nil {
						byModel = make(map[string]hubstore.Breakdown)
						clientModels[item.Client] = byModel
					}
					cur := byModel[item.ModelID]
					cur.Tokens.Input += tc.Input
					cur.Tokens.Output += tc.Output
					cur.Tokens.CacheRead += tc.CacheRead
					cur.Tokens.CacheWrite += tc.CacheWrite
					cur.Tokens.Reasoning += tc.Reasoning
					cur.CostUSD += cost
					byModel[item.ModelID] = cur
				}
			}
			if len(clients) > 0 {
				day.Clients = clients
			}
			if len(models) > 0 {
				day.Models = models
			}
			if len(clientModels) > 0 {
				day.ClientModels = clientModels
			}
		}
		days[c.Date] = day
	}
	return days
}

// convertGraph sums the days of now's date and month in now's time zone, the same as tokscale.
// The tokens leave out reasoning, as the Hub does.
func convertGraph(g graph, now time.Time) usage.Periods {
	today := now.Format("2006-01-02")
	month := today[:len("2006-01-")]
	var periods usage.Periods
	addContribution := func(total *usage.Period, c *contribution) {
		b := c.TokenBreakdown
		total.TotalTokens += b.Input + b.Output + b.CacheRead + b.CacheWrite
		total.CostUSD += c.Totals.Cost
		if len(c.Clients) > 0 {
			if total.ClientBreakdown == nil {
				total.ClientBreakdown = &usage.ClientBreakdown{Clients: map[string]int64{}, ClientCosts: map[string]float64{}}
			}
			for _, client := range c.Clients {
				if client.Client == "" {
					continue
				}
				if t := client.Tokens; t != nil {
					total.Clients[client.Client] += t.Input + t.Output + t.CacheRead + t.CacheWrite
				}
				if client.Cost != nil {
					total.ClientCosts[client.Client] += *client.Cost
				}
			}
		}
	}
	for i := range g.Contributions {
		c := &g.Contributions[i]
		addContribution(&periods.AllTime, c)
		if strings.HasPrefix(c.Date, month) {
			addContribution(&periods.Month, c)
		}
		if c.Date == today {
			addContribution(&periods.Today, c)
		}
	}
	return periods
}

func (r *Reader) readLimits(ctx context.Context) (usage.Limits, error) {
	output, err := r.run(ctx, "usage", "--json")
	if err != nil {
		return usage.Limits{}, err
	}
	var providers []provider
	if err := json.Unmarshal(output, &providers); err != nil {
		return usage.Limits{}, fmt.Errorf("parse usage limits: %w", err)
	}
	return convertProviders(providers)
}

// syncCursor syncs the Cursor usage cache. The command exits with 0 even when the sync fails,
// so the outcome comes from its JSON. A partial sync is cursorSynced with an error.
func (r *Reader) syncCursor(ctx context.Context) (cursorOutcome, error) {
	output, err := r.run(ctx, "cursor", "sync", "--json")
	if err != nil {
		return cursorFailed, err
	}
	var sync struct {
		Synced bool    `json:"synced"`
		Error  *string `json:"error"`
	}
	if err := json.Unmarshal(output, &sync); err != nil {
		return cursorFailed, fmt.Errorf("parse cursor sync: %w", err)
	}
	var cause error
	if sync.Error != nil {
		cause = errors.New(*sync.Error)
	}
	switch {
	case sync.Synced:
		return cursorSynced, cause
	case cause == nil:
		return cursorFailed, errors.New("cursor sync failed")
	case *sync.Error == "Not authenticated":
		return cursorUnused, cause
	case strings.Contains(*sync.Error, "Cursor session expired"):
		return cursorExpired, cause
	default:
		return cursorFailed, cause
	}
}

// Sync jobs signal their own cache changes. Keep watching the directly read
// antigravity-cli and antigravity-extension databases.
func (r *Reader) watchPaths(ctx context.Context) ([]string, map[string][]string, error) {
	output, err := r.run(ctx, "clients", "--json")
	if err != nil {
		return nil, nil, err
	}
	var c clients
	if err := json.Unmarshal(output, &c); err != nil {
		return nil, nil, fmt.Errorf("parse clients: %w", err)
	}
	var paths []string
	seen := map[string]bool{}
	byClient := map[string][]string{}
	for _, client := range c.Clients {
		if client.Client == "cursor" || client.Client == "antigravity" {
			continue
		}
		candidates := []string{client.SessionsPath}
		for _, list := range [][]scanPath{client.AdditionalPaths, client.HeadlessPaths, client.LegacyPaths} {
			for _, p := range list {
				candidates = append(candidates, p.Path)
			}
		}
		clientSeen := map[string]bool{}
		for _, path := range candidates {
			if path == "" {
				continue
			}
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				if !seen[path] {
					seen[path] = true
					paths = append(paths, path)
				}
				if client.Client != "" && !clientSeen[path] {
					clientSeen[path] = true
					byClient[client.Client] = append(byClient[client.Client], path)
				}
			}
		}
	}
	return paths, byClient, nil
}

func convertProviders(providers []provider) (usage.Limits, error) {
	out := usage.Limits{Providers: make([]usage.Provider, 0, len(providers))}
	for _, p := range providers {
		converted := usage.Provider{
			Provider:     p.Provider,
			PlanLabel:    p.Plan,
			AccountLabel: accountLabelOf(p.Email, p.Account),
			Windows:      make([]usage.Window, 0, len(p.Metrics)),
		}
		for _, m := range p.Metrics {
			reset, err := parseReset(m.ResetsAt)
			if err != nil {
				return usage.Limits{}, err
			}
			converted.Windows = append(converted.Windows, usage.Window{
				Kind:             kindOf(m.Label),
				Label:            m.Label,
				ShowMeter:        m.UsedPercent != nil || m.RemainingPercent != nil,
				UsedPercent:      m.UsedPercent,
				RemainingPercent: m.RemainingPercent,
				ResetsAt:         reset,
			})
		}
		out.Providers = append(out.Providers, converted)
	}
	return out, nil
}

// kindOf is the window kind named by the last word of a tokscale label, so that the display can look
// up the window length like it does for the Hub. Other labels have no kind.
func kindOf(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	for suffix, kind := range map[string]string{"5-hour": "session", "5h": "session", "session": "session", "daily": "daily", "weekly": "weekly", "monthly": "billing"} {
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
		return &parsed, nil
	}
	if parsed, err := time.ParseInLocation("2006-01-02", *value, time.Local); err == nil {
		return &parsed, nil
	}
	return nil, fmt.Errorf("parse resets_at: unsupported date format")
}
