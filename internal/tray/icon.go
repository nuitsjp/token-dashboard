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

// RenderIconICO generates a 32x32 PNG-in-ICO dynamic gauge icon reflecting remaining quota and severity.
func RenderIconICO(summary Summary) []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	bg := color.NRGBA{R: 18, G: 24, B: 38, A: 255}
	track := color.NRGBA{R: 51, G: 65, B: 85, A: 255}
	accent := color.NRGBA{R: 100, G: 116, B: 139, A: 255}
	switch summary.Severity {
	case "ok":
		accent = color.NRGBA{R: 34, G: 197, B: 94, A: 255}
	case "warn":
		accent = color.NRGBA{R: 245, G: 158, B: 11, A: 255}
	case "critical":
		accent = color.NRGBA{R: 239, G: 68, B: 68, A: 255}
	}
	pct := 100.0
	if summary.WorstLimitRemaining != nil {
		pct = *summary.WorstLimitRemaining
	} else if !summary.Ready {
		pct = 0
	}

	cx, cy := 15.5, 15.5
	outerR := 14.5
	ringOut := 13.0
	ringIn := 8.5
	sweep := (pct / 100.0) * 2 * math.Pi

	for y := range size {
		for x := range size {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if dist > outerR {
				continue
			}
			c := bg
			if dist >= ringIn && dist <= ringOut {
				// Angle clockwise starting from 12 o'clock.
				angle := math.Atan2(dx, -dy)
				if angle < 0 {
					angle += 2 * math.Pi
				}
				if angle <= sweep {
					c = accent
				} else {
					c = track
				}
			} else if dist <= 4.0 {
				c = accent
			}
			img.SetNRGBA(x, y, c)
		}
	}

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, img)
	pngBytes := pngBuf.Bytes()

	// Wrap PNG directly in a single-entry ICO container (standard Windows Vista+ format).
	var ico bytes.Buffer
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // type: icon
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // count: 1
	ico.WriteByte(size)                                    // width
	ico.WriteByte(size)                                    // height
	ico.WriteByte(0)                                       // color palette
	ico.WriteByte(0)                                       // reserved
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1)) // planes
	_ = binary.Write(&ico, binary.LittleEndian, uint16(32))
	_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngBytes)))
	_ = binary.Write(&ico, binary.LittleEndian, uint32(6+16)) // offset
	ico.Write(pngBytes)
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
