//go:build windows

// Package resvg wraps the bundled native resvg library without cgo.
package resvg

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

type nativeAPI struct {
	dll         *syscall.LazyDLL
	create      *syscall.LazyProc
	render      *syscall.LazyProc
	measureText *syscall.LazyProc
	destroy     *syscall.LazyProc
}

var (
	apiOnce sync.Once
	api     *nativeAPI
	apiErr  error
)

func loadAPI() (*nativeAPI, error) {
	apiOnce.Do(func() {
		path, err := locateDLL()
		if err != nil {
			apiErr = err
			return
		}
		dll := syscall.NewLazyDLL(path)
		if err := dll.Load(); err != nil {
			apiErr = fmt.Errorf("load resvg.dll (%s): %w", path, err)
			return
		}
		api = &nativeAPI{
			dll:         dll,
			create:      dll.NewProc("td_resvg_create"),
			render:      dll.NewProc("td_resvg_render"),
			measureText: dll.NewProc("td_resvg_measure_text"),
			destroy:     dll.NewProc("td_resvg_destroy"),
		}
	})
	return api, apiErr
}

// locateDLL searches next to the running executable first, then workspace bin/ and native target paths
// (for go test / development runs).
func locateDLL() (string, error) {
	if explicit := os.Getenv("TOKEN_DASHBOARD_RESVG_DLL"); explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, nil
		}
	}
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "resvg.dll"))
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 6; i++ {
			candidates = append(candidates,
				filepath.Join(dir, "bin", "resvg.dll"),
				filepath.Join(dir, "native", "resvg", "target", "release", "resvg.dll"),
			)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("resvg.dll not found; run node scripts/run.mjs setup")
}

// Context holds an initialized resvg font database and renders SVGs into RGBA buffers.
// All methods are safe for concurrent use.
type Context struct {
	mu  sync.Mutex
	api *nativeAPI
	ptr uintptr
}

// New creates a resvg rendering context backed by standard Windows fonts.
// When loadSystemFonts is false, only the core display fonts (Yu Gothic, Consolas, Segoe UI) are loaded
// to keep startup fast and memory usage minimal.
func New(loadSystemFonts bool) (*Context, error) {
	a, err := loadAPI()
	if err != nil {
		return nil, err
	}
	fontsDir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	fontNames := []string{
		"YuGothM.ttc",
		"YuGothB.ttc",
		"YuGothR.ttc",
		"consola.ttf",
		"consolab.ttf",
		"segoeui.ttf",
		"segoeuib.ttf",
		"seguisym.ttf",
	}
	var paths []string
	for _, name := range fontNames {
		p := filepath.Join(fontsDir, name)
		if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() {
			paths = append(paths, p)
		}
	}
	joined := strings.Join(paths, "\x00")
	family := "Yu Gothic"
	var joinedPtr uintptr
	if len(joined) > 0 {
		joinedBytes := []byte(joined)
		joinedPtr = uintptr(unsafe.Pointer(&joinedBytes[0]))
		defer func() { _ = joinedBytes }()
	}
	familyBytes := []byte(family)
	errBuf := make([]byte, 512)
	var loadSys uintptr
	if loadSystemFonts {
		loadSys = 1
	}
	ptr, _, _ := a.create.Call(
		joinedPtr,
		uintptr(len(joined)),
		uintptr(unsafe.Pointer(&familyBytes[0])),
		uintptr(len(familyBytes)),
		loadSys,
		uintptr(unsafe.Pointer(&errBuf[0])),
		uintptr(len(errBuf)),
	)
	if ptr == 0 {
		return nil, fmt.Errorf("resvg create: %s", cString(errBuf))
	}
	return &Context{api: a, ptr: ptr}, nil
}

// RenderInto rasterizes svg into dst (which must match width x height).
func (c *Context) RenderInto(svg []byte, width, height int, dst *image.RGBA) error {
	if len(svg) == 0 {
		return fmt.Errorf("%w: empty SVG document", ErrInvalidSVG)
	}
	if dst == nil || dst.Bounds().Dx() != width || dst.Bounds().Dy() != height || len(dst.Pix) != width*height*4 {
		return fmt.Errorf("invalid destination buffer for %dx%d", width, height)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ptr == 0 {
		return errors.New("resvg context is closed")
	}
	errBuf := make([]byte, 512)
	code, _, _ := c.api.render.Call(
		c.ptr,
		uintptr(unsafe.Pointer(&svg[0])),
		uintptr(len(svg)),
		uintptr(uint32(width)),
		uintptr(uint32(height)),
		uintptr(unsafe.Pointer(&dst.Pix[0])),
		uintptr(len(dst.Pix)),
		uintptr(unsafe.Pointer(&errBuf[0])),
		uintptr(len(errBuf)),
	)
	if int32(code) == 3 {
		return fmt.Errorf("%w: %s", ErrInvalidSVG, cString(errBuf))
	}
	if int32(code) != 0 {
		return fmt.Errorf("resvg render (%d): %s", int32(code), cString(errBuf))
	}
	return nil
}

// Render rasterizes svg into a freshly allocated image.RGBA.
func (c *Context) Render(svg []byte, width, height int) (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := c.RenderInto(svg, width, height, img); err != nil {
		return nil, err
	}
	return img, nil
}

// MeasureText returns the rendered width in pixels of a single-line string using the loaded fonts.
func (c *Context) MeasureText(family string, weight int, fontSize float64, text string) float64 {
	if text == "" || fontSize <= 0 {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ptr == 0 {
		return 0
	}
	var famPtr uintptr
	var famBytes []byte
	if family != "" {
		famBytes = []byte(family)
		famPtr = uintptr(unsafe.Pointer(&famBytes[0]))
	}
	txtBytes := []byte(text)
	milliSize := uint32(fontSize * 1000.0)
	r, _, _ := c.api.measureText.Call(
		c.ptr,
		famPtr,
		uintptr(len(famBytes)),
		uintptr(uint16(weight)),
		uintptr(milliSize),
		uintptr(unsafe.Pointer(&txtBytes[0])),
		uintptr(len(txtBytes)),
	)
	_ = famBytes
	_ = txtBytes
	val := int64(r)
	if val < 0 {
		return 0
	}
	return float64(val) / 1000.0
}

// Close releases the native resvg font database.
func (c *Context) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ptr != 0 {
		c.api.destroy.Call(c.ptr)
		c.ptr = 0
	}
}

func cString(buf []byte) string {
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}
