package main

import (
	"context"
	"log/slog"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hub"
	"token-monitor-turzx/internal/hubupstream"
	"token-monitor-turzx/internal/settings"
	"token-monitor-turzx/internal/turzx"
	"token-monitor-turzx/internal/usage"
)

func TestReadOnlyChildEditsAndStopsDesktopHub(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	s := settings.New(filepath.Join(dir, "settings.json"), "desktop-test", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	initial, err := s.Save(settings.SaveRequest{Source: "Local", Roles: &settings.RolesSave{
		NodeName: "first", HubEnabled: true, HubListen: addr, HubReadToken: "read",
	}})
	if err != nil {
		t.Fatal(err)
	}
	changed := make(chan struct{}, 1)
	s.OnRolesSaved = func() { changed <- struct{}{} }
	worker := usageWorker{settings: s, logger: slog.Default(), state: usage.NewState(), changed: changed, dir: dir, fleet: fleet.NewWorker("1.0.0", nil)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	ready := make(chan error, 1)
	wg.Go(func() { worker.run(ctx, ready) })
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	child := fleet.NewService(nil, "1.0.0", nil)
	events := make(chan struct{}, 1)
	child.OnChange = func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	manager := fleet.Attach(child, ctx, fleet.Config{NodeID: "child", Parent: true})
	fwd, err := hubupstream.New(hubupstream.Config{
		Fleet: manager, BaseURL: "http://" + addr, ReadToken: "read", Receiver: hub.New(usage.NewState()),
	}, nil, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	wg.Go(func() { fwd.Run(ctx) })
	id := "hub:" + initial.Roles.HubID
	var instance string
	for _, name := range []string{"first", "second", "third"} {
		if instance != "" {
			_, err := child.SaveRemoteConfig(ctx, fleet.RemoteConfigSave{TargetID: id, NodeName: name, HubEnabled: true, HubListen: addr})
			if err != nil {
				t.Fatal(err)
			}
		}
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v", name, ctx.Err())
			case <-events:
			}
			var childSession, hubName string
			for _, d := range child.RemoteConfigStatus().Devices {
				switch d.ID {
				case id:
					hubName = d.Name
				case "node:child":
					childSession = d.Instance
				}
			}
			if hubName == name && childSession != "" {
				if instance != "" && instance != childSession {
					t.Fatal("name change restarted the child connection")
				}
				instance = childSession
				break
			}
		}
	}
	view, err := child.SaveRemoteConfig(ctx, fleet.RemoteConfigSave{TargetID: id, NodeName: "third"})
	if err != nil || view.HubEnabled {
		t.Fatal("top Hub closed before acknowledging stop", err)
	}
}
