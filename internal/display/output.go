package display

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"log/slog"
	"time"

	"token-monitor-turzx/internal/turzx"
)

// Output sends validated display frames using the selected device's transport.
// Only the newest pending image is kept.
type Output struct {
	configuration func() (Configuration, error)
	Redraw        func()
	DeviceChanged <-chan struct{}
	logger        *slog.Logger
	pending       chan Frame
	done          chan struct{}
}

type outputConnection interface {
	SendJPEG([]byte) error
	SendRGB565([]byte, int, int, bool, bool) error
	Restart() error
	Close() error
}

// NewOutput rechecks the selection and settings generation before each send.
func NewOutput(configuration func() (Configuration, error), logger *slog.Logger) *Output {
	return &Output{configuration: configuration, logger: logger, pending: make(chan Frame, 1), done: make(chan struct{})}
}

// Submit replaces any image still waiting to be sent. It must be called from one goroutine.
func (o *Output) Submit(frame Frame) {
	select {
	case <-o.pending:
	default:
	}
	o.pending <- frame
}

// Run sends until ctx ends, then restarts the display so it returns to its start-up screen.
func (o *Output) Run(ctx context.Context) {
	var tickCh <-chan time.Time
	if o.DeviceChanged == nil {
		// Fallback for unit tests that do not wire a PnP notification channel.
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		tickCh = tick.C
	}
	o.run(ctx, tickCh, func(id string) (outputConnection, error) { return turzx.Open(id) })
}

