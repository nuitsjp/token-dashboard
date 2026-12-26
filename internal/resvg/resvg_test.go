//go:build windows

package resvg

import (
	"bytes"
	"testing"
)

func TestRenderAndMeasure(t *testing.T) {
	ctx, err := New(false)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer ctx.Close()

	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="60" viewBox="0 0 120 60">
		<rect width="120" height="60" fill="#0f1117"/>
		<rect x="10" y="10" width="40" height="20" fill="#7466e0"/>
		<text x="10" y="50" font-family="Yu Gothic" font-weight="700" font-size="16" fill="#e8eaf0">12,345</text>
	</svg>`)
	img, err := ctx.Render(svg, 120, 60)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	bg := img.RGBAAt(0, 0)
	if bg.R != 0x0f || bg.G != 0x11 || bg.B != 0x17 || bg.A != 0xff {
		t.Fatalf("unexpected background pixel: %+v", bg)
	}
	accent := img.RGBAAt(20, 20)
	if accent.R != 0x74 || accent.G != 0x66 || accent.B != 0xe0 || accent.A != 0xff {
		t.Fatalf("unexpected rect pixel: %+v", accent)
	}
	w := ctx.MeasureText("Yu Gothic", 700, 34, "12,345,678")
	if w <= 100 || w >= 400 {
		t.Fatalf("unexpected measured text width: %v", w)
	}
}

func TestRejectedDocumentKeepsExistingPixels(t *testing.T) {
	ctx, err := New(false)
	if err != nil {
		t.Fatal(err)
	}
	defer ctx.Close()
	img, err := ctx.Render([]byte(`<svg width="2" height="2" xmlns="http://www.w3.org/2000/svg"><rect width="2" height="2" fill="#854920"/></svg>`), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	before := bytes.Clone(img.Pix)
	for _, invalid := range []string{"<svg", `<svg width="3" height="2" xmlns="http://www.w3.org/2000/svg"/>`} {
		if ctx.RenderInto([]byte(invalid), 2, 2, img) == nil || !bytes.Equal(before, img.Pix) {
			t.Fatal("invalid SVG replaced the previous frame")
		}
	}
}
