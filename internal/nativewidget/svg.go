// Package nativewidget renders the resident desktop mini-widget natively using
// the shared resvg SVG engine and Win32 windowing so keeping the widget open
// requires zero WebView2 processes.
package nativewidget

import (
	"bytes"
	"fmt"
	"html"
	"io/fs"
	"math"
	"path"
	"strings"

	"token-monitor-turzx/internal/analytics"
	"token-monitor-turzx/internal/display"
	"token-monitor-turzx/internal/usage"
)

const (
	MinWidth     = 264
	MinHeight    = 192
	DefaultW     = 296
	DefaultH     = 432
	headerHeight = 38
	footerHeight = 36
	moreHeight   = 28
	railWidth    = 24
)

// Palette matches frontend/src/style.css and DesktopWidget.module.css.
const (
	colSurface = "#1c222b"
	colRecess  = "#11171e"
	colEdge    = "#2b3340"
	colBorder  = "#394352"
	colInk     = "#eff4f8"
	colSub     = "#a3afbf"
	colLabel   = "#c5d1df"
	colMint    = "#62dcb7"
	colBrand   = "#53d4ad"
	colBlue    = "#85b9fa"
	colTrack   = "#36404e"
	colWarn    = "#f4bf6d"
	colDanger  = "#ff9393"
	colCloseBg = "#b42b43"
)

// Rect defines a logical-pixel hit region inside the widget window.
type Rect struct {
	X, Y, W, H int
}

func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// HitTarget maps a logical rectangle to an interactive widget action ID.
type HitTarget struct {
	ID   string
	Rect Rect
}

// State holds all inputs required to produce one widget SVG frame and hit map.
type State struct {
	Width          int
	Height         int
	View           string // "limits" | "usage" | "devices"
	Pinned         bool
	DisplayOffHint string
	ScrollY        int
	HoverID        string
	Opening        bool // the main window is about to grow out of the widget
	Icons          Icons
	Data           analytics.WidgetView
}

// Icons holds the tool icons as SVG symbols, so that a frame parses each one
// only once, however many plans show it.
type Icons struct {
	symbols string
	tools   map[string]bool
}

// LoadIcons reads the SVG files that match pattern. Each is named after its tool.
func LoadIcons(files fs.FS, pattern string) (Icons, error) {
	names, err := fs.Glob(files, pattern)
	if err != nil {
		return Icons{}, err
	}
	icons := Icons{tools: map[string]bool{}}
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return Icons{}, err
		}
		tool := strings.TrimSuffix(path.Base(name), ".svg")
		body := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(string(data)), "<svg"), "</svg>")
		icons.symbols += `<symbol id="tool-` + tool + `"` + body + `</symbol>`
		icons.tools[tool] = true
	}
	return icons, nil
}

// draw returns the width to leave for the icon and its gap, or 0 for a provider
// without an icon. The first word is the tool, as in "Grok Bot". The page
// follows the same rule in DesktopWidget.tsx.
func (i Icons) draw(b *bytes.Buffer, provider string, x, y, size int) int {
	tool, _, _ := strings.Cut(strings.ToLower(provider), " ")
	if !i.tools[tool] {
		return 0
	}
	fmt.Fprintf(b, `<use href="#tool-%s" x="%d" y="%d" width="%d" height="%d"/>`, tool, x, y, size, size)
	return size + 9
}

// Layout is the rendered SVG document along with scroll limits and hit regions.
type Layout struct {
	SVG       []byte
	MaxScroll int
	ScrollY   int
	MoreMode  string // "" | "more" | "back"
	Hits      []HitTarget
}

// NormalizeView returns a valid view name defaulting to "limits".
func NormalizeView(v string) string {
	switch v {
	case "usage", "devices":
		return v
	default:
		return "limits"
	}
}

// HitTest returns the topmost interactive target ID at logical point (x, y).
func (l Layout) HitTest(x, y int) string {
	for i := len(l.Hits) - 1; i >= 0; i-- {
		if l.Hits[i].Rect.Contains(x, y) {
			return l.Hits[i].ID
		}
	}
	return ""
}

