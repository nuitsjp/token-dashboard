//go:build !windows

package resvg

import (
	"errors"
	"image"
)

type Context struct{}

func New(loadSystemFonts bool) (*Context, error) {
	return nil, errors.New("resvg native bridge is only supported on Windows")
}

func (c *Context) RenderInto(svg []byte, width, height int, dst *image.RGBA) error {
	return errors.New("resvg native bridge is only supported on Windows")
}

func (c *Context) Render(svg []byte, width, height int) (*image.RGBA, error) {
	return nil, errors.New("resvg native bridge is only supported on Windows")
}

func (c *Context) MeasureText(family string, weight int, fontSize float64, text string) float64 {
	return 0
}

func (c *Context) Close() {}
