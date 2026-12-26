package usage

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

type part struct {
	kind        int
	tool, model string
	input       int64
	cost        float64
}

func split(day hubstore.DailyUsage) []part {
	var out []part
	splitDay(day, func(kind int, tool, model string, b hubstore.Breakdown) {
		out = append(out, part{kind, tool, model, b.Tokens.Input, b.CostUSD})
	})
	return out
}

func in(input int64, cost float64) hubstore.Breakdown {
	return hubstore.Breakdown{Tokens: hubstore.TokenCounts{Input: input}, CostUSD: cost}
}

type entries = map[string]hubstore.Breakdown

func day(input int64, cost float64, clients, models entries) hubstore.DailyUsage {
	b := in(input, cost)
	return hubstore.DailyUsage{Tokens: b.Tokens, CostUSD: b.CostUSD, Clients: clients, Models: models}
}

func TestSplitDayByToolAndModel(t *testing.T) {
	recorded := day(100, 10, entries{"cursor": in(40, 4), "claude": in(50, 5)}, entries{"shared": in(85, 8.5)})
	recorded.ClientModels = map[string]entries{"cursor": {"shared": in(40, 4)}, "claude": {"shared": in(45, 4.5)}}
	for name, test := range map[string]struct {
		day  hubstore.DailyUsage
		want []part
	}{
		"recorded, with usage that names no model or tool": {recorded, []part{
			{bothRow, "claude", "shared", 45, 4.5}, {bothRow, "claude", "", 5, .5}, {bothRow, "cursor", "shared", 40, 4}, {bothRow, "", "", 10, 1},
		}},
		"one assignment fits": {day(60, 6, entries{"a": in(35, 3.5), "b": in(25, 2.5), "idle": {}}, entries{"x": in(30, 3), "y": in(25, 2.5), "z": in(5, .5), "none": {}}), []part{
			{bothRow, "a", "x", 30, 3}, {bothRow, "a", "z", 5, .5}, {bothRow, "b", "y", 25, 2.5},
		}},
		"two assignments fit": {day(20, 2, entries{"a": in(10, 1), "b": in(10, 1)}, entries{"x": in(10, 1), "y": in(10, 1)}), []part{
			{toolRow, "a", "", 10, 1}, {toolRow, "b", "", 10, 1}, {modelRow, "", "x", 10, 1}, {modelRow, "", "y", 10, 1},
		}},
		"a model is shared by two tools": {day(20, 2, entries{"a": in(10, 1), "b": in(10, 1)}, entries{"x": in(20, 2)}), []part{
			{toolRow, "a", "", 10, 1}, {toolRow, "b", "", 10, 1}, {modelRow, "", "x", 20, 2},
		}},
		"no model reported": {day(12, 2, entries{"a": in(10, 1)}, nil), []part{
			{toolRow, "a", "", 10, 1}, {toolRow, "", "", 2, 1}, {modelRow, "", "", 12, 2},
		}},
		"totals only":  {day(7, 1, nil, nil), []part{{bothRow, "", "", 7, 1}}},
		"nothing used": {hubstore.DailyUsage{}, nil},
	} {
		if got := split(test.day); !slices.EqualFunc(got, test.want, func(a, b part) bool {
			d := a.cost - b.cost
			a.cost, b.cost = 0, 0
			return a == b && d < 1e-9 && d > -1e-9
		}) {
			t.Errorf("%s:\ngot  %v\nwant %v", name, got, test.want)
		}
	}
}

func TestSplitDayGivesUpQuicklyOnAnAmbiguousDay(t *testing.T) {
	// Distinct even amounts and one odd half leave no solution, but many partial ones.
	models, clients := entries{}, entries{}
	total := int64(0)
	for i := int64(0); i < 40; i++ {
		models[string(rune('A'+i))] = in(1000+2*i, 0)
		total += 1000 + 2*i
	}
	clients["a"], clients["b"] = in(total/2+1-total/2%2, 0), in(total-total/2-1+total/2%2, 0)
	start := time.Now()
	if got := assignModels(clients, models); got != nil {
		t.Fatalf("unexpected assignment: %v", got)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("took %v", took)
	}
}

func TestHistoryIndexesNames(t *testing.T) {
	record := day(3, 1, entries{"a": in(3, 1)}, entries{"x": in(3, 1)})
	d := BuildStatsFromHub("hub", []hubstore.NodeSnapshot{
		{NodeID: "two", Days: map[string]hubstore.DailyUsage{"2026-12-02": record, "2026-12-01": day(5, 1, nil, nil)}},
		{NodeID: "one", Days: map[string]hubstore.DailyUsage{"2026-12-02": record}},
	}, hubstore.Limits{}, time.Now()).Details
	want := &History{
		Dates: []string{"2026-12-02", "2026-12-01"}, Devices: []string{"one", "two"}, Tools: []string{"a"}, Models: []string{"x"},
		Rows: [][12]float64{
			{0, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 1},
			{1, 1, -1, -1, 0, 5, 0, 0, 0, 0, 0, 1},
			{0, 1, 0, 0, 0, 3, 0, 0, 0, 0, 0, 1},
		},
	}
	if got := d.History(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if (*Details)(nil).History() != nil {
		t.Fatal("history without details")
	}
}
