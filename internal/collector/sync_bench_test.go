package collector

import (
	"encoding/json"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

// Measure collection-to-forwarding work including durable local storage.
// The network and tokscale process are outside this measurement.
func BenchmarkHubSync(b *testing.B) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	history := func(extra int64) map[string]hubstore.DailyUsage {
		days := make(map[string]hubstore.DailyUsage)
		for day := range 365 {
			tokens := hubstore.TokenCounts{Input: 30000, Output: 5000}
			if day == 0 {
				tokens.Input += extra
			}
			x := hubstore.Breakdown{Tokens: tokens, CostUSD: 0.25}
			days[now.AddDate(0, 0, -day).Format(time.DateOnly)] = hubstore.DailyUsage{
				Tokens: x.Tokens, CostUSD: x.CostUSD,
				Clients: map[string]hubstore.Breakdown{"agent": x}, Models: map[string]hubstore.Breakdown{"model": x},
			}
		}
		return days
	}
	for _, kind := range []string{"idle", "today"} {
		b.Run(kind, func(b *testing.B) {
			store, err := hubstore.Open(b.TempDir(), "")
			if err != nil {
				b.Fatal(err)
			}
			previous, current := history(0), history(0)
			if kind == "today" {
				current = history(1)
			}
			node := hubstore.NodeSnapshot{NodeID: "pc", UpdatedAt: now, Days: previous}
			if _, err := store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{node}}); err != nil {
				b.Fatal(err)
			}
			var payload []byte
			var days int
			b.ReportAllocs()
			for b.Loop() {
				node.Days = changedDays(previous, current)
				update, err := store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{node}})
				if err != nil {
					b.Fatal(err)
				}
				payload, err = json.Marshal(hubstore.IngestRequest{Nodes: update.Nodes})
				if err != nil {
					b.Fatal(err)
				}
				days = len(update.Nodes[0].Days)
				previous, current = current, previous
			}
			b.ReportMetric(float64(days), "days/update")
			b.ReportMetric(float64(len(payload)), "bytes/update")
		})
	}
}
