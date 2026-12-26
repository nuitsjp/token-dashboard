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
	"reflect"
	"strings"
	"sync"
	"text/template"

	"token-monitor-turzx/internal/resvg"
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

// png keeps the last image in its encoder buffer. Let the GC release both when previews go idle.
type pngBuffers struct{ pool sync.Pool }

func (p *pngBuffers) Get() *png.EncoderBuffer {
	buf, _ := p.pool.Get().(*png.EncoderBuffer)
	return buf
}

func (p *pngBuffers) Put(buf *png.EncoderBuffer) { p.pool.Put(buf) }

type renderedSVG struct {
	theme *CompiledTheme
	svg   []byte
}

func (s *renderedSVG) set(ct *CompiledTheme, svg []byte) {
	s.theme = ct
	s.svg = append(s.svg[:0], svg...)
}

func (s renderedSVG) matches(ct *CompiledTheme, svg []byte) bool {
	return s.theme == ct && bytes.Equal(s.svg, svg)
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
	cacheKey      renderedSVG
	cacheData     ThemeData
	cacheRGBA     *image.RGBA
	cacheRGB565   []byte
	cachePNG      []byte
	previewKey    renderedSVG
	previewURL    string
	shiftBuf      *image.RGBA
	rotatedBuf    *image.RGBA
	templateBuf   bytes.Buffer
	jpegBuf       bytes.Buffer
	pngBuf        bytes.Buffer
	pngEncoder    png.Encoder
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
		pngEncoder:   png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &pngBuffers{}},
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

// SetPreviewActive controls whether device frames also include a PNG for recording.
// Interactive previews can still be rendered on demand.
func (r *SVGRenderer) SetPreviewActive(fn func() bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.previewActive = fn
}

// ReleasePreview drops UI-only buffers while preserving the device raster and
// the last request, so Preview can reconstruct the same image on reopening.
func ReleasePreview(s *Service) {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	s.mu.Lock()
	s.preview = ""
	s.mu.Unlock()

	r := s.Renderer
	r.mu.Lock()
	defer r.mu.Unlock()
	r.previewKey = renderedSVG{}
	r.previewURL = ""
	r.cachePNG = nil
	r.pngBuf = bytes.Buffer{}
	r.pngEncoder.BufferPool = &pngBuffers{}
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
	r.cacheKey = renderedSVG{}
	r.cacheData = ThemeData{}
	r.cacheRGB565 = nil
	r.cachePNG = nil
	r.previewKey = renderedSVG{}
	r.previewURL = ""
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
	svg, err := executeTheme(&bytes.Buffer{}, ct, rc)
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

	if err := r.prepareUpright(ct, request.Data); err != nil {
		return Frame{}, err
	}
	upright := r.cacheRGBA
	needPreview := r.previewActive == nil || r.previewActive()

	frame := Frame{
		Request:      request,
		OutputFormat: request.OutputFormat,
		Pages:        pages,
		presence:     presence,
	}

	// Build shifted upright image for device output (preview stays unshifted).
	deviceUpright := upright
	shifted := request.ShiftX != 0 || request.ShiftY != 0
	if shifted && request.OutputFormat != "rgb565" {
		deviceUpright = r.applyShift(upright, request.ShiftX, request.ShiftY)
	}

	switch request.OutputFormat {
	case "jpeg":
		// JPEG and the optional upright preview use separate output buffers.
		// Join the encoder before returning or releasing r.mu.
		var previewDone chan error
		if needPreview && len(r.cachePNG) == 0 {
			previewDone = make(chan error, 1)
			go func() { previewDone <- r.encodePreview(upright) }()
		}
		rot := r.rotate90CW(deviceUpright)
		r.jpegBuf.Reset()
		err := jpeg.Encode(&r.jpegBuf, rot, &jpeg.Options{Quality: 85})
		if previewDone != nil {
			if err := <-previewDone; err != nil {
				return Frame{}, err
			}
		}
		if err != nil {
			return Frame{}, fmt.Errorf("encode jpeg: %w", err)
		}
		frame.DeviceImage = append([]byte(nil), r.jpegBuf.Bytes()...)
	case "rgb565":
		// Packing is independent of translation. Keep the upright pixels packed
		// so a burn-in shift only copies rows into the queued device frame.
		if len(r.cacheRGB565) == 0 {
			r.cacheRGB565 = rgbaToRGB565(r.cacheRGB565, upright)
		}
		if shifted {
			frame.DeviceImage = make([]byte, len(r.cacheRGB565))
			shiftPixels(frame.DeviceImage, r.cacheRGB565, request.Width*2, request.Width, request.Height, 2, request.ShiftX, request.ShiftY)
		} else {
			frame.DeviceImage = bytes.Clone(r.cacheRGB565)
		}
	case "png":
		r.pngBuf.Reset()
		if err := r.pngEncoder.Encode(&r.pngBuf, deviceUpright); err != nil {
			return Frame{}, fmt.Errorf("encode device png: %w", err)
		}
		frame.DeviceImage = append([]byte(nil), r.pngBuf.Bytes()...)
		if deviceUpright == upright {
			r.cachePNG = frame.DeviceImage
		}
	}

	// Only encode preview PNG when UI preview is active (or in server mode).
	if needPreview {
		if len(r.cachePNG) == 0 {
			if err := r.encodePreview(upright); err != nil {
				return Frame{}, err
			}
		}
		frame.PNG = r.cachePNG
	}

	return frame, nil
}

