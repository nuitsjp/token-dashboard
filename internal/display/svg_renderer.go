package display

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"math"
	"strings"
	"sync"
	"text/template"
	"time"

	"token-monitor-turzx/internal/resvg"
	"token-monitor-turzx/internal/usage"
)

// RenderContext is passed as the root data object to SVG theme templates.
type RenderContext struct {
	Width          int
	Height         int
	Available      bool
	WaitingMessage string
	Tokens         []ThemeToken
	GaugePanels    []ThemeContract
	BarColumns     []ThemeColumn
	Service        *ServicePage
	ServiceMessage string
	Icons          map[string]string
}

// ThemeLoader returns the raw files of an external style by ID.
type ThemeLoader func(id string) (map[string][]byte, error)

type measureKey struct {
	family string
	weight int
	size   int
	text   string
}

// SVGRenderer renders display frames natively in Go using resvg without WebView2.
type SVGRenderer struct {
	ctx        *resvg.Context
	agentIcons map[string]string
	funcs      template.FuncMap
	builtins   map[string]*CompiledTheme
	loadExt    ThemeLoader

	measureMu    sync.Mutex
	measureCache map[measureKey]float64

	mu            sync.Mutex
	externals     map[string]*CompiledTheme
	cacheKey      string
	cacheRGBA     *image.RGBA
	cachePNG      []byte
	cacheWidth    int
	cacheHeight   int
	shiftBuf      *image.RGBA
	rotatedBuf    *image.RGBA
	jpegBuf       bytes.Buffer
	pngBuf        bytes.Buffer
	rgb565Buf     []byte
	previewActive func() bool
}

// NewSVGRenderer initializes the native resvg context and compiles all embedded built-in SVG themes.
func NewSVGRenderer(builtinFS fs.FS, loadExt ThemeLoader) (*SVGRenderer, error) {
	ctx, err := resvg.New(false)
	if err != nil {
		return nil, err
	}
	icons, err := loadAgentIconDataURLs()
	if err != nil {
		ctx.Close()
		return nil, err
	}
	r := &SVGRenderer{
		ctx:          ctx,
		agentIcons:   icons,
		loadExt:      loadExt,
		measureCache: map[measureKey]float64{},
		externals:    map[string]*CompiledTheme{},
	}
	r.funcs = r.buildFuncMap()
	if builtinFS != nil {
		builtins, err := LoadBuiltinThemes(builtinFS, icons, r.funcs)
		if err != nil {
			ctx.Close()
			return nil, err
		}
		r.builtins = builtins
	} else {
		r.builtins = map[string]*CompiledTheme{}
	}
	return r, nil
}

// SetPreviewActive configures a predicate telling whether any UI window currently needs a PNG preview.
// When false, PNG encoding for the preview is skipped during background rendering.
func (r *SVGRenderer) SetPreviewActive(fn func() bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.previewActive = fn
}

// Close releases the underlying native resvg context.
func (r *SVGRenderer) Close() {
	if r.ctx != nil {
		r.ctx.Close()
	}
}

// InvalidateExternals clears cached compiled external styles after style import or deletion.
func (r *SVGRenderer) InvalidateExternals() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.externals)
	r.cacheKey = ""
	r.cachePNG = nil
}

// ValidateThemeFiles checks whether raw files form a valid, compilable SVG theme that renders cleanly.
func (r *SVGRenderer) ValidateThemeFiles(files map[string][]byte) (Theme, error) {
	ct, err := CompileThemeFiles(files, r.agentIcons, r.funcs)
	if err != nil {
		return Theme{}, err
	}
	// Dry-render with empty waiting data to catch runtime template or SVG parse errors at import time.
	rc := RenderContext{
		Width:          ct.Meta.Width,
		Height:         ct.Meta.Height,
		Available:      false,
		WaitingMessage: "Waiting for Hub",
		ServiceMessage: "Waiting for Hub",
		Icons:          r.agentIcons,
	}
	svg, err := executeTheme(ct, rc)
	if err != nil {
		return Theme{}, err
	}
	if _, err := r.ctx.Render(svg, ct.Meta.Width, ct.Meta.Height); err != nil {
		return Theme{}, err
	}
	return ct.Meta, nil
}

