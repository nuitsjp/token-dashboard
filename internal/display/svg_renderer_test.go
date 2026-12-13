//go:build windows

package display

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"token-monitor-turzx/internal/usage"
)

func TestDisconnectedBuiltinDefersRenderingUntilPreview(t *testing.T) {
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := canvasService()
	s.Renderer = r
	s.State = usage.NewState()
	s.Hidden = func() ([]string, error) { return nil, nil }
	s.Configuration = func() (Configuration, error) {
		return Configuration{Theme: r.builtins["gauges"].Meta, Source: "Local"}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	RunPresentation(ctx, s, r, time.Hour, func(Frame) { t.Error("unexpected device frame") }, func(string, any) { cancel() })
	if s.lastRequest == nil || r.cacheRGBA != nil || s.preview != "" {
		t.Fatal("expected only the current page request before opening the preview")
	}
	if got := s.Preview(); got == "" || s.Preview() != got {
		t.Fatal("expected a cached on-demand preview")
	}
}

func TestSVGRendererClassifiesEmptyRuntimeSVGAsStyleFailure(t *testing.T) {
	files := map[string][]byte{
		"theme.json": []byte(`{
			"formatVersion": 2,
			"id": "empty-when-available",
			"name": "Empty When Available",
			"width": 480,
			"height": 320,
			"dataLayout": "service-gauges",
			"template": "template.svg.tmpl",
			"stylesheet": "style.css"
		}`),
		"template.svg.tmpl": []byte(`{{if not .Available}}<svg xmlns="http://www.w3.org/2000/svg" width="480" height="320"><rect width="480" height="320"/></svg>{{end}}`),
		"style.css":         nil,
	}
	r, err := NewSVGRenderer(nil, func(string) (map[string][]byte, error) {
		return files, nil
	})
	if err != nil {
		t.Fatalf("NewSVGRenderer: %v", err)
	}
	defer r.Close()

	theme, err := r.ValidateThemeFiles(files)
	if err != nil {
		t.Fatalf("ValidateThemeFiles: %v", err)
	}
	_, err = r.RenderPrepared(context.Background(), FrameRequest{
		Theme:        theme.ID,
		Width:        theme.Width,
		Height:       theme.Height,
		OutputFormat: "rgb565",
		Data:         ThemeData{Available: true},
	}, 1, nil)
	var failure *StyleFailure
	if !errors.As(err, &failure) || failure.Loading {
		t.Fatalf("RenderPrepared error = %v, want a rendering StyleFailure", err)
	}
}

func loadDirFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatalf("loadDirFiles %s: %v", dir, err)
	}
	return files
}

