package fleet

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"token-monitor-turzx/internal/hubwire"
)

func message(t *testing.T, kind, id string, value any) hubwire.Message {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return hubwire.Message{Type: kind, ID: id, Payload: data}
}

func TestRequireManagementAndExactReviewedConnection(t *testing.T) {
	root := New(t.Context(), Config{HubID: "top", Dir: t.TempDir(), Version: "2.0.0"})
	device := Device{ID: "node:pc", Version: "1.0.0", Instance: "first", Supported: true}
	for _, admin := range []bool{false, true} {
		link := root.Connect(false, admin)
		link.Handle(message(t, devicesType, "", []Device{device}))
		req := request{Origin: device.ID, Version: "2.0.0", Plan: preview(root.state(), device.ID, "2.0.0").Plan}
		if admin {
			next := device
			next.Instance = "second"
			link.Handle(message(t, devicesType, "", []Device{next}))
		}
		if !link.Handle(message(t, requestType, "try", req)) {
			t.Fatal("missing rejection")
		}
		select {
		case reply := <-link.out:
			if reply.kind != rejectType || reply.id != "try" {
				t.Fatalf("unexpected response %v", reply)
			}
		default:
			t.Fatalf("accepted unauthorized or stale plan (admin=%t)", admin)
		}
		link.Close()
	}
	if root.job != nil {
		t.Fatal("rejected request started an update")
	}
}

func TestWorkerRequiresAnAttachedDesktopOnlyForInstallation(t *testing.T) {
	s := NewWorker("1.0.0", func(context.Context, string) error {
		t.Error("started installer without a desktop")
		return nil
	})
	cfg := Config{
		NodeID: "pc", Allow: true, AllowConfig: true,
		GetConfig: func() (RemoteConfigView, error) { return RemoteConfigView{}, nil },
		SetConfig: func(RemoteConfigSave) (RemoteConfigView, func(), error) { return RemoteConfigView{}, nil, nil },
	}
	m := Attach(s, t.Context(), cfg)
	check := func(available bool) {
		t.Helper()
		if m.self.Supported != available || !m.self.ConfigSupported || !m.self.ConfigEnabled {
			t.Fatalf("installer available = %t, device = %+v", available, m.self)
		}
	}
	check(false)
	first := DesktopConnected(s)
	check(true)
	// A reconnect can overlap the preceding session and a settings reload.
	second := DesktopConnected(s)
	m = Attach(s, t.Context(), cfg)
	first()
	check(true)
	second()
	check(false)
	cmd := command{Target: m.self.ID, Instance: m.self.Instance, Version: "2.0.0", Deadline: time.Now().Add(time.Minute).Unix()}
	if m.route("after-disconnect", cmd) {
		t.Fatal("accepted update after the last desktop disconnected")
	}
}

func TestApplyRequiresParentConsentVersionAndLiveSession(t *testing.T) {
	called := make(chan string, 2)
	m := New(t.Context(), Config{Parent: true, NodeID: "pc", Version: "1.0.0", Install: func(_ context.Context, version string) error {
		called <- version
		return nil
	}})
	parent := m.Connect(true, true)
	child := m.Connect(false, true)
	valid := command{Target: m.self.ID, Instance: m.self.Instance, Version: "2.0.0", Deadline: time.Now().Add(time.Minute).Unix()}
	if child.Handle(message(t, applyType, "req", valid)) {
		t.Fatal("child sent apply to parent")
	}
	if m.route("req", valid) {
		t.Fatal("accepted without consent")
	}
	m.consent, m.approvedVersion = "req", "2.0.0"
	if m.route("other", valid) {
		t.Fatal("consent used on another request")
	}
	for _, change := range []func(*command){
		func(c *command) { c.Version = "2.1.0" },
		func(c *command) { c.Deadline = time.Now().Add(-time.Second).Unix() },
		func(c *command) { c.Instance = "replacement" },
	} {
		cmd := valid
		change(&cmd)
		if m.route("req", cmd) {
			t.Fatalf("accepted %v", cmd)
		}
	}
	for range 2 {
		if !parent.Handle(message(t, applyType, "req", valid)) {
			t.Fatal("apply not handled")
		}
	}
	select {
	case v := <-called:
		if v != valid.Version {
			t.Fatal(v)
		}
	case <-time.After(time.Second):
		t.Fatal("no handoff")
	}
	if len(called) != 0 || len(parent.out) != 0 {
		t.Fatal("duplicate handoff or failure")
	}
}

