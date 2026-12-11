package tray

import (
	"bytes"
	"strings"
	"testing"

	"token-monitor-turzx/internal/usage"
)

func TestSummarizeAndRenderIconICO(t *testing.T) {
	rem := 15.0
	stats := &usage.Stats{
		Periods: usage.Periods{Today: usage.Period{TotalTokens: 125_000, CostUSD: 1.45}},
		Limits: usage.Limits{Providers: []usage.Provider{{
			Provider: "claude",
			Windows:  []usage.Window{{Kind: "session", Label: "5h", ShowMeter: true, RemainingPercent: &rem}},
		}}},
		Details: &usage.Details{OnlineNodes: 2, TotalNodes: 3},
	}
	s := Summarize(stats)
	if !s.Ready || s.Severity != "warn" || s.OnlineNodes != 2 || s.TotalNodes != 3 {
		t.Fatalf("unexpected summary: %+v", s)
	}
	if !strings.Contains(s.Tooltip, "$1.45") || !strings.Contains(s.Tooltip, "15%") || !strings.Contains(s.Tooltip, "2/3") || len(s.Tooltip) > 127 {
		t.Fatalf("unexpected tooltip: %q", s.Tooltip)
	}

	ico := RenderIconICO(s)
	// ICO header starts with 00 00 01 00 01 00 and embeds PNG magic bytes.
	if len(ico) < 30 || !bytes.HasPrefix(ico, []byte{0, 0, 1, 0, 1, 0}) || !bytes.Contains(ico, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("invalid PNG-in-ICO output (len=%d)", len(ico))
	}
}

func TestSummarizeWithoutUsableLimitIsUnknown(t *testing.T) {
	stats := &usage.Stats{
		Periods: usage.Periods{Today: usage.Period{TotalTokens: 100, CostUSD: 0.01}},
		Limits: usage.Limits{Providers: []usage.Provider{{
			Provider: "claude",
			Windows:  []usage.Window{{Kind: "session", ShowMeter: false}},
		}}},
	}

	summary := Summarize(stats)
	if !summary.Ready || summary.Severity != "unknown" || summary.WorstLimitRemaining != nil {
		t.Fatalf("expected unknown severity without a usable limit, got %+v", summary)
	}
}
