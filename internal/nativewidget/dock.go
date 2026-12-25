package nativewidget

import (
	"image"
	"math"
)

// The main window grows out of the collapsed widget and shows the widget as its
// right column. All rectangles are physical screen pixels.

// opensLeft picks the side with more room.
func opensLeft(work, widget image.Rectangle) bool {
	return widget.Min.X-work.Min.X > work.Max.X-widget.Max.X
}

// planOpen places the main window over the widget so that it grows toward the
// side with more room, and keeps it inside the work area.
func planOpen(work, widget image.Rectangle, size image.Point) image.Rectangle {
	size = image.Pt(min(max(size.X, widget.Dx()), work.Dx()), min(max(size.Y, widget.Dy()), work.Dy()))
	x := widget.Min.X
	if opensLeft(work, widget) {
		x = widget.Max.X - size.X
	}
	return at(work, x, widget.Min.Y, size)
}

// planClose returns where the collapsed widget goes: back to home unless the
// user moved the window, otherwise to the end closer to the screen edge.
func planClose(work, window, placed, home image.Rectangle) image.Rectangle {
	if window.Min.Y == placed.Min.Y && (window.Min.X == placed.Min.X || window.Max.X == placed.Max.X) {
		return home
	}
	x := window.Max.X - home.Dx()
	if window.Min.X+window.Max.X < work.Min.X+work.Max.X {
		x = window.Min.X
	}
	return at(work, x, window.Min.Y, home.Size())
}

// widgetColumn is the part of the main window that shows the widget.
func widgetColumn(window image.Rectangle, width int) image.Rectangle {
	window.Min.X = window.Max.X - width
	return window
}

func at(work image.Rectangle, x, y int, size image.Point) image.Rectangle {
	origin := image.Pt(max(work.Min.X, min(x, work.Max.X-size.X)), max(work.Min.Y, min(y, work.Max.Y-size.Y)))
	return image.Rectangle{Min: origin, Max: origin.Add(size)}
}

func between(from, to image.Rectangle, t float64) image.Rectangle {
	step := func(a, b int) int { return a + int(float64(b-a)*t) }
	return image.Rect(step(from.Min.X, to.Min.X), step(from.Min.Y, to.Min.Y), step(from.Max.X, to.Max.X), step(from.Max.Y, to.Max.Y))
}

// ease starts and stops gently (cubic in and out).
func ease(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	return 1 - math.Pow(2-2*t, 3)/2
}
