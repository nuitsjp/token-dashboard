package display

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"token-monitor-turzx/internal/usage"
)

// The real scheduler and Canvas boundary run together; only the browser's encoded pixels are supplied.
func serviceRunner(t *testing.T, config Configuration, delay ...func() time.Duration) (*Service, chan FrameRequest, func(func(*Configuration))) {
	t.Helper()
	return serviceRunnerWithShift(t, config, 0, delay...)
}

func serviceRunnerWithShift(t *testing.T, config Configuration, shift time.Duration, delay ...func() time.Duration) (*Service, chan FrameRequest, func(func(*Configuration))) {
	t.Helper()
	s := canvasService()
	s.ShiftEvery = shift
	s.RecordFrames = true
	s.State = usage.NewState()
	s.State.SetSource(config.Source)
	s.Hidden = func() ([]string, error) { return nil, nil }
	var mu sync.Mutex
	s.Configuration = func() (Configuration, error) { mu.Lock(); defer mu.Unlock(); return config, nil }
	ctx, cancel := context.WithCancel(context.Background())
	var nextID atomic.Uint64
	renderer := funcRenderer(func(rctx context.Context, req FrameRequest, pages int, presence <-chan struct{}) (Frame, error) {
		req.ID = nextID.Add(1)
		if len(delay) > 0 {
			if wait := delay[0](); wait > 0 {
				timer := time.NewTimer(wait)
				defer timer.Stop()
				select {
				case <-rctx.Done():
					return Frame{}, rctx.Err()
				case <-presence:
					return Frame{}, errPresenceChanged
				case <-timer.C:
				}
			}
		}
		select {
		case <-presence:
			return Frame{}, errPresenceChanged
		default:
		}
		return Frame{
			Request:      req,
			PNG:          []byte{1},
			DeviceImage:  make([]byte, req.Width*req.Height*2),
			OutputFormat: req.OutputFormat,
			Pages:        pages,
			presence:     presence,
		}, nil
	})
	frames := make(chan FrameRequest, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunPresentation(ctx, s, renderer, time.Hour, func(frame Frame) {
			select {
			case frames <- frame.Request:
			case <-ctx.Done():
			}
		}, func(string, any) {})
	}()
	t.Cleanup(func() { cancel(); <-done })
	change := func(edit func(*Configuration)) { mu.Lock(); edit(&config); mu.Unlock(); s.State.Touch() }
	return s, frames, change
}

func nextServiceFrame(t *testing.T, frames <-chan FrameRequest, matches func(FrameRequest) bool) FrameRequest {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case frame := <-frames:
			if matches(frame) {
				return frame
			}
		case <-deadline.C:
			t.Fatal("scheduler did not produce the expected service page")
			return FrameRequest{}
		}
	}
}

func scheduledServices(names ...string) *usage.Stats {
	stats := &usage.Stats{}
	for _, name := range names {
		stats.Limits.Providers = append(stats.Limits.Providers, usage.Provider{Provider: name, Windows: []usage.Window{quota("session", "5h", number(50))}})
	}
	return stats
}

func TestServiceUpdatesDoNotPostponeTheCycleDeadline(t *testing.T) {
	config := serviceConfig()
	config.Cycle, config.CycleEvery = true, 180*time.Millisecond
	s, frames, _ := serviceRunner(t, config)
	s.State.Set(scheduledServices("A", "B"))
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "A" })
	// More frequent data updates than the cycle interval must not starve page B.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updated := make(chan struct{})
	go func() {
		defer close(updated)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				s.State.Set(scheduledServices("A", "B"))
			}
		}
	}()
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "B" })
	cancel()
	<-updated
}

func TestBlankOnUpdateChangesDoNotPostponeTheCycleDeadline(t *testing.T) {
	config := serviceConfig()
	config.Cycle, config.CycleEvery = true, 180*time.Millisecond
	s, frames, change := serviceRunner(t, config)
	s.State.Set(scheduledServices("A", "B"))
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "A" })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updated := make(chan struct{})
	go func() {
		defer close(updated)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				change(func(c *Configuration) {
					c.Presentation.BlankOnUpdate = !c.Presentation.BlankOnUpdate
					c.Generation++
				})
			}
		}
	}()
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "B" })
	cancel()
	<-updated
}

