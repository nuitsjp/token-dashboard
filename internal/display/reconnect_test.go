package display

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"token-monitor-turzx/internal/turzx"
	"token-monitor-turzx/internal/usage"
)

type retryConnection struct {
	*recordingOutputConnection
	images *[]byte
}

func (c *retryConnection) SendJPEG(data []byte) error {
	*c.images = append(*c.images, data[0])
	if len(*c.images) == 1 {
		return errors.New("lost acknowledgement")
	}
	return nil
}

func TestOutputRetriesNewestFrameAndBoundsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = `USB\VID_1CBE&PID_0092\TEST`
		config := Configuration{TargetID: id, TargetConnected: true, Generation: 1, Theme: Theme{ID: "large", Width: Width, Height: Height}}
		o := NewOutput(func() (Configuration, error) { return config, nil }, canvasService().Logger)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var images []byte
		var opens atomic.Int32
		go o.run(ctx, nil, func(string) (outputConnection, error) {
			if opens.Add(1) <= 6 {
				return nil, errors.New("device not ready")
			}
			return &retryConnection{&recordingOutputConnection{id: id, events: make(chan string, 4)}, &images}, nil
		})
		frame := Frame{Request: presentationRequest(config, 0), OutputFormat: "jpeg", DeviceImage: []byte{1}}
		o.Submit(frame)
		synctest.Wait()
		frame.DeviceImage = []byte{2}
		o.Submit(frame)
		for i, ms := range []int{100, 200, 400, 800, 1600, 2000, 2000} {
			time.Sleep(time.Duration(ms-1) * time.Millisecond)
			synctest.Wait()
			if got := int(opens.Load()); got != i+1 {
				t.Fatalf("early retry: opens = %d, want %d", got, i+1)
			}
			time.Sleep(time.Millisecond)
			synctest.Wait()
			if got := int(opens.Load()); got != i+2 {
				t.Fatalf("missing retry: opens = %d, want %d", got, i+2)
			}
		}
		if !slices.Equal(images, []byte{2, 2}) {
			t.Fatalf("images = %v, want newest frame and its retry", images)
		}
	})
}

func TestPresentationResendsUnchangedLargeFrameAfterReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = `USB\VID_1CBE&PID_0092\TEST`
		config := Configuration{
			TargetID: id, TargetConnected: true, Generation: 7, Source: "Local",
			Theme: Theme{ID: "large", Width: Width, Height: Height},
		}
		configChanged := make(chan struct{}, 1)
		deviceChanged := make(chan struct{}, 1)
		s := canvasService()
		s.State = usage.NewState()
		s.State.SetSource(config.Source)
		s.State.Set(&usage.Stats{})
		s.Hidden = func() ([]string, error) { return nil, nil }
		s.ConfigChanged = configChanged
		s.Configuration = func() (Configuration, error) { return config, nil }

		var rendered []FrameRequest
		renderer := funcRenderer(func(_ context.Context, r FrameRequest, pages int, presence <-chan struct{}) (Frame, error) {
			rendered = append(rendered, r)
			return Frame{Request: r, DeviceImage: []byte{1, 2, 3}, OutputFormat: r.OutputFormat, Pages: pages, presence: presence}, nil
		})
		events := make(chan string, 16)
		output := NewOutput(s.Configuration, s.Logger)
		output.DeviceChanged = deviceChanged
		output.Redraw = s.State.Touch
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var nextOpenErr error
		go output.run(ctx, nil, func(id string) (outputConnection, error) {
			events <- id + ":open"
			if nextOpenErr != nil {
				err := nextOpenErr
				nextOpenErr = nil
				return nil, err
			}
			return &recordingOutputConnection{id: id, events: events}, nil
		})
		go RunPresentation(ctx, s, renderer, time.Hour, output.Submit, func(string, any) {})

		expect := func(want ...string) {
			t.Helper()
			synctest.Wait()
			var got []string
			for len(events) > 0 {
				got = append(got, <-events)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("output events = %v, want %v", got, want)
			}
		}
		setConnected := func(connected bool) {
			config.TargetConnected = connected
			deviceChanged <- struct{}{}
			configChanged <- struct{}{}
		}
		expect(id+":open", id+":send")
		setConnected(false)
		expect(id + ":close")
		setConnected(true)
		expect(id+":open", id+":send")
		if len(rendered) != 2 || !reflect.DeepEqual(rendered[0], rendered[1]) {
			t.Fatalf("expected two identical render requests, got %+v", rendered)
		}

		// Windows may announce the USB device before it can be opened.
		setConnected(false)
		expect(id + ":close")
		nextOpenErr = errors.New("device not ready")
		setConnected(true)
		expect(id + ":open")
		time.Sleep(99 * time.Millisecond)
		expect()
		time.Sleep(time.Millisecond)
		expect(id+":open", id+":send")

		setConnected(false)
		expect(id + ":close")
		nextOpenErr = fmt.Errorf("wrapped sync echo: %w", turzx.ErrSyncEcho)
		setConnected(true)
		expect(id + ":open")
		renderedBeforeRetry := len(rendered)
		time.Sleep(99 * time.Millisecond)
		expect()
		time.Sleep(time.Millisecond)
		expect(id+":open", id+":send")
		if len(rendered) != renderedBeforeRetry {
			t.Fatalf("expected sync retry to reuse the pending frame, renders = %d, want %d", len(rendered), renderedBeforeRetry)
		}
	})
}