func (o *Output) run(ctx context.Context, tick <-chan time.Time, open func(string) (outputConnection, error)) {
	defer close(o.done)
	var conn outputConnection
	var connID, lastFailure string
	var latest *Frame
	var retryAt time.Time
	var sentGeneration uint64
	var sentPresence <-chan struct{}
	var sentShift [2]int
	var sentJPEGHash [32]byte
	var hasSentJPEG bool

	fail := func(event string, err error) {
		// Log a failure once until it changes, not on every image.
		if err.Error() != lastFailure {
			lastFailure = err.Error()
			o.logger.Warn(event, "cause", err)
		}
	}

	for {
		var retryCh <-chan time.Time
		if !retryAt.IsZero() {
			wait := time.Until(retryAt)
			if wait <= 0 {
				wait = time.Millisecond
			}
			timer := time.NewTimer(wait)
			retryCh = timer.C
			select {
			case <-ctx.Done():
				timer.Stop()
				if conn != nil {
					if err := conn.Restart(); err != nil {
						o.logger.Warn("turzx_restart_failed", "cause", err)
					}
					conn.Close()
				}
				return
			case frame := <-o.pending:
				timer.Stop()
				latest = &frame
			case <-o.DeviceChanged:
				timer.Stop()
				retryAt = time.Time{}
			case <-tick:
				timer.Stop()
			case <-retryCh:
				retryAt = time.Time{}
			}
		} else {
			select {
			case <-ctx.Done():
				if conn != nil {
					if err := conn.Restart(); err != nil {
						o.logger.Warn("turzx_restart_failed", "cause", err)
					}
					conn.Close()
				}
				return
			case frame := <-o.pending:
				latest = &frame
			case <-o.DeviceChanged:
			case <-tick:
			}
		}

		config, err := o.configuration()
		if err != nil {
			fail("turzx_target_failed", err)
			continue
		}
		// Release the old target before waiting for or validating its replacement image.
		if conn != nil && config.TargetID != "" && config.TargetID != connID {
			if err := conn.Restart(); err != nil {
				o.logger.Warn("turzx_restart_failed", "cause", err)
			}
			conn.Close()
			conn = nil
			hasSentJPEG = false
		}
		if !config.TargetConnected {
			if conn != nil {
				conn.Close()
				conn = nil
				hasSentJPEG = false
			}
			latest = nil
			retryAt = time.Time{}
			continue
		}
		if latest == nil {
			profile, known := turzx.ProfileForID(config.TargetID)
			if known && profile.Supports(config.Theme.Width, config.Theme.Height) && (conn == nil || sentGeneration != config.Generation) && o.Redraw != nil && !time.Now().Before(retryAt) {
				o.Redraw()
			}
			continue
		}
		if time.Now().Before(retryAt) {
			continue
		}
		id := config.TargetID
		request := latest.Request
		if !latest.presenceCurrent() {
			latest = nil
			continue
		}
		profile, known := turzx.ProfileForID(id)
		if !known || !profile.Supports(config.Theme.Width, config.Theme.Height) || request.Generation != config.Generation || request.TargetID != id || request.Theme != config.Theme.ID || request.Width != config.Theme.Width || request.Height != config.Theme.Height {
			latest = nil
			continue
		}
		if conn == nil {
			if id == "" {
				continue
			}
			if conn, err = open(id); err != nil {
				conn = nil
				hasSentJPEG = false
				fail("turzx_open_failed", err)
				// USB arrival can precede driver readiness. Keep the newest unsent
				// frame for the retry, even if the presentation data never changes.
				delay := 2 * time.Second
				if errors.Is(err, turzx.ErrSyncEcho) {
					delay = 100 * time.Millisecond
				}
				retryAt = time.Now().Add(delay)
				continue
			}
			connID = id
			sentGeneration = 0
			sentPresence = nil
			hasSentJPEG = false
		}
		current, err := o.configuration()
		if err != nil || !current.TargetConnected || current.Generation != request.Generation || current.TargetID != id || !latest.presenceCurrent() {
			latest = nil
			continue
		}
		// A failed image is dropped; the next image reopens the device.
		skipped := false
		if profile.Transport == "winusb" && latest.OutputFormat == "jpeg" {
			hash := sha256.Sum256(latest.DeviceImage)
			if hasSentJPEG && hash == sentJPEGHash && sentGeneration == request.Generation && sentPresence == latest.presence {
				skipped = true
			} else {
				err = conn.SendJPEG(latest.DeviceImage)
				if err == nil {
					sentJPEGHash = hash
					hasSentJPEG = true
				}
			}
		} else if profile.Transport == "serial-reva" && latest.OutputFormat == "rgb565" {
			err = conn.SendRGB565(latest.DeviceImage, request.Width, request.Height, request.Reverse180, config.Presentation.BlankOnUpdate)
		} else if profile.Transport == "serial-reva" && latest.OutputFormat == "png" {
			var rgb []byte
			rgb, err = rgb565(latest.DeviceImage)
			if err == nil && !latest.presenceCurrent() {
				latest = nil
				continue
			}
			if err == nil {
				err = conn.SendRGB565(rgb, request.Width, request.Height, request.Reverse180, config.Presentation.BlankOnUpdate)
			}
		} else {
			err = fmt.Errorf("unsupported TURZX image format")
		}
		if err != nil {
			conn.Close()
			conn = nil
			hasSentJPEG = false
			fail("turzx_send_failed", err)
			latest = nil
			retryAt = time.Now().Add(2 * time.Second)
			continue
		}
		lastFailure = ""
		shift := [2]int{request.ShiftX, request.ShiftY}
		if !skipped && (sentGeneration != request.Generation || sentPresence != latest.presence || sentShift != shift) {
			o.logger.Info("turzx_frame_sent", "model", profile.Model, "width", request.Width, "height", request.Height, "generation", request.Generation, "away", latest.away, "shiftX", request.ShiftX, "shiftY", request.ShiftY)
		}
		sentGeneration = request.Generation
		sentPresence = latest.presence
		sentShift = shift
		latest = nil
	}
}

func rgb565(encoded []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode TURZX PNG: %w", err)
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	out := make([]byte, w*h*2)
	i := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := src.At(x, y).RGBA()
			pixel := uint16(r>>11)<<11 | uint16(g>>10)<<5 | uint16(b>>11)
			binary.LittleEndian.PutUint16(out[i:i+2], pixel)
			i += 2
		}
	}
	return out, nil
}

// Wait blocks until Run has finished closing and restarting the device.
func (o *Output) Wait() { <-o.done }
