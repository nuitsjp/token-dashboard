package usage

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func BenchmarkConnectionJSON(b *testing.B) {
	for _, count := range []int{3, 50} {
		b.Run(fmt.Sprintf("%d-devices", count), func(b *testing.B) {
			now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
			state := NewState()
			state.SetSource("Hub")
			nodes := make([]NodeSummary, count)
			for i := range nodes {
				nodes[i] = NodeSummary{
					NodeID: fmt.Sprintf("pc-%02d", i), NodeName: fmt.Sprintf("Office PC %d", i),
					UpdatedAt: now, LastSeenAt: now, Timezone: "Asia/Tokyo", Status: "online",
					TodayTokens: 120000, MonthTokens: 600000, AllTimeTokens: 3000000,
					TodayCostUSD: 0.9, MonthCostUSD: 4.5, AllTimeCostUSD: 22.5,
					BurnRate: &BurnRate{ComputedAt: now, TokensPerMin: 100, WindowMinutes: 15},
				}
			}
			state.Set(&Stats{Details: &Details{HubID: "office", Nodes: nodes},
				Periods: Periods{Today: Period{TotalTokens: int64(count) * 120000}}})
			state.ReadResult(true)
			state.SendResult(true)
			state.CollectResult(true)
			b.ReportAllocs()
			var payload []byte
			for b.Loop() {
				var err error
				payload, err = json.Marshal(state.Connection())
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(len(payload)), "bytes/response")
		})
	}
}

func BenchmarkConnectionUnchanged(b *testing.B) {
	state := NewState()
	state.SetSource("Hub")
	state.SendResult(true)
	b.ReportAllocs()
	for b.Loop() {
		state.SendResult(true)
	}
}
