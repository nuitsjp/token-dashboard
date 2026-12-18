// Package tray renders dynamic system tray icons and concise status tooltips from usage stats.
package tray

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"token-monitor-turzx/internal/usage"
)

// Summary represents the at-a-glance status shown in the system tray tooltip and quick popover.
type Summary struct {
	Ready               bool     `json:"ready"`
	TodayTokens         int64    `json:"todayTokens"`
	TodayCostUSD        float64  `json:"todayCostUsd"`
	MonthTokens         int64    `json:"monthTokens"`
	MonthCostUSD        float64  `json:"monthCostUsd"`
	WorstLimitLabel     string   `json:"worstLimitLabel"`
	WorstLimitRemaining *float64 `json:"worstLimitRemaining,omitempty"`
	Severity            string   `json:"severity"` // unknown | ok | warn | critical
	OnlineNodes         int      `json:"onlineNodes"`
	TotalNodes          int      `json:"totalNodes"`
	Tooltip             string   `json:"tooltip"`
}

// Summarize computes a Summary and Windows-safe tooltip (<=127 chars) from stats.
func Summarize(stats *usage.Stats) Summary {
	if stats == nil {
		return Summary{
			Ready:    false,
			Severity: "unknown",
			Tooltip:  "Token Dashboard — Waiting for data",
		}
	}
	out := Summary{
		Ready:        true,
		TodayTokens:  stats.Periods.Today.TotalTokens,
		TodayCostUSD: stats.Periods.Today.CostUSD,
		MonthTokens:  stats.Periods.Month.TotalTokens,
		MonthCostUSD: stats.Periods.Month.CostUSD,
		Severity:     "unknown",
	}
	if stats.Details != nil {
		out.OnlineNodes = stats.Details.OnlineNodes
		out.TotalNodes = stats.Details.TotalNodes
	}
	var worstRem float64 = 101
	foundLimit := false
	for _, p := range stats.Limits.Providers {
		for _, w := range p.Windows {
			if !w.ShowMeter {
				continue
			}
			var rem float64
			switch {
			case w.RemainingPercent != nil:
				rem = *w.RemainingPercent
			case w.UsedPercent != nil:
				rem = 100.0 - *w.UsedPercent
			default:
				continue
			}
			if rem < worstRem {
				worstRem = rem
				foundLimit = true
				out.WorstLimitLabel = p.Provider
				if w.Label != "" {
					out.WorstLimitLabel += " " + w.Label
				}
			}
		}
	}
	if foundLimit {
		v := math.Max(0, math.Min(100, worstRem))
		out.WorstLimitRemaining = &v
		switch {
		case v <= 5:
			out.Severity = "critical"
		case v <= 20:
			out.Severity = "warn"
		default:
			out.Severity = "ok"
		}
	}

	tip := fmt.Sprintf("Token Dashboard | Today $%.2f (%s)", out.TodayCostUSD, compactTokens(out.TodayTokens))
	if out.WorstLimitRemaining != nil {
		tip += fmt.Sprintf(" | %s %.0f%%", out.WorstLimitLabel, math.Round(*out.WorstLimitRemaining))
	}
	if out.TotalNodes > 0 {
		tip += fmt.Sprintf(" | Nodes %d/%d", out.OnlineNodes, out.TotalNodes)
	}
	if len(tip) > 127 {
		tip = tip[:124] + "..."
	}
	out.Tooltip = tip
	return out
}

// RenderIconICO generates the 32x32 tray icon: the brand mark, with an amber or red
// badge when the lowest remaining quota is low.
func RenderIconICO(summary Summary) []byte {
	var badge *color.NRGBA
	switch summary.Severity {
	case "warn":
		badge = &color.NRGBA{R: 245, G: 158, B: 11, A: 255}
	case "critical":
		badge = &color.NRGBA{R: 239, G: 68, B: 68, A: 255}
	}
	return EncodeICO(RenderBrand(32, badge))
}

// RenderBrand draws the brand mark (green rounded tile with three bars, the same
// shape as the app's sidebar logo) at size x size, optionally with a status badge.
func RenderBrand(size int, badge *color.NRGBA) *image.NRGBA {
	tile := color.NRGBA{R: 0x53, G: 0xd4, B: 0xad, A: 255}
	bar := color.NRGBA{R: 0x11, G: 0x29, B: 0x22, A: 255}
	ring := color.NRGBA{R: 0x11, G: 0x18, B: 0x26, A: 255}
	// Bars in the 28-unit logo coordinate space: x, y1, y2.
	bars := [3][3]float64{{7, 13, 18}, {14, 7, 21}, {21, 10, 16}}
	const halfStroke = 1.75
	scale := 28 / float64(size)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	for py := range size {
		for px := range size {
			var r, g, b, a float64
			for sy := range ss {
				for sx := range ss {
					x := (float64(px) + (float64(sx)+0.5)/ss) * scale
					y := (float64(py) + (float64(sy)+0.5)/ss) * scale
					var c color.NRGBA
					if roundedRect(x, y, 28, 28, 8) > 0 {
						continue
					}
					c = tile
					for _, l := range bars {
						cy := math.Max(l[1], math.Min(l[2], y))
						if math.Hypot(x-l[0], y-cy) <= halfStroke {
							c = bar
						}
					}
					if badge != nil {
						d := math.Hypot(x-21.5, y-21.5)
						if d <= 6.5 {
							c = *badge
						} else if d <= 8 {
							c = ring
						}
					}
					r += float64(c.R)
					g += float64(c.G)
					b += float64(c.B)
					a++
				}
			}
			if a == 0 {
				continue
			}
			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(r / a), G: uint8(g / a), B: uint8(b / a), A: uint8(a * 255 / (ss * ss)),
			})
		}
	}
	return img
}

// roundedRect returns a signed distance from (x, y) to a w x h rectangle at the origin with corner radius rad.
func roundedRect(x, y, w, h, rad float64) float64 {
	dx := math.Max(math.Abs(x-w/2)-(w/2-rad), 0)
	dy := math.Max(math.Abs(y-h/2)-(h/2-rad), 0)
	return math.Hypot(dx, dy) - rad
}

// EncodeICO wraps PNG images in an ICO container (Windows Vista+ format).
func EncodeICO(images ...*image.NRGBA) []byte {
	pngs := make([][]byte, len(images))
	for i, img := range images {
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		pngs[i] = buf.Bytes()
	}
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // type: icon
	_ = binary.Write(&ico, binary.LittleEndian, uint16(len(images)))
	offset := 6 + 16*len(images)
	for i, img := range images {
		size := img.Bounds().Dx()
		ico.WriteByte(uint8(size % 256)) // 0 means 256
		ico.WriteByte(uint8(size % 256))
		ico.WriteByte(0)                                       // color palette
		ico.WriteByte(0)                                       // reserved
		_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // planes
		_ = binary.Write(&ico, binary.LittleEndian, uint16(32))
		_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngs[i])))
		_ = binary.Write(&ico, binary.LittleEndian, uint32(offset))
		offset += len(pngs[i])
	}
	for _, p := range pngs {
		ico.Write(p)
	}
	return ico.Bytes()
}

func compactTokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
}