// Build sizes the SVG raster in physical pixels. Layout and hit targets
// use the same 96 DPI coordinates as the window's input handlers.
func Build(s State, dpi int) Layout {
	w := max(MinWidth, s.Width*96/dpi)
	h := max(MinHeight, s.Height*96/dpi)
	view := NormalizeView(s.View)

	var b bytes.Buffer
	b.Grow(8192 + len(s.Icons.symbols))
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, s.Width, s.Height, w, h)
	fmt.Fprintf(&b, `<defs><clipPath id="bodyClip"><rect x="0" y="%d" width="%d" height="%d"/></clipPath>%s</defs>`,
		headerHeight, w, h-headerHeight-footerHeight, s.Icons.symbols)

	// Windows rounds the corners and draws the border. The picture fills them,
	// because they are square while the main window grows or shrinks.
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`, w, h, colSurface)

	hits := make([]HitTarget, 0, 8)

	// Header buttons (right aligned, 23x23 with 2px gap)
	btnY := 8
	closeRect := Rect{X: w - 9 - 23, Y: btnY, W: 23, H: 23}
	pinRect := Rect{X: closeRect.X - 2 - 23, Y: btnY, W: 23, H: 23}
	railRect := Rect{X: 0, Y: headerHeight, W: railWidth, H: h - headerHeight}
	hits = append(hits,
		HitTarget{ID: "pin", Rect: pinRect},
		HitTarget{ID: "expand", Rect: railRect},
		HitTarget{ID: "close", Rect: closeRect},
	)

	drawHeader(&b, w, s, pinRect, closeRect)
	drawRail(&b, railRect, s)

	// Body area
	padX := railWidth + 12
	bodyTop := headerHeight
	bodyH := h - headerHeight - footerHeight
	bodyW := w - padX - 14

	maxScroll := 0
	scrollY := max(0, s.ScrollY)
	moreMode := ""

	if s.DisplayOffHint != "" {
		drawEmpty(&b, w+railWidth, bodyTop, bodyH, s.DisplayOffHint)
	} else {
		switch view {
		case "usage":
			maxScroll, scrollY = drawUsageView(&b, padX, bodyTop, bodyW, bodyH, scrollY, s.Icons, s.Data)
		case "devices":
			maxScroll, scrollY = drawDevicesView(&b, padX, bodyTop, bodyW, bodyH, scrollY, s.Data)
		default:
			var moreRect Rect
			maxScroll, scrollY, moreMode, moreRect = drawLimitsView(&b, w, padX, bodyTop, bodyW, bodyH, scrollY, s.HoverID == "more", s.Icons, s.Data)
			if moreMode != "" {
				hits = append(hits, HitTarget{ID: "more", Rect: moreRect})
			}
		}
	}

	// Footer
	pickerRect := drawFooter(&b, w, h, view, s.HoverID == "view_picker", s.DisplayOffHint == "", s.Data)
	hits = append(hits, HitTarget{ID: "view_picker", Rect: pickerRect})

	b.WriteString(`</svg>`)
	return Layout{
		SVG:       b.Bytes(),
		MaxScroll: maxScroll,
		ScrollY:   scrollY,
		MoreMode:  moreMode,
		Hits:      hits,
	}
}

func drawHeader(b *bytes.Buffer, w int, s State, pinRect, closeRect Rect) {
	padL := 13
	brandFont := 12.5
	if w <= 285 {
		padL = 9
		brandFont = 11.0
	}
	// Brand icon (18x18 scaled from 28x28)
	fmt.Fprintf(b, `<g transform="translate(%d,10) scale(0.6428)">`, padL)
	fmt.Fprintf(b, `<rect width="28" height="28" rx="8" fill="%s"/>`, colBrand)
	b.WriteString(`<path d="M7 18v-5m7 8V7m7 9v-6" stroke="#112922" stroke-width="3.5" stroke-linecap="round" fill="none"/>`)
	b.WriteString(`</g>`)

	// Brand text
	textX := padL + 24
	fmt.Fprintf(b, `<text x="%d" y="23" font-family="Segoe UI" font-size="%.1f" font-weight="600" fill="%s">Token <tspan font-weight="400" fill="%s">Dashboard</tspan></text>`,
		textX, brandFont, colInk, colLabel)

	// Status pill (right of brand, left of buttons)
	statusText := "waiting"
	dotColor := colSub
	if s.DisplayOffHint != "" {
		statusText = "Display off"
	} else if s.Data.Tray.Ready {
		statusText = fmt.Sprintf("%d/%d online", s.Data.Tray.OnlineNodes, s.Data.Tray.TotalNodes)
		switch s.Data.Tray.Severity {
		case "critical":
			dotColor = colDanger
		case "warn":
			dotColor = colWarn
		case "ok":
			dotColor = colMint
		}
	}
	statusRight := pinRect.X - 8
	if statusRight > textX+115 {
		fmt.Fprintf(b, `<text x="%d" y="22.5" text-anchor="end" font-family="Segoe UI" font-size="11" fill="%s">%s</text>`,
			statusRight, colSub, esc(statusText))
		dotX := statusRight - int(float64(len(statusText))*5.6) - 8
		if dotX > textX+100 {
			fmt.Fprintf(b, `<circle cx="%d" cy="19" r="2.5" fill="%s"/>`, dotX, dotColor)
		}
	}

	// Pin button
	pinBg := "transparent"
	if s.HoverID == "pin" {
		pinBg = "#ffffff18"
	}
	pinStroke := colSub
	pinFill := "none"
	if s.Pinned {
		pinStroke = colBrand
		pinFill = colBrand
	}
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="5" fill="%s"/>`, pinRect.X, pinRect.Y, pinRect.W, pinRect.H, pinBg)
	fmt.Fprintf(b, `<g transform="translate(%d,%d) scale(0.5833)" stroke="%s" fill="%s" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5M9 3h6l-1 6 3 4H7l3-4z"/></g>`,
		pinRect.X+4, pinRect.Y+4, pinStroke, pinFill)

	// Close button
	clsBg := "transparent"
	clsStroke := colSub
	if s.HoverID == "close" {
		clsBg = colCloseBg
		clsStroke = "#ffffff"
	}
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="5" fill="%s"/>`, closeRect.X, closeRect.Y, closeRect.W, closeRect.H, clsBg)
	fmt.Fprintf(b, `<g transform="translate(%d,%d) scale(0.5833)" stroke="%s" fill="none" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 6 12 12M18 6 6 18"/></g>`,
		closeRect.X+4, closeRect.Y+4, clsStroke)
}

