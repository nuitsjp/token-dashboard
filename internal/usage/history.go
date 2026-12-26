package usage

import (
	"cmp"
	"crypto/rand"
	"slices"
	"sync"

	"token-monitor-turzx/internal/hubstore"
)

// History is the daily usage of every device as one compact table, small enough to send
// whole so that the dashboard can filter and regroup it without another request.
type History struct {
	Dates   []string `json:"dates"`
	Devices []string `json:"devices"`
	Tools   []string `json:"tools"`
	Models  []string `json:"models"`
	// Rows hold indexes of the date, device, tool and model, the kind of row, the six token
	// counts (input, output, cache read, cache write, reasoning, unclassified) and the cost.
	// A tool or model of -1 was not reported.
	Rows [][12]float64 `json:"rows"`
}

const (
	// bothRow belongs to one tool and one model.
	bothRow = iota
	// toolRow and modelRow describe the same usage twice, once by tool and once by model,
	// when the record does not tell which tool used which model.
	toolRow
	modelRow
)

type index struct {
	names []string
	at    map[string]int
}

func (x *index) of(name string) float64 {
	if name == "" {
		return -1
	}
	i, ok := x.at[name]
	if !ok {
		if x.at == nil {
			x.at = make(map[string]int)
		}
		i = len(x.names)
		x.at[name] = i
		x.names = append(x.names, name)
	}
	return float64(i)
}

// Shared across liveness and limit updates. The once function releases its
// reference to the source maps as soon as the table has been built.
type historyTable struct {
	version string
	get     func() *History
}

// HistoryVersion identifies the table independently of liveness or quota changes.
func (d *Details) HistoryVersion() string {
	if d == nil || d.history == nil {
		return ""
	}
	return d.history.version
}

// History returns the immutable table for this generation.
func (d *Details) History() *History {
	if d == nil || d.history == nil {
		return nil
	}
	return d.history.get()
}

// The changed day is kept separately so previous views stay readable while
// later updates replace that same day. The rest of the year remains shared.
func newHistory(nodes []hubstore.NodeSnapshot, date string, changed map[string]hubstore.DailyUsage) *historyTable {
	return &historyTable{version: rand.Text(), get: sync.OnceValue(func() *History { return buildHistory(nodes, date, changed) })}
}

func buildHistory(nodes []hubstore.NodeSnapshot, updated string, changed map[string]hubstore.DailyUsage) *History {
	count := len(changed)
	for _, n := range nodes {
		count += len(n.Days)
	}
	h := &History{Dates: []string{}, Devices: make([]string, 0, len(nodes)), Tools: []string{}, Models: []string{}, Rows: make([][12]float64, 0, count)}
	var dates, tools, models index
	var keys []string
	for device, node := range nodes {
		h.Devices = append(h.Devices, node.NodeID)
		keys = keys[:0]
		for date := range node.Days {
			keys = append(keys, date)
		}
		part, ok := changed[node.NodeID]
		if ok {
			keys = append(keys, updated)
		}
		slices.Sort(keys)
		for _, date := range keys {
			day := node.Days[date]
			if ok && date == updated {
				day = part
			}
			splitDay(day, func(kind int, tool, model string, b hubstore.Breakdown) {
				t := b.Tokens
				h.Rows = append(h.Rows, [12]float64{
					dates.of(date), float64(device), tools.of(tool), models.of(model), float64(kind),
					float64(t.Input), float64(t.Output), float64(t.CacheRead), float64(t.CacheWrite), float64(t.Reasoning), float64(t.Unclassified),
					b.CostUSD,
				})
			})
		}
	}
	h.Dates = append(h.Dates, dates.names...)
	h.Tools = append(h.Tools, tools.names...)
	h.Models = append(h.Models, models.names...)
	return h
}