func (r *SVGRenderer) encodePreview(img *image.RGBA) error {
	r.pngBuf.Reset()
	if err := r.pngEncoder.Encode(&r.pngBuf, img); err != nil {
		return fmt.Errorf("encode preview png: %w", err)
	}
	r.cachePNG = bytes.Clone(r.pngBuf.Bytes())
	return nil
}

// FrameRequest snapshots are immutable. A shift alone needs neither template
// execution nor rasterization. Changed inputs can still produce the same SVG.
func (r *SVGRenderer) prepareUpright(ct *CompiledTheme, data ThemeData) error {
	if r.cacheKey.theme == ct && reflect.DeepEqual(r.cacheData, data) {
		return nil
	}
	svg, err := executeTheme(&r.templateBuf, ct, r.prepareContext(ct, data))
	if err != nil {
		return &StyleFailure{Cause: err}
	}
	if !r.cacheKey.matches(ct, svg) {
		bounds := image.Rect(0, 0, ct.Meta.Width, ct.Meta.Height)
		if r.cacheRGBA == nil || r.cacheRGBA.Bounds() != bounds {
			r.cacheRGBA = image.NewRGBA(bounds)
		}
		r.cachePNG = nil
		r.cacheRGB565 = r.cacheRGB565[:0]
		if err := r.ctx.RenderInto(svg, ct.Meta.Width, ct.Meta.Height, r.cacheRGBA); err != nil {
			r.cacheKey = renderedSVG{}
			if errors.Is(err, resvg.ErrInvalidSVG) {
				return &StyleFailure{Cause: err}
			}
			return err
		}
		r.cacheKey.set(ct, svg)
	}
	r.cacheData = data
	return nil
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
	svgBytes, err := executeTheme(&r.templateBuf, ct, rc)
	if err != nil {
		return "", err
	}
	if r.previewKey.matches(ct, svgBytes) {
		return r.previewURL, nil
	}
	// Reuse the device's upright raster when opening Preview. Browsing another
	// style must not evict that raster or its unshifted PNG.
	img, encoded := r.cacheRGBA, r.cachePNG
	if !r.cacheKey.matches(ct, svgBytes) {
		img, err = r.ctx.Render(svgBytes, ct.Meta.Width, ct.Meta.Height)
		if err != nil {
			return "", err
		}
		encoded = nil
	}
	if len(encoded) == 0 {
		r.pngBuf.Reset()
		if err := r.pngEncoder.Encode(&r.pngBuf, img); err != nil {
			return "", err
		}
		encoded = r.pngBuf.Bytes()
	}
	r.previewKey.set(ct, svgBytes)
	r.previewURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded)
	return r.previewURL, nil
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
	svgBytes, err := executeTheme(&r.templateBuf, ct, rc)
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
	tokens, svc := data.Tokens, data.Service
	shrink := ct.Meta.DataLayout == "bars" || strings.HasPrefix(ct.Meta.DataLayout, "service-")
	if shrink {
		var list []ThemeToken
		if svc != nil {
			copied := *svc
			copied.Tokens = append([]ThemeToken(nil), svc.Tokens...)
			svc = &copied
			list = svc.Tokens
		} else {
			tokens = append([]ThemeToken(nil), tokens...)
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

// The returned SVG is valid until the next use of buf.
func executeTheme(buf *bytes.Buffer, ct *CompiledTheme, rc RenderContext) ([]byte, error) {
	buf.Reset()
	if err := ct.Template.Execute(buf, rc); err != nil {
		return nil, fmt.Errorf("execute theme %s: %w", ct.Meta.ID, err)
	}
	buf.Grow(len(ct.styleTag))
	return insertStyleTag(buf.Bytes(), ct.styleTag), nil
}

// applyShift translates src by (shiftX, shiftY), filling exposed edges with the top-left pixel color.
func (r *SVGRenderer) applyShift(src *image.RGBA, shiftX, shiftY int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if r.shiftBuf == nil || r.shiftBuf.Bounds().Dx() != w || r.shiftBuf.Bounds().Dy() != h {
		r.shiftBuf = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	shiftPixels(r.shiftBuf.Pix, src.Pix, src.Stride, w, h, 4, shiftX, shiftY)
	return r.shiftBuf
}

func shiftPixels(dst, src []byte, stride, w, h, pixelBytes, shiftX, shiftY int) {
	// Only paint the exposed strips. Interior pixels are overwritten by copy.
	shiftX, shiftY = max(-w, min(w, shiftX)), max(-h, min(h, shiftY))
	left, right := max(0, shiftX)*pixelBytes, (w+min(0, shiftX))*pixelBytes
	fill := func(row []byte) {
		if len(row) == 0 {
			return
		}
		copy(row, src[:pixelBytes])
		for n := pixelBytes; n < len(row); n *= 2 {
			copy(row[n:], row[:n])
		}
	}
	for y := 0; y < h; y++ {
		row := dst[y*w*pixelBytes : (y+1)*w*pixelBytes]
		sy := y - shiftY
		if sy < 0 || sy >= h {
			fill(row)
			continue
		}
		fill(row[:left])
		fill(row[right:])
		start := sy*stride + max(0, -shiftX)*pixelBytes
		copy(row[left:right], src[start:start+right-left])
	}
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
func rgbaToRGB565(buf []byte, src *image.RGBA) []byte {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if cap(buf) < w*h*2 {
		buf = make([]byte, w*h*2)
	}
	out := buf[:w*h*2]
	// Apply the same RGB masks to two independent 32-bit RGBA lanes, then
	// place the resulting 16-bit pixels next to each other in little-endian order.
	pack := func(rgba uint64) uint32 {
		const lanes = 1 | 1<<32
		pixels := (rgba&(0xf8*lanes))<<8 |
			(rgba&(0xfc00*lanes))>>5 |
			(rgba&(0xf80000*lanes))>>19
		return uint32(pixels | pixels>>16)
	}
	for y := 0; y < h; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		dst := out[y*w*2 : (y+1)*w*2]
		x := 0
		for ; x+1 < w; x += 2 {
			binary.LittleEndian.PutUint32(dst[x*2:], pack(binary.LittleEndian.Uint64(row[x*4:])))
		}
		if x < w {
			last := binary.LittleEndian.Uint32(row[x*4:])
			binary.LittleEndian.PutUint16(dst[x*2:], uint16(pack(uint64(last))))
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