// drawRail draws the handle on the edge where the main window comes out. The
// page draws the same handle there while the main window is open.
func drawRail(b *bytes.Buffer, r Rect, s State) {
	bg, ink := colRecess, colLabel
	if s.HoverID == "expand" || s.Opening {
		bg, ink = "#234a42", colMint
	}
	label := "Open dashboard"
	if s.Opening {
		label = "Opening…"
	}
	fmt.Fprintf(b, `<rect y="%d" width="%d" height="%d" fill="%s"/>`, r.Y, r.W, r.H, bg)
	fmt.Fprintf(b, `<path d="M0 %d.5H%d.5V%d" fill="none" stroke="%s"/>`, r.Y, r.W-1, r.Y+r.H, colEdge)
	fmt.Fprintf(b, `<path d="M14.5 %dl-5 5 5 5" fill="none" stroke="%s" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/>`, r.Y+13, ink)
	fmt.Fprintf(b, `<text transform="translate(16,%d) rotate(-90)" text-anchor="end" font-family="Segoe UI" font-size="11.5" font-weight="600" fill="%s">%s</text>`, r.Y+33, ink, label)
}

func drawFooter(b *bytes.Buffer, w, h int, view string, hoverPicker, showToday bool, data analytics.WidgetView) Rect {
	padL := railWidth + 12
	fy := h - footerHeight
	// View picker button
	label := "Limits"
	if view == "usage" {
		label = "Usage"
	} else if view == "devices" {
		label = "Devices"
	}
	pickerRect := Rect{X: padL, Y: fy + 7, W: 76, H: 22}
	stroke := colBorder
	if hoverPicker {
		stroke = colMint
	}
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="5" fill="%s" stroke="%s" stroke-width="1"/>`,
		pickerRect.X, pickerRect.Y, pickerRect.W, pickerRect.H, colRecess, stroke)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="11" font-weight="500" fill="%s">%s</text>`,
		pickerRect.X+8, pickerRect.Y+15, colInk, label)
	fmt.Fprintf(b, `<g transform="translate(%d,%d) scale(0.75)" stroke="%s" fill="none" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3.75 6.25 8 10.5l4.25-4.25"/></g>`,
		pickerRect.X+pickerRect.W-18, pickerRect.Y+5, colInk)

	// Today summary (when not in Usage view)
	if showToday && data.Tray.Ready && view != "usage" {
		costStr := formatCost(data.Tray.TodayCostUSD)
		tokStr := formatTokens(data.Tray.TodayTokens) + " tokens"
		rightX := w - 17
		fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="12" font-weight="600" fill="%s">%s</text>`,
			rightX, fy+22, colMint, esc(costStr))
		divX := rightX - int(float64(len(costStr))*7.0) - 9
		if divX > pickerRect.X+pickerRect.W+56 {
			fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#ffffff" stroke-opacity="0.15" stroke-width="1"/>`,
				divX, fy+11, divX, fy+25)
			fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="11" fill="%s">%s</text>`,
				divX-8, fy+22, colSub, esc(tokStr))
		}
	}

	// Bottom-right resize grip
	gx, gy := w-4, h-4
	fmt.Fprintf(b, `<g stroke="%s" stroke-opacity="0.65" stroke-width="1">`, colSub)
	fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d"/>`, gx-8, gy, gx, gy-8)
	fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d"/>`, gx-5, gy, gx, gy-5)
	fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d"/>`, gx-2, gy, gx, gy-2)
	b.WriteString(`</g>`)

	return pickerRect
}