func TestSVGRendererAllTenStylesAndGoldenComparison(t *testing.T) {
	root := filepath.Join("..", "..")
	r, err := NewSVGRenderer(os.DirFS(filepath.Join(root, "themes")), nil)
	if err != nil {
		t.Fatalf("NewSVGRenderer: %v", err)
	}
	defer r.Close()

	// Load sample data matching capture-golden.mjs
	rawSample, err := os.ReadFile(filepath.Join(root, "themes", "preview", "sample-data.json"))
	if err != nil {
		t.Fatalf("read sample: %v", err)
	}
	var sample struct {
		Tokens    []ThemeToken `json:"tokens"`
		Contracts []struct {
			Provider string `json:"provider"`
			Plan     string `json:"plan"`
			Circles  []struct {
				Name    string `json:"name"`
				Windows []struct {
					ID               string   `json:"id"`
					Label            string   `json:"label"`
					DurationLabel    string   `json:"durationLabel"`
					RemainingPercent *float64 `json:"remainingPercent"`
					Tone             string   `json:"tone"`
					ResetText        string   `json:"resetText"`
					BarResetText     string   `json:"barResetText"`
				} `json:"windows"`
			} `json:"circles"`
		} `json:"contracts"`
	}
	if err := json.Unmarshal(rawSample, &sample); err != nil {
		t.Fatalf("unmarshal sample: %v", err)
	}
	contracts := make([]ThemeContract, 0, len(sample.Contracts))
	for _, c := range sample.Contracts {
		tc := ThemeContract{Provider: c.Provider, Plan: c.Plan, Span: len(c.Circles)}
		icon := "/assets/agents/" + c.Provider + ".png"
		if _, ok := r.agentIcons[icon]; ok {
			tc.Icon = icon
		}
		for _, ci := range c.Circles {
			circle := ThemeCircle{Name: ci.Name, Double: len(ci.Windows) == 2}
			for _, other := range c.Circles {
				if other.Name != ci.Name {
					circle.ShowName = true
					break
				}
			}
			for _, w := range ci.Windows {
				tw := ThemeWindow{
					ID: w.ID, Label: w.Label, DurationLabel: w.DurationLabel,
					Tone: w.Tone, ResetText: w.ResetText, BarResetText: w.BarResetText,
					RemainingPercent: w.RemainingPercent, HasRemaining: w.RemainingPercent != nil,
					PercentText: "—",
				}
				if w.RemainingPercent != nil {
					tw.PercentText = formatPct(*w.RemainingPercent)
				}
				circle.Windows = append(circle.Windows, tw)
				if len(tc.Windows) < 4 {
					tc.Windows = append(tc.Windows, tw)
				}
			}
			tc.Circles = append(tc.Circles, circle)
		}
		contracts = append(contracts, tc)
	}
	largeData := ThemeData{
		Available:      true,
		WaitingMessage: "Waiting for Hub",
		Tokens:         sample.Tokens,
		GaugePanels:    contracts[:5],
		BarColumns: []ThemeColumn{
			{Contracts: []ThemeContract{contracts[0], contracts[1]}},
			{Contracts: []ThemeContract{contracts[2], contracts[3]}},
		},
	}

	p72, p35, p18 := 72.0, 35.0, 18.0
	serviceBoth := ThemeData{
		Available:      true,
		WaitingMessage: "Waiting for Hub",
		Service: &ServicePage{
			Key: "claude", Provider: "Claude", Plan: "Max",
			Icon: "/assets/agents/claude.png", Initial: "C",
			ShowTokens: true, ShowLimits: true, Both: true,
			Number: 1, Count: 3,
			Tokens: []ThemeToken{
				{Label: "Today", TokensText: "12,345,678", CostText: "$48.32", TokensFontSize: 20},
				{Label: "Month", TokensText: "234,567,890", CostText: "$921.50", TokensFontSize: 18},
				{Label: "All", TokensText: "1,234,567,890", CostText: "$4,812.70", TokensFontSize: 16},
			},
			Circles: []ThemeCircle{
				{Name: "Default", Double: true, ShowName: false, Windows: []ThemeWindow{
					{ID: "session/5h", Label: "5-hour", DurationLabel: "5h", Tone: "normal", PercentText: "72%", ResetText: "2h 13m", RemainingPercent: &p72, HasRemaining: true},
					{ID: "weekly/7d", Label: "Weekly", DurationLabel: "7d", Tone: "warning", PercentText: "35%", ResetText: "3d 4h", RemainingPercent: &p35, HasRemaining: true},
				}},
				{Name: "Sonnet", Double: false, ShowName: true, Windows: []ThemeWindow{
					{ID: "weekly/Sonnet", Label: "Sonnet Weekly", DurationLabel: "7d", Tone: "danger", PercentText: "18%", ResetText: "5d 1h", RemainingPercent: &p18, HasRemaining: true},
				}},
			},
			Windows: []ThemeWindow{
				{ID: "session/5h", Label: "5-hour", DurationLabel: "5h", Tone: "normal", PercentText: "72%", ResetText: "2h 13m", RemainingPercent: &p72, HasRemaining: true},
				{ID: "weekly/7d", Label: "Weekly", DurationLabel: "7d", Tone: "warning", PercentText: "35%", ResetText: "3d 4h", RemainingPercent: &p35, HasRemaining: true},
				{ID: "weekly/Sonnet", Label: "Sonnet Weekly", DurationLabel: "7d", Tone: "danger", PercentText: "18%", ResetText: "5d 1h", RemainingPercent: &p18, HasRemaining: true},
			},
		},
	}

	// Register the 4 external sample styles as well
	sampleDirs := []string{
		"sample-midnight-35-landscape",
		"sample-orbit-35-portrait",
		"sample-paper-35-portrait",
		"sample-terminal-35-landscape",
	}
	extFiles := map[string]map[string][]byte{}
	for _, id := range sampleDirs {
		files := loadDirFiles(t, filepath.Join(root, "examples", "styles", id))
		if _, err := r.ValidateThemeFiles(files); err != nil {
			t.Fatalf("ValidateThemeFiles(%s): %v", id, err)
		}
		extFiles[id] = files
	}
	r.loadExt = func(id string) (map[string][]byte, error) {
		f, ok := extFiles[id]
		if !ok {
			return nil, os.ErrNotExist
		}
		return f, nil
	}

	goldenDir := os.Getenv("GOLDEN_DIR")
	outDir := os.Getenv("RESVG_OUT_DIR")
	allIDs := []string{
		"gauges", "bars",
		"gauges-35-landscape", "gauges-35-portrait",
		"bars-35-landscape", "bars-35-portrait",
		"sample-midnight-35-landscape", "sample-orbit-35-portrait",
		"sample-paper-35-portrait", "sample-terminal-35-landscape",
	}
	for _, id := range allIDs {
		data := serviceBoth
		if id == "gauges" || id == "bars" {
			data = largeData
		}
		img, err := r.RenderRGBA(id, data)
		if err != nil {
			t.Fatalf("RenderRGBA(%s): %v", id, err)
		}
		if outDir != "" {
			_ = os.MkdirAll(outDir, 0o755)
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				t.Fatalf("png encode %s: %v", id, err)
			}
			_ = os.WriteFile(filepath.Join(outDir, id+".png"), buf.Bytes(), 0o644)
		}
		if goldenDir != "" {
			raw, err := os.ReadFile(filepath.Join(goldenDir, id+".png"))
			if err != nil {
				t.Fatalf("read golden %s: %v", id, err)
			}
			gold, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("decode golden %s: %v", id, err)
			}
			exactPct, closePct, mae := compareImages(gold, img)
			t.Logf("%-30s exact=%.2f%% close(<=8)=%.2f%% MAE=%.2f", id, exactPct, closePct, mae)
		}
	}
}

func formatPct(v float64) string {
	return string([]byte{}) + func() string {
		n := int(math.Round(v))
		if n == 0 {
			return "0%"
		}
		var b [8]byte
		i := len(b) - 1
		b[i] = '%'
		for n > 0 {
			i--
			b[i] = byte('0' + n%10)
			n /= 10
		}
		return string(b[i:])
	}()
}

func compareImages(a, b image.Image) (exactPct, closePct, mae float64) {
	bounds := b.Bounds()
	total := bounds.Dx() * bounds.Dy()
	exact, closeCnt := 0, 0
	var sumDiff float64
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			dr := math.Abs(float64(r1>>8) - float64(r2>>8))
			dg := math.Abs(float64(g1>>8) - float64(g2>>8))
			db := math.Abs(float64(b1>>8) - float64(b2>>8))
			maxD := max(dr, max(dg, db))
			if maxD == 0 {
				exact++
			}
			if maxD <= 8 {
				closeCnt++
			}
			sumDiff += (dr + dg + db) / 3.0
		}
	}
	return float64(exact) * 100 / float64(total), float64(closeCnt) * 100 / float64(total), sumDiff / float64(total)
}
