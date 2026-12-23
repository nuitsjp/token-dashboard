package fleet

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubwire"
)

func connectPair(parent, child *Manager, admin bool) (*Link, *Link) {
	parentLink := parent.Connect(false, admin)
	childLink := child.Connect(true, admin)
	return parentLink, childLink
}

func drainAll(t *testing.T, pairs ...[2]*Link) {
	t.Helper()
	for {
		moved := false
		for _, pair := range pairs {
			select {
			case <-pair[0].changed:
				p := pair[0].snapshot()
				raw, _ := json.Marshal(p.payload)
				if !pair[1].Handle(hubwire.Message{Type: p.kind, ID: p.id, Payload: raw}) {
					t.Fatalf("rejected %s", p.kind)
				}
				moved = true
			case p := <-pair[0].out:
				raw, _ := json.Marshal(p.payload)
				if !pair[1].Handle(hubwire.Message{Type: p.kind, ID: p.id, Payload: raw}) {
					t.Fatalf("rejected %s", p.kind)
				}
				if p.done != nil {
					p.done()
				}
				moved = true
			default:
			}
		}
		if !moved {
			return
		}
	}
}

func TestRemoteConfigRejectsForgedOrigin(t *testing.T) {
	root := New(t.Context(), Config{HubID: "top", Dir: t.TempDir(), Version: "1.0.0"})
	child := root.Connect(false, false)
	child.Handle(message(t, devicesType, "", []Device{{ID: "node:pc", Instance: "i1", Version: "1.0.0"}}))
	if !child.Handle(message(t, configGetType, "req-1", configRequest{Target: "node:other", Instance: "o1", Origin: "node:forged"})) {
		t.Fatal("expected message to be handled")
	}
	select {
	case p := <-child.out:
		if p.kind != configResultType || p.id != "req-1" {
			t.Fatalf("unexpected packet: %#v", p)
		}
		reply, ok := p.payload.(configReply)
		if !ok || reply.Code != "UNAUTHORIZED" {
			t.Fatalf("expected UNAUTHORIZED, got %#v", p.payload)
		}
	case <-time.After(time.Second):
		t.Fatal("missing unauthorized reply")
	}
}

func TestRemoteConfigMultiHopRelayAndDoneCallback(t *testing.T) {
	ctx := t.Context()
	doneCalled := make(chan struct{}, 1)
	savedName := "Target"
	root := New(ctx, Config{HubID: "top", Dir: t.TempDir(), Version: "1.0.0", Agent: true})
	relay := New(ctx, Config{HubID: "relay", Parent: true, Version: "1.0.0", Agent: true})
	origin := New(ctx, Config{NodeID: "origin", Parent: true, Version: "1.0.0"})
	target := New(ctx, Config{
		NodeID: "target", Parent: true, Version: "1.0.0",
		Invite: func(addr string, display bool) (string, error) {
			return hubinvite.Invite("target:17321", addr, "send", "read", display)
		},
		GetConfig: func() (RemoteConfigView, error) {
			return RemoteConfigView{NodeName: savedName, CollectorEnabled: true}, nil
		},
		SetConfig: func(req RemoteConfigSave) (RemoteConfigView, func(), error) {
			savedName = req.NodeName
			return RemoteConfigView{NodeName: savedName, CollectorEnabled: req.CollectorEnabled}, func() {
				doneCalled <- struct{}{}
			}, nil
		},
	})

	rootToRelay, relayToRoot := connectPair(root, relay, true)
	relayToOrigin, originToRelay := connectPair(relay, origin, true)
	rootToTarget, targetToRoot := connectPair(relay, target, false)
	pairs := [][2]*Link{
		{rootToRelay, relayToRoot}, {relayToRoot, rootToRelay},
		{relayToOrigin, originToRelay}, {originToRelay, relayToOrigin},
		{rootToTarget, targetToRoot}, {targetToRoot, rootToTarget},
	}
	drainAll(t, pairs...)

	origin.mu.Lock()
	status := origin.remoteConfigStatus()
	origin.mu.Unlock()
	var targetDev *RemoteDevice
	for i := range status.Devices {
		if status.Devices[i].ID == "node:target" {
			targetDev = &status.Devices[i]
		}
	}
	if status.Access != "admin" || targetDev == nil || targetDev.State != "ready" {
		t.Fatalf("unexpected status: %#v", status)
	}

	// Reconnect the target through the same relay as the origin.
	rootToTarget.Close()
	targetToRoot.Close()
	rootToTarget, targetToRoot = connectPair(relay, target, false)
	pairs[4], pairs[5] = [2]*Link{rootToTarget, targetToRoot}, [2]*Link{targetToRoot, rootToTarget}
	drainAll(t, pairs...)
	if targetDev.Instance == target.self.Instance {
		t.Fatal("expected a new session")
	}
	var clipboard string
	ui := &Service{WriteClipboard: func(s string) bool { clipboard = s; return true }}
	ui.active.Store(origin)
	copied := make(chan error, 1)
	go func() {
		copied <- ui.CopyRemoteConnectionString(ctx, targetDev.ID, targetDev.Instance, "http://target:17321", true)
	}()
	deadline := time.After(2 * time.Second)
	for len(copied) == 0 {
		select {
		case <-deadline:
			t.Fatal("invite timed out")
		default:
			drainAll(t, pairs...)
			time.Sleep(time.Millisecond)
		}
	}
	if err := <-copied; err != nil || clipboard != "td:hub=http%3A%2F%2Ftarget%3A17321&send=send&read=read" {
		t.Fatal("invite was not copied by the origin", err)
	}
	resCh := make(chan struct {
		v   RemoteConfigView
		err error
	}, 1)
	go func() {
		v, err := origin.requestConfig(ctx, configGetType, configRequest{Target: targetDev.ID, Instance: targetDev.Instance})
		resCh <- struct {
			v   RemoteConfigView
			err error
		}{v, err}
	}()
	for range 20 {
		select {
		case res := <-resCh:
			if res.err != nil || res.v.NodeName != "Target" || res.v.Instance != target.self.Instance {
				t.Fatalf("unexpected get result: %#v, %v", res.v, res.err)
			}
			goto doSet
		default:
			drainAll(t, pairs...)
			time.Sleep(10 * time.Millisecond)
		}
	}
	t.Fatal("get timed out")

doSet:
	go func() {
		save := RemoteConfigSave{TargetID: targetDev.ID, Instance: targetDev.Instance, NodeName: "Renamed", CollectorEnabled: true}
		v, err := origin.requestConfig(ctx, configSetType, configRequest{Target: targetDev.ID, Instance: targetDev.Instance, Save: &save})
		resCh <- struct {
			v   RemoteConfigView
			err error
		}{v, err}
	}()
	for range 30 {
		select {
		case res := <-resCh:
			if res.err != nil || res.v.NodeName != "Renamed" {
				t.Fatalf("unexpected set result: %#v, %v", res.v, res.err)
			}
			select {
			case <-doneCalled:
			default:
				t.Fatal("done callback was not invoked after reply write")
			}
			return
		default:
			drainAll(t, pairs...)
			time.Sleep(10 * time.Millisecond)
		}
	}
	t.Fatal("set timed out")
}

