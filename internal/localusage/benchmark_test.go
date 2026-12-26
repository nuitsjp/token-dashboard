package localusage

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/tokscale"
)

func BenchmarkCollection(b *testing.B) {
	var days []string
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	for i := range 365 {
		days = append(days, fmt.Sprintf(`{"date":"%s","totals":{"cost":0.5},"tokenBreakdown":{"input":1000,"output":200},"clients":[{"client":"claude","modelId":"sonnet","tokens":{"input":600,"output":100},"cost":0.25},{"client":"codex","modelId":"gpt-5","tokens":{"input":400,"output":100},"cost":0.25}]}`, now.AddDate(0, 0, -i).Format(time.DateOnly)))
	}
	raw := []byte(`{"summary":{"clients":["claude","codex"]},"contributions":[` + strings.Join(days, ",") + `]}`)
	b.Run("RescanToday", func(b *testing.B) {
		full, byClient, _, err := parseGraphByClientBytes(raw)
		if err != nil {
			b.Fatal(err)
		}
		date := now.Format(time.DateOnly)
		old := byClient["codex"][date]
		partial := tokscale.ClientDays{"codex": {date: old}}
		for b.Loop() {
			old.Tokens.Input++
			partial["codex"][date] = old
			full = byClient.Replace(full, partial, []string{"codex"}, date)
			days := full
			if days[date].Tokens.Input != old.Tokens.Input+600 {
				b.Fatal("wrong daily total")
			}
		}
	})
	for _, tc := range []struct {
		name  string
		parse func([]byte) error
	}{
		{"Local", func(raw []byte) error { _, _, _, err := parseGraphByClientBytes(raw); return err }},
		{"Agent", func(raw []byte) error { _, _, _, err := collector.ParseGraphByClient(raw); return err }},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				if err := tc.parse(raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("Limits", func(b *testing.B) {
		raw := []byte(`[{"provider":"claude","plan":"Max","metrics":[{"label":"5-hour","used_percent":25,"remaining_percent":75,"resets_at":"2026-12-11T15:00:00Z"}]}]`)
		for b.Loop() {
			if _, err := collector.ParseLimits(raw); err != nil {
				b.Fatal(err)
			}
		}
	})
}