func sortedNames[V any](items map[string]V, scratch []string) []string {
	names := scratch[:0]
	for name := range items {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// splitDay emits the usage of a day by tool and model. The rows of either view add up to the day.
func splitDay(day hubstore.DailyUsage, emit func(kind int, tool, model string, b hubstore.Breakdown)) {
	var toolNames, modelNames [4]string
	total := hubstore.Breakdown{Tokens: day.Tokens, CostUSD: day.CostUSD}
	byTool := day.ClientModels
	if len(byTool) == 0 {
		byTool = assignModels(day.Clients, day.Models)
	}
	if len(byTool) > 0 || len(day.Clients) == 0 && len(day.Models) == 0 {
		rest := total
		for _, tool := range sortedNames(day.Clients, toolNames[:]) {
			toolRest := day.Clients[tool]
			rest = subtract(rest, toolRest)
			for _, model := range sortedNames(byTool[tool], modelNames[:]) {
				emit(bothRow, tool, model, byTool[tool][model])
				toolRest = subtract(toolRest, byTool[tool][model])
			}
			if !negligible(toolRest) {
				emit(bothRow, tool, "", toolRest)
			}
		}
		if !negligible(rest) {
			emit(bothRow, "", "", rest)
		}
		return
	}
	rest := total
	for _, tool := range sortedNames(day.Clients, toolNames[:]) {
		emit(toolRow, tool, "", day.Clients[tool])
		rest = subtract(rest, day.Clients[tool])
	}
	if !negligible(rest) {
		emit(toolRow, "", "", rest)
	}
	rest = total
	for _, model := range sortedNames(day.Models, modelNames[:]) {
		emit(modelRow, "", model, day.Models[model])
		rest = subtract(rest, day.Models[model])
	}
	if !negligible(rest) {
		emit(modelRow, "", "", rest)
	}
}

func subtract(a, b hubstore.Breakdown) hubstore.Breakdown {
	x, y := a.Tokens, b.Tokens
	return hubstore.Breakdown{CostUSD: max(0, a.CostUSD-b.CostUSD), Tokens: hubstore.TokenCounts{
		Input: max(0, x.Input-y.Input), Output: max(0, x.Output-y.Output),
		CacheRead: max(0, x.CacheRead-y.CacheRead), CacheWrite: max(0, x.CacheWrite-y.CacheWrite),
		Reasoning: max(0, x.Reasoning-y.Reasoning), Unclassified: max(0, x.Unclassified-y.Unclassified),
	}}
}

// negligible ignores the rounding of costs that were summed in a different order.
func negligible(b hubstore.Breakdown) bool {
	return b.Tokens == hubstore.TokenCounts{} && b.CostUSD < 0.01
}

// assignModels recovers which tool used each model on a day recorded without ClientModels.
// Every model must belong to one tool, and all six token counts of every tool must match
// exactly. It returns nil unless exactly one assignment fits, so nothing is estimated.
func assignModels(clients, models map[string]hubstore.Breakdown) map[string]map[string]hubstore.Breakdown {
	type entry struct {
		name  string
		usage hubstore.Breakdown
	}
	entries := func(from map[string]hubstore.Breakdown) []entry {
		var out []entry
		for name, b := range from {
			if (b != hubstore.Breakdown{}) {
				out = append(out, entry{name, b})
			}
		}
		// The largest amounts fit in the fewest places.
		slices.SortFunc(out, func(a, b entry) int {
			return cmp.Or(cmp.Compare(fromStoreTokens(b.usage.Tokens).Total(), fromStoreTokens(a.usage.Tokens).Total()), cmp.Compare(a.name, b.name))
		})
		return out
	}
	tools, parts := entries(clients), entries(models)
	if len(tools) == 0 || len(parts) == 0 {
		return nil
	}
	var difference hubstore.TokenCounts
	add := func(t *hubstore.TokenCounts, n hubstore.TokenCounts, sign int64) {
		t.Input += sign * n.Input
		t.Output += sign * n.Output
		t.CacheRead += sign * n.CacheRead
		t.CacheWrite += sign * n.CacheWrite
		t.Reasoning += sign * n.Reasoning
		t.Unclassified += sign * n.Unclassified
	}
	for _, t := range tools {
		add(&difference, t.usage.Tokens, 1)
	}
	for _, m := range parts {
		add(&difference, m.usage.Tokens, -1)
	}
	if (difference != hubstore.TokenCounts{}) {
		return nil
	}
	current, found := make([]int, len(parts)), []int(nil)
	solutions, steps := 0, 0
	const maxSteps = 10_000 // Real days need a few dozen. Give up on a pathological one.
	var place func(i int)
	place = func(i int) {
		if i == len(parts) {
			solutions++
			found = slices.Clone(current)
			return
		}
		n := parts[i].usage.Tokens
		for t := range tools {
			left := &tools[t].usage.Tokens
			if n.Input > left.Input || n.Output > left.Output || n.CacheRead > left.CacheRead ||
				n.CacheWrite > left.CacheWrite || n.Reasoning > left.Reasoning || n.Unclassified > left.Unclassified {
				continue
			}
			if steps++; solutions > 1 || steps > maxSteps {
				return
			}
			current[i] = t
			add(left, n, -1)
			place(i + 1)
			add(left, n, 1)
		}
	}
	place(0)
	if solutions != 1 || steps > maxSteps {
		return nil
	}
	out := make(map[string]map[string]hubstore.Breakdown, len(tools))
	for i, t := range found {
		name := tools[t].name
		if out[name] == nil {
			out[name] = make(map[string]hubstore.Breakdown)
		}
		out[name][parts[i].name] = parts[i].usage
	}
	return out
}
