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

func TestRemoteConfigRequiresPermissionAndPreservesParentLink(t *testing.T) {
	s := newTestSettingsService(t)
	_, err := s.Save(SaveRequest{
		Source: "Hub", URL: "http://127.0.0.1:17321", Token: "read-tok",
		Roles: &RolesSave{
			NodeName: "Mini", CollectorEnabled: true, CollectLimits: true,
			UpstreamEnabled: true, UpstreamURL: "http://127.0.0.1:17321", UpstreamToken: "send-tok",
			DisplayEnabled: true, AllowRemoteConfig: false,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RemoteSnapshot(s); err == nil {
		t.Fatal("expected disabled remote config to reject snapshot")
	}

	// Enable AllowRemoteConfig locally.
	_, err = s.Save(SaveRequest{
		Source: "Hub", URL: "http://127.0.0.1:17321",
		Roles: &RolesSave{
			NodeName: "Mini", CollectorEnabled: true, CollectLimits: true,
			UpstreamEnabled: true, UpstreamURL: "http://127.0.0.1:17321",
			DisplayEnabled: true, AllowRemoteConfig: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	snap, err := RemoteSnapshot(s)
	if err != nil || snap.NodeName != "Mini" || !snap.UpstreamReadSet || snap.DisplaySource != "Hub" {
		t.Fatalf("unexpected snapshot: %#v, err=%v", snap, err)
	}

	// Disabling both upload and upstream display must be rejected.
	_, _, err = ApplyRemote(s, RemoteRolesUpdate{
		NodeName: "Mini", CollectorEnabled: true, CollectLimits: true,
		UpstreamEnabled: false, DisplayEnabled: false,
	})
	var fe *fault.Error
	if !errors.As(err, &fe) || fe.FieldErrors["upstreamEnabled"] == "" {
		t.Fatalf("expected parent-link validation error, got %v", err)
	}

	// Valid update persists and keeps upstream credentials and AllowRemoteConfig intact.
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
	if err != nil || !rt.AllowRemoteConfig || rt.UpstreamToken != "send-tok" || rt.UpstreamURL != "http://127.0.0.1:17321" {
		t.Fatalf("remote update altered local-only credentials/permission: %#v, err=%v", rt, err)
	}
}
