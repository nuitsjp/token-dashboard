//go:build !windows

package nativewidget

import (
	"image"

	"token-monitor-turzx/internal/analytics"
)

type Renderer interface {
	RenderSVGInto(svg []byte, width, height int, dst *image.RGBA) error
}

type Config struct {
	Enabled        bool
	View           string
	X, Y           *int
	Width, Height  int
	Unpinned       bool
	DisplayOffHint string
}

type Callbacks struct {
	FetchData     func() analytics.WidgetView
	OpenDashboard func()
	OnMain        func(func())
	OpenSettings  func()
	SetView       func(view string)
	SetUnpinned   func(unpinned bool)
	SaveBounds    func(x, y, width, height int)
	CloseByUser   func()
}

type Manager struct{}

func New(Renderer, Icons, Callbacks) *Manager { return &Manager{} }
func (*Manager) Sync(Config)                  {}
func (*Manager) Refresh()                     {}
func (*Manager) Close()                       {}

func (*Manager) Expand(uintptr, func()) bool { return false }
func (*Manager) Collapse(func())             {}
func (*Manager) Painted()                    {}
func (*Manager) PanelClosed()                {}
