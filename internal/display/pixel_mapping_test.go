package display

import (
	"image"
	"testing"
)

func TestDisplayPixelMapping(t *testing.T) {
	r := &SVGRenderer{}
	for _, size := range []image.Point{{1920, 462}, {480, 320}, {37, 19}, {1, 1}} {
		w, h := size.X, size.Y
		src := image.NewRGBA(image.Rect(0, 0, w+7, h+5)).SubImage(image.Rect(3, 2, w+3, h+2)).(*image.RGBA)
		for i := range src.Pix {
			src.Pix[i] = byte((i*71 + i/13) % 256)
		}
		rot := r.rotate90CW(src)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				want := src.RGBAAt(x+3, y+2)
				want.A = 255
				if rot.RGBAAt(h-y-1, x) != want {
					t.Fatalf("rotation mismatch at %d,%d for %v", x, y, size)
				}
			}
		}
		for _, shift := range shiftSteps {
			dx, dy := shift[0], shift[1]
			shifted := r.applyShift(src, dx, dy)
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					p := image.Pt(x-dx+3, y-dy+2)
					if !p.In(src.Bounds()) {
						p = src.Bounds().Min
					}
					if shifted.RGBAAt(x, y) != src.RGBAAt(p.X, p.Y) {
						t.Fatalf("shift %v mismatch at %d,%d for %v", shift, x, y, size)
					}
				}
			}
		}
	}
}

func BenchmarkLargeDisplayTransform(b *testing.B) {
	r := &SVGRenderer{}
	src := image.NewRGBA(image.Rect(0, 0, Width, Height))
	for i := range src.Pix {
		src.Pix[i] = byte(i * 33)
	}
	r.rotate90CW(r.applyShift(src, 4, -4))
	b.ReportAllocs()
	for b.Loop() {
		r.rotate90CW(r.applyShift(src, 4, -4))
	}
}
