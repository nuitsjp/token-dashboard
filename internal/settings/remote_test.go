package settings

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/turzx"
)

func newTestSettingsService(t *testing.T) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(path, "io.github.nuitsjp.token-dashboard.test", func() ([]turzx.Device, error) { return nil, nil }, logger)
}

func TestRemoteConfigCanDisconnectAndChangeDestination(t *testing.T) {
	s := newTestSettingsService(t)
	_, err := s.Save(SaveRequest{
		Source: "Hub", URL: "http://127.0.0.1:17321", Token: "read-tok",
		Roles: &RolesSave{
			NodeName: "Mini", CollectorEnabled: true, CollectLimits: true,
			UpstreamEnabled: true, UpstreamURL: "http://127.0.0.1:17321", UpstreamToken: "send-tok",
			DisplayEnabled: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := RemoteSnapshot(s)
	if err != nil || snap.NodeName != "Mini" || !snap.UpstreamReadSet || snap.DisplaySource != "Hub" {
		t.Fatalf("unexpected snapshot: %#v, err=%v", snap, err)
	}

	if _, _, err = ApplyRemote(s, RemoteRolesUpdate{CollectorEnabled: true}); err != nil {
		t.Fatal(err)
	}
	_, _, err = ApplyRemote(s, RemoteRolesUpdate{CollectorEnabled: true, UpstreamEnabled: true, UpstreamURL: "http://new"})
	var fe *fault.Error
	if !errors.As(err, &fe) || fe.FieldErrors["upstreamToken"] == "" {
		t.Fatalf("expected new credential: %v", err)
	}
	rolesSaved := false
	s.OnRolesSaved = func() { rolesSaved = true }
	updated, notify, err := ApplyRemote(s, RemoteRolesUpdate{
		NodeName: "Mini-Lab", CollectorEnabled: true, CollectLimits: false,
		UpstreamEnabled: true, DisplayEnabled: false, DisplaySource: "Hub",
	})
	if err != nil {
		t.Fatalf("ApplyRemote failed: %v", err)
	}
	if rolesSaved {
		t.Fatal("OnRolesSaved should wait until notify() is called after reply write")
	}
	notify()
	if !rolesSaved {
		t.Fatal("OnRolesSaved was not invoked by notify()")
	}
	if updated.NodeName != "Mini-Lab" || updated.CollectLimits || updated.DisplayEnabled {
		t.Fatalf("unexpected updated snapshot: %#v", updated)
	}
	rt, err := Roles(s)
	if err != nil || rt.UpstreamToken != "send-tok" || rt.UpstreamURL != "http://127.0.0.1:17321" {
		t.Fatalf("remote update altered saved credentials: %#v, err=%v", rt, err)
	}

	updated, _, err = ApplyRemote(s, RemoteRolesUpdate{CollectorEnabled: true, UpstreamEnabled: true, UpstreamURL: "http://new", UpstreamToken: "new-token"})
	if err != nil || updated.UpstreamReadSet || updated.UpstreamURL != "http://new" || updated.NodeName == "" {
		t.Fatal(updated, err)
	}
	if url, tok, err := Connection(s); err != nil || url != "" || tok != "" {
		t.Fatal("old read credential retained", err)
	}
	updated, _, err = ApplyRemote(s, RemoteRolesUpdate{HubEnabled: true, DisplayEnabled: true, UpstreamEnabled: true, DisplaySource: "Hub", UpstreamURL: "http://new", UpstreamReadToken: "new-read"})
	if err != nil || !updated.UpstreamEnabled || !updated.UpstreamReadSet || updated.DisplaySource != "Hub" {
		t.Fatal(updated, err)
	}
	updated, _, err = ApplyRemote(s, RemoteRolesUpdate{HubEnabled: true, DisplayEnabled: true, DisplaySource: "Hub"})
	if err != nil || updated.UpstreamEnabled || !updated.UpstreamReadSet || updated.DisplaySource != "Local" {
		t.Fatal(updated, err)
	}
	if updated, _, err = ApplyRemote(s, RemoteRolesUpdate{}); err != nil || updated.HubEnabled || updated.DisplayEnabled {
		t.Fatal(updated, err)
	}
}
