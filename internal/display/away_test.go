package display

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"
	"time"

	"token-monitor-turzx/internal/usage"
)

type funcRenderer func(ctx context.Context, request FrameRequest, pages int, presence <-chan struct{}) (Frame, error)

func (f funcRenderer) RenderPrepared(ctx context.Context, request FrameRequest, pages int, presence <-chan struct{}) (Frame, error) {
	return f(ctx, request, pages, presence)
}

func TestBlackImageFitsTheDisplay(t *testing.T) {
	config, err := jpeg.DecodeConfig(bytes.NewReader(black()))
	if err != nil || config.Width != Height || config.Height != Width {
		t.Fatalf("black image: %+v, %v", config, err)
	}
}

func TestBlackFramesMatchEveryStyleAndRotation(t *testing.T) {
	for _, size := range [][2]int{{480, 320}, {320, 480}, {Width, Height}} {
		for _, reverse := range []bool{false, true} {
			config := Configuration{Theme: Theme{Width: size[0], Height: size[1]}, Presentation: Presentation{Reverse180: reverse}}
			frame, err := blackFrame(presentationRequest(config, 0))
			if err != nil {
				t.Fatal(err)
			}
			if !frame.away || len(frame.PNG) != 0 {
				t.Fatal("black output must not replace the preview")
			}
			if size[0] == Width {
				img, err := jpeg.DecodeConfig(bytes.NewReader(frame.DeviceImage))
				if err != nil || img.Width != Height || img.Height != Width || frame.OutputFormat != "jpeg" {
					t.Fatalf("large black frame: %+v, %v", img, err)
				}
				continue
			}
			if frame.OutputFormat != "rgb565" || frame.Request.Reverse180 != reverse {
				t.Fatalf("small black frame format=%s reverse=%v", frame.OutputFormat, frame.Request.Reverse180)
			}
			expectedLen := size[0] * size[1] * 2
			if len(frame.DeviceImage) != expectedLen || !bytes.Equal(frame.DeviceImage, make([]byte, expectedLen)) {
				t.Fatalf("black serial pixels: %d bytes, want %d zeros", len(frame.DeviceImage), expectedLen)
			}
		}
	}
}

func TestAwayInvalidatesQueuedFrames(t *testing.T) {
	s := canvasService()
	_, present := s.awayState()
	queued := Frame{presence: present}
	SetAway(s, true)
	if queued.presenceCurrent() {
		t.Fatal("a queued normal image survived the away transition")
	}
	SetAway(s, false)
	_, current := s.awayState()
	SetAway(s, false)
	if !(Frame{presence: current}).presenceCurrent() {
		t.Fatal("a repeated presence notification invalidated the current frame")
	}
	SetAway(s, true)
	_, away := s.awayState()
	blk := Frame{presence: away, away: true}
	SetAway(s, false)
	if blk.presenceCurrent() {
		t.Fatal("a queued black image survived return")
	}
}

// While away only black goes to the display (without redundant resends), and back the latest image does.
func TestRunSendsBlackWhileAway(t *testing.T) {
	frame := canvasFrame(t)
	s := canvasService()
	s.Hidden = func() ([]string, error) { return nil, nil }
	s.State = usage.NewState()
	s.Configuration = func() (Configuration, error) {
		return Configuration{Source: "Local", TargetConnected: true, Theme: Theme{ID: "gauges", Width: Width, Height: Height, DataLayout: "gauges"}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r := funcRenderer(func(_ context.Context, req FrameRequest, pages int, presence <-chan struct{}) (Frame, error) {
		select {
		case <-presence:
			return Frame{}, errPresenceChanged
		default:
		}
		return Frame{Request: req, PNG: frame.PNG, DeviceImage: frame.DeviceImage, OutputFormat: req.OutputFormat, Pages: pages, presence: presence}, nil
	})
	out := make(chan []byte, 64)
	go RunPresentation(ctx, s, r, 100*time.Millisecond, func(f Frame) { out <- f.DeviceImage }, func(string, any) {})
	next := func() []byte {
		select {
		case j := <-out:
			return j
		case <-time.After(2 * time.Second):
			t.Fatal("nothing was sent")
			return nil
		}
	}
	if !bytes.Equal(next(), frame.DeviceImage) {
		t.Fatal("the first image was not the drawn one")
	}
	SetAway(s, true)
	for !bytes.Equal(next(), black()) {
	}
	s.State.Touch()
	select {
	case j := <-out:
		if !bytes.Equal(j, black()) {
			t.Fatal("an image other than black was sent while away")
		}
	case <-time.After(300 * time.Millisecond):
		// Expected: redundant black resends are suppressed while away.
	}
	SetAway(s, false)
	for i := 0; i < 20; i++ {
		if bytes.Equal(next(), frame.DeviceImage) {
			return
		}
	}
	t.Fatal("the display did not come back")
}
