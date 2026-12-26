package tokscale

import (
	"testing"

	"token-monitor-turzx/internal/hubstore"
)

func TestRescanReplacesOnlyTargetDatesAndPreservesPriorReaders(t *testing.T) {
	const old, yesterday, today = "2026-01-01", "2026-01-02", "2026-01-03"
	part := func(n int64) hubstore.DailyUsage {
		tokens := hubstore.TokenCounts{Input: n}
		return hubstore.DailyUsage{Tokens: tokens, Models: map[string]hubstore.Breakdown{"shared": {Tokens: tokens}}}
	}
	index := ClientDays{"a": {old: part(1), yesterday: part(2), today: part(3)}, "b": {today: part(4)}}
	previous := map[string]hubstore.DailyUsage{old: part(1), yesterday: part(2), today: part(7)}
	changed := index.Replace(previous, ClientDays{"a": {old: part(99), today: part(5)}}, []string{"a"}, yesterday)
	if len(changed) != 2 || changed[old].Tokens.Input != 1 || changed[today].Tokens.Input != 9 || changed[today].Models["shared"].Tokens.Input != 9 ||
		changed[today].ClientModels["b"]["shared"].Tokens.Input != 4 || previous[today].Tokens.Input != 7 || previous[yesterday].Tokens.Input != 2 {
		t.Fatalf("rescan corrupted daily usage: %+v / %+v", changed, previous)
	}
	next := index.Replace(changed, nil, []string{"a"}, today)
	if next[today].Tokens.Input != 4 || changed[today].Tokens.Input != 9 {
		t.Fatal("removing a missing client also removed another client's data")
	}
}