func TestRemoteConfigCancelsPendingOnDisconnect(t *testing.T) {
	ctx := t.Context()
	root := New(ctx, Config{HubID: "top", Dir: t.TempDir(), Version: "1.0.0"})
	target := root.Connect(false, false)
	target.Handle(message(t, devicesType, "", []Device{{ID: "node:leaf", Instance: "s1", Version: "1.0.0", ConfigSupported: true}}))

	errCh := make(chan error, 1)
	go func() {
		_, err := root.requestConfig(ctx, configGetType, configRequest{Target: "node:leaf", Instance: "s1"})
		errCh <- err
	}()
	// Wait until the request is queued on target, then close target before replying.
	select {
	case <-target.out:
	case <-time.After(time.Second):
		t.Fatal("request not enqueued")
	}
	target.Close()

	select {
	case err := <-errCh:
		var fe *fault.Error
		if !errors.As(err, &fe) || fe.Code != "REMOTE_CONFIG_DISCONNECTED" {
			t.Fatalf("expected REMOTE_CONFIG_DISCONNECTED, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("request did not fail promptly on disconnect")
	}
}

func TestRemoteConfigResolvesStaleInstance(t *testing.T) {
	ctx := t.Context()
	m := New(ctx, Config{
		NodeID: "leaf", Parent: true, Version: "1.0.0",
		GetConfig: func() (RemoteConfigView, error) { return RemoteConfigView{NodeName: "Leaf"}, nil },
		SetConfig: func(RemoteConfigSave) (RemoteConfigView, func(), error) { return RemoteConfigView{}, nil, nil },
	})
	parent := m.Connect(true, true)
	if !parent.Handle(message(t, configGetType, "req", configRequest{Target: m.self.ID, Instance: "wrong-instance"})) {
		t.Fatal("expected handle")
	}
	select {
	case p := <-parent.out:
		reply := p.payload.(configReply)
		if reply.View == nil || reply.View.Instance != m.self.Instance {
			t.Fatalf("expected live session, got %#v", reply)
		}
	case <-time.After(time.Second):
		t.Fatal("missing stale reply")
	}
}

func TestRemoteConflict(t *testing.T) {
	root := New(t.Context(), Config{HubID: "top", Dir: t.TempDir()})
	for _, instance := range []string{"one", "two"} {
		l := root.Connect(false, true)
		l.Handle(message(t, devicesType, "", []Device{{ID: "node:leaf", Instance: instance, ConfigSupported: true}}))
	}
	for _, action := range []string{configGetType, configSetType, configTestType, configInviteType} {
		if _, err := root.exchange(t.Context(), action, configRequest{Target: "node:leaf", Instance: "one"}); err == nil {
			t.Fatal(action)
		}
	}
}
