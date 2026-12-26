//go:build windows

package display

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"token-monitor-turzx/internal/usage"
)

func BenchmarkDisplay(b *testing.B) {
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer r.Close()
	now := time.Unix(1800000000, 0)
	stats := scheduledServices("Claude", "Codex", "Gemini")
	for _, id := range []string{"gauges", "bars", "gauges-35-landscape", "bars-35-portrait"} {
		cfg := Configuration{Theme: r.builtins[id].Meta, Source: "Hub"}
		req := presentationRequest(cfg, 0)
		var data [2]ThemeData
		for i := range data {
			stats.Limits.Providers[0].Windows[0].RemainingPercent = number(float64(50 + i))
			if cfg.Theme.ServiceLayout() {
				pages, _ := ServicePages(stats, now, cfg, nil)
				data[i] = ThemeData{Available: true, Service: &pages[0]}
			} else {
				data[i] = themeData(stats, now, cfg.Source, 0)
			}
		}
		for _, mode := range []string{"update", "with-preview", "shift"} {
			b.Run(id+"/"+mode, func(b *testing.B) {
				r.SetPreviewActive(func() bool { return mode == "with-preview" })
				request := req
				request.Data = data[0]
				i := 0
				for b.Loop() {
					i++
					if mode == "shift" {
						step := shiftSteps[i%len(shiftSteps)]
						request.ShiftX, request.ShiftY = step[0], step[1]
					} else {
						request.Data = data[i%2]
					}
					if _, err := r.RenderPrepared(b.Context(), request, 1, nil); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
		if id == "gauges" || id == "gauges-35-landscape" {
			b.Run(id+"/away", func(b *testing.B) {
				for b.Loop() {
					if _, err := blackFrame(req); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
		if id == "gauges" {
			b.Run("preview", func(b *testing.B) {
				for b.Loop() {
					if _, err := r.RenderPreviewPNG(id, data[0]); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func TestDevicePreviewOnDemandSurvivesRelease(t *testing.T) {
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.SetPreviewActive(func() bool { return false })
	req := presentationRequest(Configuration{Theme: r.builtins["gauges"].Meta}, 2)
	frame, err := r.RenderPrepared(t.Context(), req, 1, nil)
	if err != nil || len(frame.DeviceImage) == 0 || len(frame.PNG) != 0 {
		t.Fatalf("expected device output without a preview, err=%v", err)
	}
	s := &Service{Renderer: r, lastRequest: &req}
	raster := r.cacheRGBA
	got := s.Preview()
	if got == "" || r.previewURL != got {
		t.Fatal("expected an on-demand preview")
	}
	ReleasePreview(s)
	if s.preview != "" || r.previewURL != "" || r.pngBuf.Cap() != 0 || r.cacheRGBA != raster || s.Preview() != got {
		t.Fatal("must release preview buffers without changing the device image or next preview")
	}
}

func TestPreviewFollowsRequestChangedDuringRendering(t *testing.T) {
	s := &Service{lastRequest: &FrameRequest{Theme: "removed"}}
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), func(string) (map[string][]byte, error) {
		s.mu.Lock()
		s.lastRequest = &FrameRequest{Theme: "gauges"}
		s.mu.Unlock()
		return nil, os.ErrNotExist
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s.Renderer = r
	if got := s.Preview(); got == "" || got != s.preview || got != r.previewURL {
		t.Fatal("preview lost a page change during rendering")
	}
}

func TestJPEGAndPreviewMatchIndependentEncodes(t *testing.T) {
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	req := presentationRequest(Configuration{Theme: r.builtins["gauges"].Meta}, 2)
	for _, message := range []string{"Waiting for Hub", "Waiting for local usage"} {
		req.Data.WaitingMessage = message
		frame, err := r.RenderPrepared(t.Context(), req, 1, nil)
		if err != nil {
			t.Fatal(err)
		}
		img, err := r.RenderRGBA(req.Theme, req.Data)
		if err != nil {
			t.Fatal(err)
		}
		var preview, device bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&preview, img); err != nil {
			t.Fatal(err)
		}
		rotated := r.rotate90CW(r.applyShift(img, req.ShiftX, req.ShiftY))
		if err := jpeg.Encode(&device, rotated, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(preview.Bytes(), frame.PNG) || !bytes.Equal(device.Bytes(), frame.DeviceImage) {
			t.Fatalf("preview or device frame differs for %q", message)
		}
	}
}

func TestIndependentPreviewDoesNotChangeDeviceOrQueuedFrames(t *testing.T) {
	r, err := NewSVGRenderer(os.DirFS(filepath.Join("..", "..", "themes")), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	req := presentationRequest(Configuration{Theme: r.builtins["gauges-35-landscape"].Meta}, 0)
	req.Data = ThemeData{WaitingMessage: "Waiting for Hub", ServiceMessage: "Waiting for Hub"}
	first, err := r.RenderPrepared(t.Context(), req, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	device, preview := bytes.Clone(first.DeviceImage), bytes.Clone(first.PNG)
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(preview)
	for _, id := range []string{req.Theme, req.Theme, "bars", req.Theme} {
		got, err := r.RenderPreviewPNG(id, req.Data)
		if err != nil || (got == wantURL) != (id == req.Theme) {
			t.Fatalf("preview of %s, matches device = %t, err = %v", id, got == wantURL, err)
		}
	}
	req.ShiftX = 4
	shifted, err := r.RenderPrepared(t.Context(), req, 1, nil)
	if err != nil || !bytes.Equal(shifted.PNG, preview) || bytes.Equal(shifted.DeviceImage, device) {
		t.Fatalf("expected only device pixels to shift, err = %v", err)
	}
	req.Data.ServiceMessage = "Waiting for local usage"
	req.Data.WaitingMessage = req.Data.ServiceMessage
	changed, err := r.RenderPreviewPNG(req.Theme, req.Data)
	if err != nil || changed == wantURL {
		t.Fatalf("stale style preview after data changed, err = %v", err)
	}
	next, err := r.RenderPrepared(t.Context(), req, 1, nil)
	if err != nil || changed != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(next.PNG) {
		t.Fatalf("new device preview did not match the new data, err = %v", err)
	}
	if !bytes.Equal(first.DeviceImage, device) || !bytes.Equal(first.PNG, preview) {
		t.Fatal("subsequent rendering altered a queued frame")
	}
}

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