func drawEmpty(b *bytes.Buffer, w, bodyTop, bodyH int, msg string) {
	cy := bodyTop + bodyH/2
	fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="middle" font-family="Segoe UI" font-size="12" fill="%s">—</text>`, w/2, cy-8, colMint)
	fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="middle" font-family="Segoe UI" font-size="12" fill="%s">%s</text>`, w/2, cy+12, colSub, esc(msg))
}

func drawLimitsView(b *bytes.Buffer, w, padX, bodyTop, bodyW, bodyH, scrollY int, hoverMore bool, icons Icons, data analytics.WidgetView) (maxScroll, clampedScroll int, moreMode string, moreRect Rect) {
	plans := data.Plans
	if len(plans) == 0 {
		message := "No usage limits reported"
		if data.LimitsError != "" {
			message = data.LimitsError
		} else if len(data.Contracts) > 0 {
			message = "No usage limits selected"
		} else if data.Loading {
			message = "Loading usage limits…"
		}
		drawEmpty(b, w+railWidth, bodyTop, bodyH, message)
		return 0, 0, "", Rect{}
	}

	cardHeight := func(windows int) int {
		if windows == 0 {
			return 44
		}
		return 9 + 22 + windows*34 + 8
	}
	totalH := 0
	for i := range plans {
		totalH += cardHeight(len(plans[i].Windows))
	}
	viewportH := bodyH
	if totalH > bodyH {
		viewportH = max(40, bodyH-moreHeight)
		maxScroll = max(0, totalH-viewportH)
	}
	if scrollY > maxScroll {
		scrollY = maxScroll
	}

	// Clipped scrollable region
	fmt.Fprintf(b, `<defs><clipPath id="limitsClip"><rect x="0" y="%d" width="%d" height="%d"/></clipPath></defs>`, bodyTop, w, viewportH)
	fmt.Fprintf(b, `<g clip-path="url(#limitsClip)"><g transform="translate(0,%d)">`, bodyTop-scrollY)

	// Skip clipped cards before building their SVG. Include the separator at the bottom edge.
	nextY, hiddenPlans := 0, 0
	edge := scrollY + viewportH
	for i := range plans {
		y := nextY
		plan := &plans[i]
		nextY += cardHeight(len(plan.Windows))
		if nextY <= scrollY {
			continue
		}
		if y+26 > edge && hiddenPlans == 0 {
			hiddenPlans = len(plans) - i
		}
		if y > edge {
			break
		}
		if i > 0 {
			fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1"/>`, padX, y, padX+bodyW, y, colEdge)
		}
		nameX := padX + icons.draw(b, plan.Provider, padX, y+8, 22)
		fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="13" font-weight="600" fill="%s">%s`,
			nameX, y+23, colInk, esc(truncateChars(plan.Provider, 18)))
		if plan.Plan != "" {
			fmt.Fprintf(b, `<tspan dx="9" font-size="11" font-weight="400" fill="%s">%s</tspan>`,
				colBlue, esc(truncateChars(strings.ReplaceAll(plan.Plan, "_", " "), 18)))
		}
		b.WriteString(`</text>`)

		ry := y + 34
		valColW := 44
		barW := max(40, bodyW-valColW-10)
		for _, win := range plan.Windows {
			if ry-34 > edge {
				break
			}
			if ry+34 < scrollY {
				ry += 34
				continue
			}
			toneCol := toneColor(win.Tone)
			valCol := colInk
			if win.Tone == "warning" {
				valCol = colWarn
			} else if win.Tone == "danger" {
				valCol = colDanger
			}
			lbl := truncateChars(win.Label, max(8, (barW-54)/6))
			fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="11.5" fill="%s">%s</text>`,
				padX, ry+11, colLabel, esc(lbl))
			if win.ResetText != "" && win.ResetText != "—" {
				fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="11" fill="%s">%s</text>`,
					padX+barW, ry+11, colSub, esc(win.ResetText))
			}
			// Progress bar
			pct := 0.0
			if win.RemainingPercent != nil {
				pct = math.Max(0, math.Min(100, *win.RemainingPercent))
			}
			fillW := int(math.Round(float64(barW) * pct / 100.0))
			fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, padX, ry+17, barW, colTrack)
			if fillW > 0 {
				fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, padX, ry+17, fillW, toneCol)
			}
			// Percent value
			fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="13" font-weight="600" fill="%s">%s</text>`,
				padX+bodyW, ry+18, valCol, esc(win.PercentText))
			ry += 34
		}
	}
	b.WriteString(`</g></g>`)

	if maxScroll > 0 {
		moreRect = Rect{X: padX, Y: bodyTop + viewportH, W: bodyW, H: moreHeight}
		if scrollY >= maxScroll-1 {
			moreMode = "back"
		} else {
			moreMode = "more"
		}
		moreCol := colBlue
		moreLabel := "More limits"
		if moreMode == "back" {
			moreCol = colSub
			moreLabel = "Back to top"
		} else {
			if hiddenPlans == 1 {
				moreLabel = "1 more plan"
			} else if hiddenPlans > 1 {
				moreLabel = fmt.Sprintf("%d more plans", hiddenPlans)
			}
		}
		if hoverMore {
			moreCol = colInk
		}
		fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s"/>`, padX, moreRect.Y, bodyW, moreHeight, colSurface)
		fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1"/>`, padX, moreRect.Y, padX+bodyW, moreRect.Y, colEdge)
		fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="middle" font-family="Segoe UI" font-size="11.5" font-weight="500" fill="%s">%s</text>`,
			padX+bodyW/2, moreRect.Y+18, moreCol, esc(moreLabel))
	}
	return maxScroll, scrollY, moreMode, moreRect
}

func drawUsageView(b *bytes.Buffer, padX, bodyTop, bodyW, bodyH, scrollY int, icons Icons, data analytics.WidgetView) (int, int) {
	if !data.Tray.Ready {
		drawEmpty(b, padX*2+bodyW, bodyTop, bodyH, "Waiting for usage data")
		return 0, 0
	}
	compactCards := bodyH+headerHeight+footerHeight <= 364
	y := bodyTop + 6

	if compactCards {
		cw := (bodyW - 6) / 2
		ch := 66
		drawMetricCard(b, padX, y, cw, ch, colSurface, "TODAY COST", formatCost(data.Tray.TodayCostUSD), colMint, formatTokens(data.Tray.TodayTokens)+" tokens")
		burnVal, burnHint := "—", "No recent sample"
		if data.BurnRate != nil {
			burnVal = formatTokens(int64(math.Round(data.BurnRate.TokensPerMin))) + "/min"
			burnHint = formatCost(data.BurnRate.CostUSDPerHour) + "/h"
		}
		drawMetricCard(b, padX+cw+6, y, bodyW-cw-6, ch, colRecess, "BURN RATE", burnVal, colInk, burnHint)
		y += ch + 8
	} else {
		ch := 72
		drawMetricCard(b, padX, y, bodyW, ch, colSurface, "TODAY COST", formatCost(data.Tray.TodayCostUSD), colMint, formatTokens(data.Tray.TodayTokens)+" tokens")
		y += ch + 6
		burnVal, burnHint := "—", "No recent sample"
		if data.BurnRate != nil {
			burnVal = formatTokens(int64(math.Round(data.BurnRate.TokensPerMin))) + "/min"
			burnHint = formatCost(data.BurnRate.CostUSDPerHour) + "/h"
		}
		drawMetricCard(b, padX, y, bodyW, ch, colRecess, "BURN RATE", burnVal, colInk, burnHint)
		y += ch + 10
	}

	// Activity sparkline block
	trendH := 56
	if bodyTop+bodyH-y > 130 {
		trendH = min(96, bodyTop+bodyH-y-64)
	}
	fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1"/>`, padX, y, padX+bodyW, y, colEdge)
	fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1"/>`, padX, y+trendH, padX+bodyW, y+trendH, colEdge)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="10" font-weight="600" letter-spacing="0.9" fill="%s">ACTIVITY</text>`,
		padX+5, y+trendH/2-4, colSub)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="12" fill="%s">%d days</text>`,
		padX+5, y+trendH/2+13, colSub, len(data.Daily))

	sparkX := padX + 76
	sparkW := max(40, bodyW-82)
	sparkY := y + 10
	sparkH := max(20, trendH-20)
	if pts := sparklinePoints(data.Daily, sparkX, sparkY, sparkW, sparkH); pts != "" {
		fmt.Fprintf(b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>`, pts, colMint)
	}
	y += trendH + 10

	// Worst limit bar
	if len(data.Plans) > 0 {
		plan := data.Plans[0]
		var lowest *display.ThemeWindow
		for i := range plan.Windows {
			w := &plan.Windows[i]
			if w.RemainingPercent == nil {
				continue
			}
			if lowest == nil || *w.RemainingPercent < *lowest.RemainingPercent {
				lowest = w
			}
		}
		if lowest != nil && y+34 <= bodyTop+bodyH {
			iconW := icons.draw(b, plan.Provider, padX+4, y+1, 16)
			title := truncateChars(plan.Provider+" "+lowest.Label, max(12, (bodyW-48-iconW)/6))
			fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="12" fill="%s">%s</text>`, padX+4+iconW, y+14, colInk, esc(title))
			fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="12" font-weight="600" fill="%s">%s</text>`,
				padX+bodyW-4, y+14, colInk, esc(lowest.PercentText))
			pct := math.Max(0, math.Min(100, *lowest.RemainingPercent))
			barW := bodyW - 8
			fillW := int(math.Round(float64(barW) * pct / 100.0))
			fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, padX+4, y+22, barW, colTrack)
			if fillW > 0 {
				fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, padX+4, y+22, fillW, toneColor(lowest.Tone))
			}
		}
	}
	return 0, 0
}

