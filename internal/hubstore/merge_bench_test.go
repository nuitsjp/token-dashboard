package hubstore

import (
	"testing"
	"time"
)

// A reconnect resends the whole history even when no day changed.
func BenchmarkMergeUnchangedHistory(b *testing.B) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	node := NodeSnapshot{NodeID: "pc", UpdatedAt: now, Days: make(map[string]DailyUsage)}
	for i := range 365 {
		x := Breakdown{Tokens: TokenCounts{Input: int64(i + 1)}, CostUSD: 0.25}
		node.Days[now.AddDate(0, 0, -i).Format(time.DateOnly)] = DailyUsage{
			Tokens: x.Tokens, CostUSD: x.CostUSD,
			Clients: map[string]Breakdown{"agent": x}, Models: map[string]Breakdown{"model": x},
			ClientModels: map[string]map[string]Breakdown{"agent": {"model": x}},
		}
	}
	stored := node.clone()
	b.ReportAllocs()
	for b.Loop() {
		mergeNode(stored, true, node, now)
	}
}
