package usage

import (
	"maps"
	"slices"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

// DayUpdates handles a stream in which many devices report the same date.
// Keep totals excluding that date and add each new report to the fixed base.
// Subtracting previous reports would accumulate rounding errors and leave
// client keys behind when a correction removes the last record of a client.
type DayUpdates struct {
	date  string
	nodes []hubstore.NodeSnapshot
	base  *Stats
}

// Build takes ownership of the snapshot's node slice. An empty date denotes
// a full snapshot, membership change or correction covering several dates.
func (u *DayUpdates) Build(s hubstore.StreamSnapshot, now time.Time, date string, unchanged *Stats) *Stats {
	today := now.Format(time.DateOnly)
	if unchanged != nil && unchanged.Details.day == today {
		stats := buildStats(s.HubID, s.Nodes, s.Limits, now, unchanged)
		stats.Details.hubs = hosts(s)
		return stats
	}
	if date == "" {
		*u = DayUpdates{}
		return BuildStatsFromSnapshot(s, now)
	}
	if u.date != date || u.base.Details.day != today {
		u.date = date
		u.nodes = slices.Clone(s.Nodes)
		for i := range u.nodes {
			n := &u.nodes[i]
			n.Days = maps.Clone(n.Days)
			delete(n.Days, date)
		}
		u.base = buildStats(s.HubID, u.nodes, hubstore.Limits{}, now, nil)
	}
	// Rebuild only metadata, then merge the changed date in device order.
	result := buildStats(s.HubID, s.Nodes, s.Limits, now, u.base)
	result.Details.hubs = hosts(s)
	parts := make(map[string]hubstore.DailyUsage)
	point := DayPoint{Date: date}
	for i, n := range s.Nodes {
		day, ok := n.Days[date]
		if !ok {
			continue
		}
		parts[n.NodeID] = day
		tokens := fromStoreTokens(day.Tokens)
		point.Tokens = addTokenBreakdown(point.Tokens, tokens)
		point.CostUSD += day.CostUSD
		if len(day.Clients) > 0 {
			// Only the periods that gain attribution need writable maps.
			detachClients(&result.Periods.AllTime, u.base.Periods.AllTime)
			if strings.HasPrefix(date, today[:7]) {
				detachClients(&result.Periods.Month, u.base.Periods.Month)
			}
		}
		addDay(&result.Periods, &result.Details.Nodes[i], today, date, day, tokens)
	}
	daily := u.base.Details.Daily
	at, _ := slices.BinarySearchFunc(daily, date, func(d DayPoint, date string) int { return strings.Compare(d.Date, date) })
	points := make([]DayPoint, len(daily)+1)
	copy(points, daily[:at])
	points[at] = point
	copy(points[at+1:], daily[at:])
	result.Details.Daily = points
	result.Details.history = newHistory(u.nodes, date, parts)
	return result
}

func detachClients(period *Period, base Period) {
	if base.ClientBreakdown != nil && period.ClientBreakdown == base.ClientBreakdown {
		period.ClientBreakdown = &ClientBreakdown{Clients: maps.Clone(base.Clients), ClientCosts: maps.Clone(base.ClientCosts)}
	}
}