func drawMetricCard(b *bytes.Buffer, x, y, w, h int, bg, eyebrow, val, valCol, hint string) {
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="7" fill="%s" stroke="%s" stroke-width="1"/>`, x, y, w, h, bg, colEdge)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="10" font-weight="600" letter-spacing="0.9" fill="%s">%s</text>`, x+12, y+19, colSub, esc(eyebrow))
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="18" font-weight="600" fill="%s">%s</text>`, x+12, y+43, valCol, esc(val))
	fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="11.5" fill="%s">%s</text>`, x+12, y+60, colSub, esc(hint))
}

func drawDevicesView(b *bytes.Buffer, padX, bodyTop, bodyW, bodyH, scrollY int, data analytics.WidgetView) (int, int) {
	nodes := data.Nodes
	if len(nodes) == 0 {
		drawEmpty(b, padX*2+bodyW, bodyTop, bodyH, "No devices reported")
		return 0, 0
	}
	const rowH = 58
	totalH := len(nodes) * rowH
	maxScroll := max(0, totalH-bodyH)
	if scrollY > maxScroll {
		scrollY = maxScroll
	}
	fmt.Fprintf(b, `<g clip-path="url(#bodyClip)"><g transform="translate(0,%d)">`, bodyTop-scrollY)
	for i := scrollY / rowH; i < len(nodes) && i*rowH <= scrollY+bodyH; i++ {
		n := &nodes[i]
		y := i * rowH
		if i > 0 {
			fmt.Fprintf(b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1"/>`, padX, y, padX+bodyW, y, colEdge)
		}
		online := n.Status == "online" || n.Status == "connected"
		dotCol := colSub
		statusCol := colSub
		if online {
			dotCol = colMint
			statusCol = colMint
		}
		fmt.Fprintf(b, `<circle cx="%d" cy="%d" r="2.5" fill="%s"/>`, padX+3, y+rowH/2, dotCol)
		name := n.NodeName
		if name == "" {
			name = n.NodeID
		}
		statusTxt := n.Status
		if statusTxt == "" {
			statusTxt = "unknown"
		}
		fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="12" font-weight="600" fill="%s">%s</text>`,
			padX+14, y+25, colInk, esc(truncateChars(name, 16)))
		fmt.Fprintf(b, `<text x="%d" y="%d" font-family="Segoe UI" font-size="11" fill="%s">%s</text>`,
			padX+14, y+42, colSub, esc(truncateChars(n.NodeID, 18)))

		statX := padX + bodyW - 54
		fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="12" font-weight="600" fill="%s">%s</text>`,
			statX, y+25, colInk, esc(formatTokens(n.TodayTokens)))
		fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="11" fill="%s">today</text>`,
			statX, y+42, colSub)

		fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="end" font-family="Segoe UI" font-size="11.5" fill="%s">%s</text>`,
			padX+bodyW, y+rowH/2+4, statusCol, esc(statusTxt))
	}
	b.WriteString(`</g></g>`)
	return maxScroll, scrollY
}

