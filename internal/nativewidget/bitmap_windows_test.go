package nativewidget

import (
	"bytes"
	"image"
	"testing"
)

type paintedFrames struct{ calls int }

func (r *paintedFrames) RenderSVGInto(svg []byte, w, h int, dst *image.RGBA) error {
	r.calls++
	copy(dst.Pix, []byte{1, 2, 3, 255, 4, 5, svg[0], 128})
	return nil
}

func TestBitmapReuseAndColourOrder(t *testing.T) {
	renderer := &paintedFrames{}
	m := Manager{renderer: renderer}
	for _, value := range []byte{6, 6, 7} {
		layout := Layout{SVG: []byte{value}}
		prev := m.bitmap
		if !m.prepareBitmap(layout, 2, 1) || (prev != nil && prev != m.bitmap) ||
			!bytes.Equal(m.bitmap.Pix, []byte{3, 2, 1, 255, value, 5, 4, 128}) {
			t.Fatalf("expected one bitmap in BGRA order for %v", value)
		}
		m.layout = layout
	}
	if renderer.calls != 2 || !m.prepareBitmap(m.layout, 1, 2) || renderer.calls != 3 || !m.matchesSize(1, 2) {
		t.Fatal("render only when pixels or dimensions change")
	}
}
