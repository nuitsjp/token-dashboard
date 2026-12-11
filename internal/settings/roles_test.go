package settings

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"token-monitor-turzx/internal/turzx"
)

func TestSaveRolesWidgetAndNotificationsEncryptsSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	svc := New(path, "io.github.nuitsjp.token-dashboard", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())

	view, err := svc.Save(SaveRequest{
		Source: "Local",
		Roles: &RolesSave{
			CollectorEnabled: true,
			CollectLimits:    false,
			NodeID:           "work-win-a",
			NodeName:         "Work Windows A",
			HubEnabled:       true,
			HubID:            "work-hub",
			HubListen:        "0.0.0.0:17321",
			HubIngestToken:   "secret-hub-ingest",
			HubReadToken:     "secret-hub-read",
			UpstreamEnabled:  true,
			UpstreamURL:      "http://100.64.0.1:17321/",
			UpstreamToken:    "secret-up-ingest",
		},
		Widget: &WidgetConfig{Enabled: true, Mode: "compact"},
		Notifications: &NotificationConfig{
			Enabled: true, LimitWarnPercent: 25, LimitCriticalPercent: 8, NotifyReset: true, DailyCostLimitUSD: 15.5, NodeOfflineMinutes: 12,
		},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !view.Roles.HubEnabled || !view.Roles.HubIngestTokenSet || !view.Roles.HubReadTokenSet || !view.Roles.UpstreamTokenSet {
		t.Fatalf("unexpected roles view: %+v", view.Roles)
	}
	if view.Roles.UpstreamURL != "http://100.64.0.1:17321" {
		t.Fatalf("expected normalized upstream URL, got %q", view.Roles.UpstreamURL)
	}
	if !view.Widget.Enabled || view.Notifications.LimitWarnPercent != 25 || view.Notifications.DailyCostLimitUSD != 15.5 {
		t.Fatalf("unexpected widget/notifications: %+v %+v", view.Widget, view.Notifications)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-hub-ingest", "secret-hub-read", "secret-up-ingest"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("settings.json leaked plaintext secret %q", secret)
		}
	}

	rt, err := Roles(svc)
	if err != nil {
		t.Fatalf("Roles: %v", err)
	}
	if rt.HubIngestToken != "secret-hub-ingest" || rt.HubReadToken != "secret-hub-read" || rt.UpstreamToken != "secret-up-ingest" {
		t.Fatalf("decrypted roles mismatch: %+v", rt)
	}
}