// BuiltinThemes returns metadata for all compiled built-in themes.
func (r *SVGRenderer) BuiltinThemes() map[string]Theme {
	out := make(map[string]Theme, len(r.builtins))
	for id, ct := range r.builtins {
		out[id] = ct.Meta
	}
	return out
}

func (r *SVGRenderer) resolveTheme(id string) (*CompiledTheme, error) {
	if ct, ok := r.builtins[id]; ok {
		return ct, nil
	}
	r.mu.Lock()
	ct, ok := r.externals[id]
	r.mu.Unlock()
	if ok {
		return ct, nil
	}
	if r.loadExt == nil {
		return nil, fmt.Errorf("unknown display theme: %s", id)
	}
	files, err := r.loadExt(id)
	if err != nil {
		return nil, err
	}
	ct, err = CompileThemeFiles(files, r.agentIcons, r.funcs)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.externals[id] = ct
	r.mu.Unlock()
	return ct, nil
}

// RenderPrepared implements the frame rendering pipeline natively using resvg.
func (r *SVGRenderer) RenderPrepared(ctx context.Context, request FrameRequest, pages int, presence <-chan struct{}) (Frame, error) {
	if ctx.Err() != nil {
		return Frame{}, ctx.Err()
	}
	select {
	case <-presence:
		return Frame{}, errPresenceChanged
	default:
	}

	ct, err := r.resolveTheme(request.Theme)
	if err != nil {
		return Frame{}, &StyleFailure{Loading: true, Cause: err}
	}
	if ct.Meta.Width != request.Width || ct.Meta.Height != request.Height {
		return Frame{}, &StyleFailure{Loading: true, Cause: fmt.Errorf("theme %s size %dx%d does not match request %dx%d", request.Theme, ct.Meta.Width, ct.Meta.Height, request.Width, request.Height)}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	rc := r.prepareContext(ct, request.Data)
	svgBytes, err := executeTheme(ct, rc)
	if err != nil {
		return Frame{}, &StyleFailure{Cause: err}
	}

	// Reuse the upright RGBA raster when only shiftX/shiftY changed (e.g., 3-minute burn-in shift).
	svgKey := request.Theme + "\x00" + string(svgBytes)
	var upright *image.RGBA
	if r.cacheKey == svgKey && r.cacheRGBA != nil && r.cacheWidth == request.Width && r.cacheHeight == request.Height {
		upright = r.cacheRGBA
	} else {
		if r.cacheRGBA == nil || r.cacheWidth != request.Width || r.cacheHeight != request.Height {
			r.cacheRGBA = image.NewRGBA(image.Rect(0, 0, request.Width, request.Height))
			r.cacheWidth, r.cacheHeight = request.Width, request.Height
		}
		if err := r.ctx.RenderInto(svgBytes, request.Width, request.Height, r.cacheRGBA); err != nil {
			r.cacheKey = ""
			r.cachePNG = nil
			if errors.Is(err, resvg.ErrInvalidSVG) {
				return Frame{}, &StyleFailure{Cause: err}
			}
			return Frame{}, err
		}
		r.cacheKey = svgKey
		r.cachePNG = nil
		upright = r.cacheRGBA
	}

	frame := Frame{
		Request:      request,
		OutputFormat: request.OutputFormat,
		Pages:        pages,
		presence:     presence,
	}

	// Build shifted upright image for device output (preview stays unshifted).
	deviceUpright := upright
	if request.ShiftX != 0 || request.ShiftY != 0 {
		deviceUpright = r.applyShift(upright, request.ShiftX, request.ShiftY)
	}

	fastPNG := png.Encoder{CompressionLevel: png.BestSpeed}
	switch request.OutputFormat {
	case "jpeg":
		rot := r.rotate90CW(deviceUpright)
		r.jpegBuf.Reset()
		if err := jpeg.Encode(&r.jpegBuf, rot, &jpeg.Options{Quality: 85}); err != nil {
			return Frame{}, fmt.Errorf("encode jpeg: %w", err)
		}
		frame.DeviceImage = append([]byte(nil), r.jpegBuf.Bytes()...)
		frame.JPEG = frame.DeviceImage
	case "rgb565":
		rgb := r.rgbaToRGB565(deviceUpright)
		frame.DeviceImage = append([]byte(nil), rgb...)
	case "png":
		r.pngBuf.Reset()
		if err := fastPNG.Encode(&r.pngBuf, deviceUpright); err != nil {
			return Frame{}, fmt.Errorf("encode device png: %w", err)
		}
		frame.DeviceImage = append([]byte(nil), r.pngBuf.Bytes()...)
	}

	// Only encode preview PNG when UI preview is active (or in server mode).
	needPreview := r.previewActive == nil || r.previewActive()
	if needPreview {
		if len(r.cachePNG) == 0 {
			r.pngBuf.Reset()
			if err := fastPNG.Encode(&r.pngBuf, upright); err != nil {
				return Frame{}, fmt.Errorf("encode preview png: %w", err)
			}
			r.cachePNG = append([]byte(nil), r.pngBuf.Bytes()...)
		}
		frame.PNG = append([]byte(nil), r.cachePNG...)
	}

	return frame, nil
}

// RenderPreviewPNG renders an upright PNG data URL for any style ID (used by Preview and Styles list).
func (r *SVGRenderer) RenderPreviewPNG(themeID string, data ThemeData) (string, error) {
	ct, err := r.resolveTheme(themeID)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rc := r.prepareContext(ct, data)
	svgBytes, err := executeTheme(ct, rc)
	if err != nil {
		return "", err
	}
	img, err := r.ctx.Render(svgBytes, ct.Meta.Width, ct.Meta.Height)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	fastPNG := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := fastPNG.Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// RenderRGBA renders an upright RGBA image directly (useful for testing and pixel comparison).
func (r *SVGRenderer) RenderRGBA(themeID string, data ThemeData) (*image.RGBA, error) {
	ct, err := r.resolveTheme(themeID)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rc := r.prepareContext(ct, data)
	svgBytes, err := executeTheme(ct, rc)
	if err != nil {
		return nil, err
	}
	return r.ctx.Render(svgBytes, ct.Meta.Width, ct.Meta.Height)
}

// RenderSVGInto rasterizes an arbitrary SVG document using the shared resvg font context.
func (r *SVGRenderer) RenderSVGInto(svg []byte, width, height int, dst *image.RGBA) error {
	return r.ctx.RenderInto(svg, width, height, dst)
}

func (r *SVGRenderer) prepareContext(ct *CompiledTheme, data ThemeData) RenderContext {
	// Adjust token font sizes using real font metrics from resvg (mirrors previous Canvas measureText rule).
	w, h := ct.Meta.Width, ct.Meta.Height
	tokens := append([]ThemeToken(nil), data.Tokens...)
	var svc *ServicePage
	if data.Service != nil {
		copied := *data.Service
		copied.Tokens = append([]ThemeToken(nil), data.Service.Tokens...)
		svc = &copied
	}
	shrink := ct.Meta.DataLayout == "bars" || strings.HasPrefix(ct.Meta.DataLayout, "service-")
	if shrink {
		var list []ThemeToken
		if svc != nil {
			list = svc.Tokens
		} else {
			list = tokens
		}
		available := 290.0
		if svc != nil {
			if svc.Both && w > h {
				available = float64(w-24)*0.42 - 20
			} else {
				available = float64(w - 44)
			}
		}
		for i := range list {
			size := 42
			minSize := 20
			step := 2
			if svc != nil {
				if svc.Both && w < h {
					size = 20
				} else {
					size = 24
				}
				minSize = 1
				step = 1
			}
			for size > minSize {
				tw := r.measureText("Yu Gothic", 700, float64(size), list[i].TokensText)
				cw := 0.0
				if svc != nil {
					cw = r.measureText("Yu Gothic", 500, float64(size), list[i].CostText)
				}
				if math.Max(tw, cw) <= available {
					break
				}
				size -= step
			}
			list[i].TokensFontSize = size
		}
	}
	return RenderContext{
		Width:          w,
		Height:         h,
		Available:      data.Available,
		WaitingMessage: data.WaitingMessage,
		Tokens:         tokens,
		GaugePanels:    data.GaugePanels,
		BarColumns:     data.BarColumns,
		Service:        svc,
		ServiceMessage: data.ServiceMessage,
		Icons:          r.agentIcons,
	}
}

func executeTheme(ct *CompiledTheme, rc RenderContext) ([]byte, error) {
	var buf bytes.Buffer
	if err := ct.Template.Execute(&buf, rc); err != nil {
		return nil, fmt.Errorf("execute theme %s: %w", ct.Meta.ID, err)
	}
	return InjectStylesheet(buf.Bytes(), ct.Stylesheet), nil
}

// applyShift translates src by (shiftX, shiftY), filling exposed edges with the top-left pixel color.
func (r *SVGRenderer) applyShift(src *image.RGBA, shiftX, shiftY int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if r.shiftBuf == nil || r.shiftBuf.Bounds().Dx() != w || r.shiftBuf.Bounds().Dy() != h {
		r.shiftBuf = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	dst := r.shiftBuf
	// Only paint the exposed strips. Interior pixels are overwritten by copy.
	shiftX, shiftY = max(-w, min(w, shiftX)), max(-h, min(h, shiftY))
	left, right := max(0, shiftX)*4, (w+min(0, shiftX))*4
	fill := func(row []byte) {
		if len(row) == 0 {
			return
		}
		copy(row, src.Pix[:4])
		for n := 4; n < len(row); n *= 2 {
			copy(row[n:], row[:n])
		}
	}
	for y := 0; y < h; y++ {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
		sy := y - shiftY
		if sy < 0 || sy >= h {
			fill(row)
			continue
		}
		fill(row[:left])
		fill(row[right:])
		start := sy*src.Stride + max(0, -shiftX)*4
		copy(row[left:right], src.Pix[start:start+right-left])
	}
	return dst
}

// rotate90CW rotates an upright WxH image 90 degrees clockwise into an HxW image for TURZX 9.2-inch.
func (r *SVGRenderer) rotate90CW(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if r.rotatedBuf == nil || r.rotatedBuf.Bounds().Dx() != h || r.rotatedBuf.Bounds().Dy() != w {
		r.rotatedBuf = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	dst := r.rotatedBuf
	if w <= 0 || h <= 0 {
		return dst
	}

	sPix, dPix := src.Pix, dst.Pix
	sStride, dStride := src.Stride, dst.Stride

	const (
		tileX     = 32
		tileY     = 32
		alphaMask = uint64(0xff000000ff000000)
		hiMask    = uint64(0xffffffff00000000)
	)

	w2 := w &^ 1
	h4 := h &^ 3

	// Cache- and TLB-blocked 2x4 micro-kernel processing 8 pixels per iteration.
	for x0 := 0; x0 < w2; x0 += tileX {
		xMax := min(x0+tileX, w2)
		sxStart := x0 * 4
		span := (xMax - x0) * 4
		for y0 := 0; y0 < h4; y0 += tileY {
			yMax := min(y0+tileY, h4)
			for y := y0; y < yMax; y += 4 {
				off0 := (y+0)*sStride + sxStart
				off1 := (y+1)*sStride + sxStart
				off2 := (y+2)*sStride + sxStart
				off3 := (y+3)*sStride + sxStart
				sRow0 := sPix[off0 : off0+span]
				sRow1 := sPix[off1 : off1+span]
				sRow2 := sPix[off2 : off2+span]
				sRow3 := sPix[off3 : off3+span]

				dx4 := (h - 4 - y) * 4
				di := x0*dStride + dx4
				for sx := 0; sx <= span-8; sx += 8 {
					dRow0 := dPix[di : di+16]
					dRow1 := dPix[di+dStride : di+dStride+16]

					s2 := binary.LittleEndian.Uint64(sRow2[sx:sx+8]) | alphaMask
					s3 := binary.LittleEndian.Uint64(sRow3[sx:sx+8]) | alphaMask
					binary.LittleEndian.PutUint64(dRow0[0:8], uint64(uint32(s3))|(s2<<32))
					binary.LittleEndian.PutUint64(dRow1[0:8], (s3>>32)|(s2&hiMask))

					s0 := binary.LittleEndian.Uint64(sRow0[sx:sx+8]) | alphaMask
					s1 := binary.LittleEndian.Uint64(sRow1[sx:sx+8]) | alphaMask
					binary.LittleEndian.PutUint64(dRow0[8:16], uint64(uint32(s1))|(s0<<32))
					binary.LittleEndian.PutUint64(dRow1[8:16], (s1>>32)|(s0&hiMask))

					di += dStride * 2
				}
			}
		}
	}

	// Trailing odd source column (maps to the last destination row).
	if w2 < w {
		dRow := dPix[w2*dStride : w2*dStride+h*4]
		sx := w2 * 4
		for y := 0; y < h4; y++ {
			si := y*sStride + sx
			di := (h - 1 - y) * 4
			v := binary.LittleEndian.Uint32(sPix[si:si+4]) | 0xff000000
			binary.LittleEndian.PutUint32(dRow[di:di+4], v)
		}
	}

	// Trailing 1..3 source rows across full width.
	if h4 < h {
		for x := 0; x < w; x++ {
			dRow := dPix[x*dStride : x*dStride+h*4]
			sx := x * 4
			for y := h4; y < h; y++ {
				si := y*sStride + sx
				di := (h - 1 - y) * 4
				v := binary.LittleEndian.Uint32(sPix[si:si+4]) | 0xff000000
				binary.LittleEndian.PutUint32(dRow[di:di+4], v)
			}
		}
	}

	return dst
}

// rgbaToRGB565 converts an upright RGBA image directly into little-endian RGB565 bytes for 3.5-inch TURZX.
func (r *SVGRenderer) rgbaToRGB565(src *image.RGBA) []byte {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	need := w * h * 2
	if cap(r.rgb565Buf) < need {
		r.rgb565Buf = make([]byte, need)
	}
	out := r.rgb565Buf[:need]
	sPix := src.Pix
	sStride := src.Stride
	i := 0
	for y := 0; y < h; y++ {
		row := y * sStride
		for x := 0; x < w; x++ {
			si := row + x*4
			pixel := uint16(sPix[si]>>3)<<11 | uint16(sPix[si+1]>>2)<<5 | uint16(sPix[si+2]>>3)
			out[i] = byte(pixel)
			out[i+1] = byte(pixel >> 8)
			i += 2
		}
	}
	return out
}

func (r *SVGRenderer) buildFuncMap() template.FuncMap {
	toFloat := func(v any) float64 {
		switch n := v.(type) {
		case int:
			return float64(n)
		case int64:
			return float64(n)
		case float64:
			return n
		case *float64:
			if n == nil {
				return 0
			}
			return *n
		default:
			return 0
		}
	}
	return template.FuncMap{
		"xml":   xmlEscape,
		"upper": strings.ToUpper,
		"lower": strings.ToLower,
		"add":   func(a, b int) int { return a + b },
		"sub":   func(a, b int) int { return a - b },
		"mul":   func(a, b int) int { return a * b },
		"div": func(a, b int) int {
			if b == 0 {
				return 0
			}
			return a / b
		},
		"addf": func(a, b any) float64 { return toFloat(a) + toFloat(b) },
		"subf": func(a, b any) float64 { return toFloat(a) - toFloat(b) },
		"mulf": func(a, b any) float64 { return toFloat(a) * toFloat(b) },
		"divf": func(a, b any) float64 {
			d := toFloat(b)
			if d == 0 {
				return 0
			}
			return toFloat(a) / d
		},
		"minf":  func(a, b any) float64 { return math.Min(toFloat(a), toFloat(b)) },
		"maxf":  func(a, b any) float64 { return math.Max(toFloat(a), toFloat(b)) },
		"clamp": func(v, lo, hi any) float64 { return math.Max(toFloat(lo), math.Min(toFloat(hi), toFloat(v))) },
		"fmt1":  func(v any) string { return fmt.Sprintf("%.1f", toFloat(v)) },
		"fmt2":  func(v any) string { return fmt.Sprintf("%.2f", toFloat(v)) },
		"deref": func(p *float64) float64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"arcPath": func(cx, cy, radius, percent any) string {
			return ArcPath(toFloat(cx), toFloat(cy), toFloat(radius), toFloat(percent))
		},
		"iconURL": func(path string) string {
			if path == "" {
				return ""
			}
			if strings.HasPrefix(path, "data:") {
				return path
			}
			return r.agentIcons[path]
		},
		"textWidth": func(family string, weight int, size any, text string) float64 {
			return r.measureText(family, weight, toFloat(size), text)
		},
		"truncate": func(family string, weight int, size, maxWidth any, text string) string {
			mw := toFloat(maxWidth)
			sz := toFloat(size)
			if mw <= 0 || r.measureText(family, weight, sz, text) <= mw {
				return text
			}
			runes := []rune(text)
			ell := "…"
			lo, hi := 0, len(runes)
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if r.measureText(family, weight, sz, string(runes[:mid])+ell) <= mw {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			if lo == 0 {
				return ell
			}
			return string(runes[:lo]) + ell
		},
		"barOffsetY": func(contracts []ThemeContract, idx int) int {
			y := 0
			for i := 0; i < idx && i < len(contracts); i++ {
				y += headerHeight + len(contracts[i].Windows)*rowHeight + stackGap
			}
			return y
		},
		"panelOffsetX": func(panels []ThemeContract, idx int) int {
			cols := 0
			for i := 0; i < idx && i < len(panels); i++ {
				cols += panels[i].Span
			}
			return 8 + cols*272 + 7
		},
		"panelWidth": func(span int) int {
			return span*272 - 14
		},
	}
}

func (r *SVGRenderer) measureText(family string, weight int, size float64, text string) float64 {
	if text == "" {
		return 0
	}
	key := measureKey{family: family, weight: weight, size: int(math.Round(size * 10)), text: text}
	r.measureMu.Lock()
	if w, ok := r.measureCache[key]; ok {
		r.measureMu.Unlock()
		return w
	}
	r.measureMu.Unlock()
	w := r.ctx.MeasureText(family, weight, size, text)
	r.measureMu.Lock()
	if len(r.measureCache) >= 2048 {
		clear(r.measureCache)
	}
	r.measureCache[key] = w
	r.measureMu.Unlock()
	return w
}

func loadAgentIconDataURLs() (map[string]string, error) {
	entries, err := iconFiles.ReadDir("icons")
	if err != nil {
		return nil, err
	}
	icons := make(map[string]string, len(entries))
	for _, entry := range entries {
		data, err := iconFiles.ReadFile("icons/" + entry.Name())
		if err != nil {
			return nil, err
		}
		icons["/assets/agents/"+entry.Name()] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return icons, nil
}

// Render is a compatibility helper for unit tests rendering a single large style.
func (r *SVGRenderer) Render(ctx context.Context, stats *usage.Stats, now time.Time, source string, style Style, page int) (Frame, error) {
	data := themeData(stats, now, source, page)
	pages := data.GaugePages
	if style == Bars {
		pages = data.BarPages
	}
	req := FrameRequest{
		Theme:        strings.ToLower(string(style)),
		Data:         data,
		Width:        Width,
		Height:       Height,
		OutputFormat: "jpeg",
	}
	return r.RenderPrepared(ctx, req, pages, nil)
}

var _ = errors.New
