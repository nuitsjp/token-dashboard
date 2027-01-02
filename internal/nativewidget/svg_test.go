package nativewidget

import (
	"fmt"
	"image"
	"os"
	"regexp"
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
		layout := Build(State{Width: DefaultW, Height: DefaultH, View: tc.view, Pinned: true, Data: data}, 96)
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
		for _, dpi := range []int{96, 120, 144} {
			w, h := DefaultW*dpi/96, DefaultH*dpi/96
			dst := image.NewRGBA(image.Rect(0, 0, w, h))
			for _, view := range []string{"limits", "usage", "devices"} {
				layout := Build(State{Width: w, Height: h, View: view, Pinned: true, Data: data}, dpi)
				if err := ctx.RenderInto(layout.SVG, w, h, dst); err != nil {
					t.Fatalf("resvg failed on view %s at %d DPI: %v", view, dpi, err)
				}
				if layout.HitTest(DefaultW-15, 14) != "close" {
					t.Fatalf("close target moved at %d DPI", dpi)
				}
			}
		}
	}
}

func TestMetersShowTheIconOfTheirTool(t *testing.T) {
	icons, err := LoadIcons(os.DirFS("../.."), "frontend/src/usecases/analyze-usage/icons/*.svg")
	if err != nil {
		t.Fatal(err)
	}
	data := sampleData()
	for _, provider := range []string{"Grok Bot", "Kimi"} { // Kimi has no icon.
		plan := data.Plans[0]
		plan.Provider = provider
		data.Plans = append(data.Plans, plan)
	}
	use := regexp.MustCompile(`<use href="#tool-([^"]+)"`)
	for view, want := range map[string]string{"limits": "claude grok", "usage": "claude", "devices": ""} {
		layout := Build(State{Width: DefaultW, Height: DefaultH, View: view, Icons: icons, Data: data}, 96)
		var got []string
		for _, match := range use.FindAllSubmatch(layout.SVG, -1) {
			got = append(got, string(match[1]))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s shows the icons %q, want %q", view, got, want)
		}
	}

	if runtime.GOOS != "windows" {
		return
	}
	ctx, err := resvg.New(false)
	if err != nil {
		t.Skipf("resvg unavailable: %v", err)
	}
	defer ctx.Close()
	// resvg accepts a reference to a symbol that it cannot draw, so look at the picture.
	dst := image.NewRGBA(image.Rect(0, 0, DefaultW, DefaultH))
	for tool := range icons.tools {
		data.Plans[0].Provider = tool
		layout := Build(State{Width: DefaultW, Height: DefaultH, View: "limits", Icons: icons, Data: data}, 96)
		if err := ctx.RenderInto(layout.SVG, DefaultW, DefaultH, dst); err != nil {
			t.Fatal(err)
		}
		const left, top, size = railWidth + 12, headerHeight + 8, 22
		drawn := 0
		for y := top; y < top+size; y++ {
			for x := left; x < left+size; x++ {
				if dst.RGBAAt(x, y) != dst.RGBAAt(left+size+2, y) { // the gap before the name
					drawn++
				}
			}
		}
		if drawn < size*size/10 {
			t.Errorf("the icon of %s covers %d pixels", tool, drawn)
		}
	}
}

func TestBuildClipsLongListsWithoutChangingScrollExtent(t *testing.T) {
	data := sampleData()
	for i := range 20 {
		plan, node := data.Plans[0], data.Nodes[0]
		plan.Provider = fmt.Sprintf("Plan%02d", i)
		node.NodeName = fmt.Sprintf("Node%02d", i)
		data.Plans = append(data.Plans, plan)
		data.Nodes = append(data.Nodes, node)
	}
	for _, tc := range []struct {
		view, first, last string
		maxScroll         int
	}{
		{"limits", "Claude", "Plan19", 21*107 - (DefaultH - headerHeight - footerHeight - moreHeight)},
		{"devices", "Home-Mini", "Node19", 21*58 - (DefaultH - headerHeight - footerHeight)},
	} {
		state := State{Width: DefaultW, Height: DefaultH, Data: data, View: tc.view}
		top := Build(state, 96)
		if top.MaxScroll != tc.maxScroll || !strings.Contains(string(top.SVG), tc.first) || strings.Contains(string(top.SVG), tc.last) {
			t.Fatalf("%s top, maxScroll = %d", tc.view, top.MaxScroll)
		}
		state.ScrollY = tc.maxScroll + 100
		bottom := Build(state, 96)
		if bottom.ScrollY != tc.maxScroll || strings.Contains(string(bottom.SVG), tc.first) || !strings.Contains(string(bottom.SVG), tc.last) {
			t.Fatalf("%s bottom, scroll = %d", tc.view, bottom.ScrollY)
		}
		if tc.view == "limits" && (!strings.Contains(string(top.SVG), "18 more plans") || bottom.MoreMode != "back") {
			t.Fatal("incorrect plan count or return action")
		}
	}
}

func BenchmarkWidget(b *testing.B) {
	for _, view := range []string{"limits", "usage", "devices"} {
		s := State{Width: DefaultW, Height: DefaultH, View: view, Pinned: true, Data: sampleData()}
		b.Run(view, func(b *testing.B) {
			for b.Loop() {
				Build(s, 96)
			}
		})
		if view == "usage" {
			continue
		}
		for range 99 {
			s.Data.Plans = append(s.Data.Plans, s.Data.Plans[0])
			s.Data.Nodes = append(s.Data.Nodes, s.Data.Nodes[0])
		}
		s.ScrollY = Build(s, 96).MaxScroll / 2
		b.Run(view+"/scroll100", func(b *testing.B) {
			for b.Loop() {
				Build(s, 96)
			}
		})
	}
}
