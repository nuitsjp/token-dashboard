package fleet

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/hubwire"
)

func connectPair(parent, child *Manager, admin bool) (*Link, *Link) {
	parentLink := parent.Connect(false, admin)
	childLink := child.Connect(true, admin)
	return parentLink, childLink
}

func pumpPacket(t *testing.T, from *Link, to *Link) {
	t.Helper()
	select {
	case <-from.changed:
		p := from.snapshot()
		raw, err := json.Marshal(p.payload)
		if err != nil {
			t.Fatal(err)
		}
		if !to.Handle(hubwire.Message{Type: p.kind, ID: p.id, Payload: raw}) {
			t.Fatalf("receiver rejected snapshot %s", p.kind)
		}
	case p := <-from.out:
		raw, err := json.Marshal(p.payload)
		if err != nil {
			t.Fatal(err)
		}
		if !to.Handle(hubwire.Message{Type: p.kind, ID: p.id, Payload: raw}) {
			t.Fatalf("receiver rejected packet %s", p.kind)
		}
		if p.done != nil {
			p.done()
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for packet")
	}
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

func TestRemoteConfigRejectsUnauthorizedChild(t *testing.T) {
	root := New(t.Context(), Config{HubID: "top", Dir: t.TempDir(), Version: "1.0.0"})
	child := root.Connect(false, false)
	child.Handle(message(t, devicesType, "", []Device{{ID: "node:pc", Instance: "i1", Version: "1.0.0"}}))
	if !child.Handle(message(t, configGetType, "req-1", configRequest{Target: "node:other", Instance: "o1", Origin: "node:pc"})) {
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
		NodeID: "target", Parent: true, Version: "1.0.0", AllowConfig: true,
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
	rootToTarget, targetToRoot := connectPair(root, target, false)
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

	// GET across origin -> relay -> root -> target and back.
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
			if res.err != nil || res.v.NodeName != "Target" {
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
	target.Handle(message(t, devicesType, "", []Device{{ID: "node:leaf", Instance: "s1", Version: "1.0.0", ConfigSupported: true, ConfigEnabled: true}}))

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

func TestRemoteConfigRejectsStaleInstance(t *testing.T) {
	ctx := t.Context()
	m := New(ctx, Config{
		NodeID: "leaf", Parent: true, Version: "1.0.0", AllowConfig: true,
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
		if reply.Code != "REMOTE_CONFIG_STALE" {
			t.Fatalf("expected REMOTE_CONFIG_STALE, got %#v", reply)
		}
	case <-time.After(time.Second):
		t.Fatal("missing stale reply")
	}
}

var _ = pumpPacket
