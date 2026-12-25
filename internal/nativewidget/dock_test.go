package nativewidget

import (
	"image"
	"testing"
)

var testWork = image.Rect(0, 0, 1920, 1032)

func widgetAt(x, y int) image.Rectangle { return image.Rect(x, y, x+296, y+432) }

func TestPlanOpen(t *testing.T) {
	size := image.Pt(1626, 880)
	for _, c := range []struct {
		name         string
		widget, want image.Rectangle
	}{
		{"right edge grows left", widgetAt(1608, 16), image.Rect(278, 16, 1904, 896)},
		{"left edge grows right", widgetAt(16, 16), image.Rect(16, 16, 1642, 896)},
		{"bottom grows up", widgetAt(1608, 584), image.Rect(278, 152, 1904, 1032)},
		{"center stays on the screen", widgetAt(900, 100), image.Rect(0, 100, 1626, 980)},
	} {
		if got := planOpen(testWork, c.widget, size); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	small := image.Rect(-1280, 0, 0, 680)
	if got := planOpen(small, image.Rect(-312, 16, -16, 448), size); got != small {
		t.Errorf("small screen: %v", got)
	}
}

func TestPlanClose(t *testing.T) {
	placed, home := image.Rect(278, 16, 1904, 896), widgetAt(1608, 16)
	for _, c := range []struct {
		name         string
		window, want image.Rectangle
	}{
		{"not moved", placed, home},
		{"only resized", image.Rect(500, 16, 1904, 800), home},
		{"moved to the left", image.Rect(20, 60, 1646, 940), widgetAt(20, 60)},
		{"moved to the right", image.Rect(294, 60, 1920, 940), widgetAt(1624, 60)},
		{"partly off screen", image.Rect(900, 800, 2526, 1680), widgetAt(1624, 600)},
	} {
		if got := planClose(testWork, c.window, placed, home); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