func TestServiceAwayRetainsPageAndRestartsTheFullInterval(t *testing.T) {
	for _, removed := range []bool{false, true} {
		name := "retained"
		if removed {
			name = "removed"
		}
		t.Run(name, func(t *testing.T) {
			config := serviceConfig()
			config.Cycle, config.CycleEvery = true, 250*time.Millisecond
			s, frames, _ := serviceRunner(t, config)
			s.State.Set(scheduledServices("A", "B", "C"))
			nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "B" })
			SetAway(s, true)
			nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service == nil })
			updated := scheduledServices("C", "A", "B")
			want := "B"
			if removed {
				updated, want = scheduledServices("A", "C"), "C"
			}
			s.State.Set(updated)
			select {
			case frame := <-frames:
				if frame.Data.Service != nil {
					t.Fatalf("drew normal frame while away: %+v", frame.Data.Service)
				}
			case <-time.After(100 * time.Millisecond):
			}
			SetAway(s, false)
			first := nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil })
			if first.Data.Service.Provider != want {
				t.Fatalf("returned to %s, want %s", first.Data.Service.Provider, want)
			}
			s.State.Touch()
			redraw := nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil })
			if redraw.Data.Service.Provider != want {
				t.Fatal("a data update advanced the resumed page")
			}
			select {
			case frame := <-frames:
				t.Fatalf("resumed page advanced before a full interval: %+v", frame.Data.Service)
			case <-time.After(100 * time.Millisecond):
			}
			nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider != want })
		})
	}
}

func TestResumeIntervalStartsAfterSlowCanvasCompletes(t *testing.T) {
	config := serviceConfig()
	config.Cycle, config.CycleEvery = true, 200*time.Millisecond
	var slowNext atomic.Bool
	s, frames, _ := serviceRunner(t, config, func() time.Duration {
		if slowNext.Swap(false) {
			return 300 * time.Millisecond
		}
		return 0
	})
	s.State.Set(scheduledServices("A", "B"))
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "A" })
	SetAway(s, true)
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service == nil })
	slowNext.Store(true)
	SetAway(s, false)
	first := nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil })
	if first.Data.Service.Provider != "A" {
		t.Fatal("slow Canvas changed the resumed page")
	}
	select {
	case frame := <-frames:
		t.Fatalf("Canvas time consumed the resumed interval: %+v", frame.Data.Service)
	case <-time.After(100 * time.Millisecond):
	}
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "B" })
}

func TestServiceCursorFollowsIdentityAndTheNextSurvivingPage(t *testing.T) {
	config := serviceConfig()
	config.Cycle, config.CycleEvery = true, 80*time.Millisecond
	s, frames, change := serviceRunner(t, config)
	s.State.Set(scheduledServices("A", "B", "C"))
	nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Data.Service != nil && f.Data.Service.Provider == "B" })
	change(func(c *Configuration) { c.CycleEvery = time.Hour; c.Generation++ })
	current := nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Generation == 1 })
	if current.Data.Service.Provider != "B" {
		t.Fatal("interval change reset the page")
	}
	s.State.Set(scheduledServices("C", "A", "B"))
	frame := nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.ID > current.ID })
	if frame.Data.Service.Provider != "B" {
		t.Fatal("report reorder changed the current page identity")
	}
	// In the old order C,A,B, removing B must advance to C.
	s.State.Set(scheduledServices("A", "C"))
	current = nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.ID > frame.ID })
	if current.Data.Service.Provider != "C" {
		t.Fatal("removed page did not advance to the old order's next survivor")
	}
	change(func(c *Configuration) {
		c.Presentation.Reverse180 = true
		c.Presentation.BlankOnUpdate = true
		c.TargetID = "another output"
		c.Generation++
	})
	frame = nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Generation == 2 })
	if frame.Data.Service.Provider != "C" || !frame.Reverse180 {
		t.Fatal("output-only changes reset the page")
	}
	change(func(c *Configuration) { c.Cycle = false; c.Generation++ })
	frame = nextServiceFrame(t, frames, func(f FrameRequest) bool { return f.Generation == 3 })
	if frame.Data.Service.Provider != "A" {
		t.Fatal("Cycle OFF did not return to the first page")
	}
}

func TestSVGRendererRejectsMismatchedDimensions(t *testing.T) {
	r, err := NewSVGRenderer(nil, nil)
	if err != nil {
		t.Fatalf("NewSVGRenderer: %v", err)
	}
	defer r.Close()
	_, err = r.RenderPrepared(context.Background(), FrameRequest{Theme: "missing", Width: 480, Height: 320, OutputFormat: "rgb565"}, 1, nil)
	if err == nil {
		t.Fatal("missing theme was accepted")
	}
}
