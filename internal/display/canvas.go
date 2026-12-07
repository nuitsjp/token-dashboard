package display

import (
	"errors"
)

// FrameRequest is an immutable snapshot for the native resvg renderer.
type FrameRequest struct {
	TargetID     string    `json:"targetID"`
	ID           uint64    `json:"id"`
	Theme        string    `json:"theme"`
	Data         ThemeData `json:"data"`
	Width        int       `json:"width"`
	Height       int       `json:"height"`
	OutputFormat string    `json:"outputFormat"`
	Reverse180   bool      `json:"reverse180"`
	Generation   uint64    `json:"generation"`
	// ShiftX and ShiftY move the image sent to the TURZX (not the PNG for the preview) by that many pixels.
	ShiftX int `json:"shiftX"`
	ShiftY int `json:"shiftY"`
}

// Frame contains the rendered device image and optional preview PNG.
type Frame struct {
	Request      FrameRequest
	PNG          []byte
	JPEG         []byte
	DeviceImage  []byte
	OutputFormat string
	// Pages is how many pages the style has; the frame is one of them.
	Pages int
	// presence closes on either away transition, invalidating queued images.
	presence <-chan struct{}
	away     bool
}

var errPresenceChanged = errors.New("display presence changed")

func (f Frame) presenceCurrent() bool {
	select {
	case <-f.presence:
		return false
	default:
		return true
	}
}

type frameResult struct {
	frame Frame
	err   error
}

type pendingFrame struct {
	request  FrameRequest
	result   chan frameResult
	presence <-chan struct{}
}
