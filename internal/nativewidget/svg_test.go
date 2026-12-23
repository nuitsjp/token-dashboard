package nativewidget

import (
	"image"
	"runtime"
	"strings"
	"testing"

	"token-monitor-turzx/internal/analytics"
	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/resvg"
	"token-monitor-turzx/internal/tray"
	"token-monitor-turzx/internal/usage"
)

func sampleData() analytics.WidgetView {
	rem68 := 68.0
	rem18 := 18.0
	return analytics.WidgetView{
		Tray: tray.Summary{
			Ready:        true,
			TodayTokens:  64000,
			TodayCostUSD: 0.95,
			OnlineNodes:  2,
			TotalNodes:   3,
			Severity:     "ok",
		},
		Plans: []display.ThemeContract{
			{
				Provider: "Claude",
				Plan:     "Pro_ai",
				Windows: []display.ThemeWindow{
					{ID: "w1", Label: "5-hour", PercentText: "68%", ResetText: "2h 10m", RemainingPercent: &rem68, Tone: "good"},
					{ID: "w2", Label: "Weekly", PercentText: "18%", ResetText: "3d", RemainingPercent: &rem18, Tone: "danger"},
				},
			},
		},
		Daily: []usage.DayPoint{
			{Date: "2026-12-10", Tokens: usage.TokenBreakdown{Input: 10000}},
			{Date: "2026-12-11", Tokens: usage.TokenBreakdown{Input: 64000}},
		},
		BurnRate: &usage.BurnRate{TokensPerMin: 1200, CostUSDPerHour: 1.5},
		Nodes: []usage.NodeSummary{
			{NodeID: "node-1", NodeName: "Home-Mini", Status: "online", TodayTokens: 64000},
		},
	}
}

func TestBuildAllViewsAndHitTargets(t *testing.T) {
	data := sampleData()
	for _, tc := range []struct {
		view string
		want string
	}{
		{"limits", "68%"},
		{"usage", "$0.95"},
		{"devices", "Home-Mini"},
	} {
		layout := Build(State{Width: DefaultW, Height: DefaultH, View: tc.view, Pinned: true, Data: data})
		svg := string(layout.SVG)
		if !strings.Contains(svg, tc.want) {
			t.Fatalf("view %s SVG missing %q", tc.view, tc.want)
		}
		for _, id := range []string{"pin", "expand", "close", "view_picker"} {
			found := false
			for _, h := range layout.Hits {
				if h.ID == id {
					found = true
					if got := layout.HitTest(h.Rect.X+2, h.Rect.Y+2); got != id {
						t.Fatalf("HitTest(%s) = %q", id, got)
					}
				}
			}
			if !found {
				t.Fatalf("view %s missing hit target %q", tc.view, id)
			}
		}
	}

	// Verify resvg rasterizes every view without error on Windows.
	if runtime.GOOS == "windows" {
		ctx, err := resvg.New(false)
		if err != nil {
			t.Skipf("resvg unavailable: %v", err)
		}
		defer ctx.Close()
		dst := image.NewRGBA(image.Rect(0, 0, DefaultW, DefaultH))
		for _, view := range []string{"limits", "usage", "devices"} {
			layout := Build(State{Width: DefaultW, Height: DefaultH, View: view, Pinned: true, Data: data})
			if err := ctx.RenderInto(layout.SVG, DefaultW, DefaultH, dst); err != nil {
				t.Fatalf("resvg failed on view %s: %v", view, err)
			}
		}
	}
}