func TestUnacceptedRequestRevokesOneTimeConsent(t *testing.T) {
	for _, reason := range []string{"rejected", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			m := New(t.Context(), Config{Parent: true, NodeID: "pc", Version: "1.0.0", Install: func(context.Context, string) error { return nil }})
			parent := m.Connect(true, true)
			parent.Handle(message(t, stateType, "", inventory{Root: "hub:top", Devices: []Device{m.self}}))
			plan := m.overview("2.0.0").Plan
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- m.start(ctx, "2.0.0", plan) }()
			var id string
			select {
			case req := <-parent.out:
				id = req.id
			case <-time.After(time.Second):
				t.Fatal("request was not sent")
			}
			if reason == "rejected" {
				parent.Handle(message(t, rejectType, id, nil))
			} else {
				cancel()
			}
			if err := <-done; err == nil {
				t.Fatal("unconfirmed request accepted")
			}
			cmd := command{Target: m.self.ID, Instance: m.self.Instance, Version: "2.0.0", Deadline: time.Now().Add(time.Minute).Unix()}
			if m.route(id, cmd) {
				t.Fatal("accepted a late command after the request was declined")
			}
		})
	}
}

func TestTimeoutAndLateConnectionDoNotReplayACommand(t *testing.T) {
	cfg := Config{HubID: "top", Dir: t.TempDir(), Version: "2.0.0"}
	root := New(t.Context(), cfg)
	link := root.Connect(false, false)
	leaf := Device{ID: "node:leaf", Instance: "old", Version: "1.0.0", Supported: true, Enabled: true}
	link.Handle(message(t, devicesType, "", []Device{leaf}))
	view := root.overview("2.0.0")
	leaf = view.Devices[0]
	leaf.State = "queued"
	root.job = &Job{ID: "req", Devices: []Device{leaf}, Version: "2.0.0", Running: true}
	now := time.Now()
	root.advance(now)
	if len(link.out) != 1 || root.job.Devices[0].State != "updating" {
		t.Fatal("missing apply")
	}
	if root.begin("other", request{Origin: root.self.ID, Plan: view.Plan, Version: view.Version}) {
		t.Fatal("concurrent request")
	}
	leaf.Depth, leaf.State, leaf.Version = 0, "", "2.0.0"
	link.Handle(message(t, devicesType, "", []Device{leaf}))
	root.advance(now.Add(time.Second))
	if !root.job.Running {
		t.Fatal("a version change on the same connection is not a restart")
	}
	root.advance(now.Add(waveTimeout))
	link.Close()
	late := root.Connect(false, false)
	leaf.Instance = "new"
	late.Handle(message(t, devicesType, "", []Device{leaf}))
	if len(late.out) != 0 || root.job.Running || root.job.Devices[0].State != "unconfirmed" {
		t.Fatalf("late reconnect: %#v", root.job)
	}
	restarted := New(t.Context(), cfg)
	if restarted.job == nil || restarted.job.Running || restarted.job.Devices[0].State != "unconfirmed" {
		t.Fatalf("restored %#v", restarted.job)
	}
}

func TestInterruptedHubDoesNotResumeQueuedUpdates(t *testing.T) {
	cfg := Config{HubID: "top", Dir: t.TempDir(), Version: "1.0.0"}
	root := New(t.Context(), cfg)
	root.job = &Job{ID: "req", Version: "2.0.0", Running: true, Deadline: time.Now().Add(time.Minute).Unix(), Devices: []Device{
		{ID: "node:leaf", State: "updating"}, {ID: root.self.ID, State: "queued"},
	}}
	if err := root.save(); err != nil {
		t.Fatal(err)
	}
	after := New(t.Context(), cfg)
	if after.job.Running || after.job.Devices[0].State != "unconfirmed" || after.job.Devices[1].State != "interrupted" {
		t.Fatalf("restored %#v", after.job)
	}
	if after.overview("2.0.0").Devices[1].State != "offline" {
		t.Fatal("absent child available after restart")
	}
}

func TestSingleUpdateRejectsChangedScopeOrSession(t *testing.T) {
	root := New(t.Context(), Config{HubID: "top", Dir: t.TempDir(), Version: "2.0.0"})
	link := root.Connect(false, true)
	device := Device{ID: "node:one", Version: "1.0.0", Instance: "first", Enabled: true, Supported: true}
	other := device
	other.ID, other.Instance = "node:other", "second"
	link.Handle(message(t, devicesType, "", []Device{device, other}))
	view := root.overview("2.0.0")
	req := request{Origin: root.self.ID, Version: view.Version, Plan: scopedPlan(view.Plan, device.ID)}
	for _, target := range []string{"", other.ID} {
		req.Target = target
		if root.begin("wrong", req) {
			t.Fatal("changed scope was accepted")
		}
	}
	req.Target = device.ID
	device.Instance = "replacement"
	link.Handle(message(t, devicesType, "", []Device{device, other}))
	if root.begin("stale", req) {
		t.Fatal("changed session was accepted")
	}
	for _, target := range []string{root.self.ID, "node:missing"} {
		req.Target = target
		req.Plan = scopedPlan(root.overview(view.Version).Plan, target)
		if root.begin("invalid", req) {
			t.Fatal("ineligible or absent target was accepted")
		}
	}
	if root.job != nil || len(link.out) != 0 {
		t.Fatal("a rejected request dispatched an update")
	}
}