func sparklinePoints(daily []usage.DayPoint, x, y, w, h int) string {
	if len(daily) == 0 {
		return ""
	}
	vals := make([]float64, len(daily))
	minV, maxV := math.Inf(1), math.Inf(-1)
	for i, d := range daily {
		v := float64(d.Tokens.Input + d.Tokens.Output + d.Tokens.CacheRead + d.Tokens.CacheWrite + d.Tokens.Unclassified)
		vals[i] = v
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	rng := maxV - minV
	if rng == 0 {
		rng = 1
	}
	var sb strings.Builder
	for i, v := range vals {
		if i > 0 {
			sb.WriteByte(' ')
		}
		px := float64(x) + float64(w)/2.0
		if len(vals) > 1 {
			px = float64(x) + (float64(i)/float64(len(vals)-1))*float64(w)
		}
		py := float64(y+h) - ((v-minV)/rng)*float64(h-4) - 2
		fmt.Fprintf(&sb, "%.1f,%.1f", px, py)
	}
	return sb.String()
}

func toneColor(tone string) string {
	switch tone {
	case "danger":
		return colDanger
	case "warning":
		return colWarn
	default:
		return colMint
	}
}

func formatTokens(n int64) string {
	v := float64(n)
	switch {
	case v >= 1e9:
		return fmt.Sprintf("%.1fB", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.1fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.1fK", v/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func formatCost(v float64) string {
	if v < 0 {
		v = 0
	}
	return fmt.Sprintf("$%.2f", v)
}

func truncateChars(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func esc(s string) string { return html.EscapeString(s) }
