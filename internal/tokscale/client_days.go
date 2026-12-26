package tokscale

import (
	"maps"

	"token-monitor-turzx/internal/hubstore"
)

// ClientDays indexes the last graph by client, then date. Model maps are
// shared with the immutable daily totals. The empty client holds unattributed days.
type ClientDays map[string]map[string]hubstore.DailyUsage

func IndexDays(days map[string]hubstore.DailyUsage) ClientDays {
	// Allocate for the dates actually reported by each client. Histories
	// with many intermittent clients can be much sparser than the full graph.
	counts := make(map[string]int)
	for _, day := range days {
		if len(day.Clients) == 0 {
			counts[""]++
		}
		for client := range day.Clients {
			counts[client]++
		}
	}
	index := make(ClientDays, len(counts))
	for client, count := range counts {
		index[client] = make(map[string]hubstore.DailyUsage, count)
	}
	for date, day := range days {
		if len(day.Clients) == 0 {
			index[""][date] = day
		}
		for client, part := range day.Clients {
			index[client][date] = hubstore.DailyUsage{Tokens: part.Tokens, CostUSD: part.CostUSD, Models: day.ClientModels[client]}
		}
	}
	return index
}

// Replace applies a rescan, including dates that disappeared. Rebuild only
// affected dates, retaining the previous totals for readers and publish retries.
func (index ClientDays) Replace(previous map[string]hubstore.DailyUsage, partial ClientDays, targets []string, since string) map[string]hubstore.DailyUsage {
	changed := make(map[string]struct{})
	for _, client := range targets {
		days := index[client]
		if days == nil {
			days = make(map[string]hubstore.DailyUsage)
			index[client] = days
		}
		for date := range days {
			if date >= since {
				if _, ok := partial[client][date]; !ok {
					delete(days, date)
					changed[date] = struct{}{}
				}
			}
		}
		for date, part := range partial[client] {
			if date < since {
				continue
			}
			if old, ok := days[date]; ok && old.Equal(part) {
				continue
			}
			days[date] = part
			changed[date] = struct{}{}
		}
	}
	if len(changed) == 0 {
		return previous
	}
	next := maps.Clone(previous)
	for date := range changed {
		day, found := index.merge(date)
		if found {
			next[date] = day
		} else {
			delete(next, date)
		}
	}
	return next
}

func (index ClientDays) merge(date string) (hubstore.DailyUsage, bool) {
	var day hubstore.DailyUsage
	found := false
	for client, days := range index {
		part, ok := days[date]
		if !ok {
			continue
		}
		found = true
		addCounts(&day.Tokens, part.Tokens)
		day.CostUSD += part.CostUSD
		if client != "" {
			if day.Clients == nil {
				day.Clients = make(map[string]hubstore.Breakdown)
			}
			day.Clients[client] = hubstore.Breakdown{Tokens: part.Tokens, CostUSD: part.CostUSD}
		}
		if len(part.Models) == 0 {
			continue
		}
		if day.Models == nil {
			day.Models = make(map[string]hubstore.Breakdown)
		}
		for model, usage := range part.Models {
			total := day.Models[model]
			addCounts(&total.Tokens, usage.Tokens)
			total.CostUSD += usage.CostUSD
			day.Models[model] = total
		}
		if client != "" {
			if day.ClientModels == nil {
				day.ClientModels = make(map[string]map[string]hubstore.Breakdown)
			}
			day.ClientModels[client] = part.Models
		}
	}
	return day, found
}

func addCounts(dst *hubstore.TokenCounts, n hubstore.TokenCounts) {
	dst.Input += n.Input
	dst.Output += n.Output
	dst.CacheRead += n.CacheRead
	dst.CacheWrite += n.CacheWrite
	dst.Reasoning += n.Reasoning
	dst.Unclassified += n.Unclassified
}
