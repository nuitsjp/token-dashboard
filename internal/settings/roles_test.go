package settings

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"token-monitor-turzx/internal/hubwire"
	"token-monitor-turzx/internal/turzx"
)

func TestWidgetView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	svc := New(path, "app", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	if WidgetSetting(svc).View != "limits" {
		t.Fatal("new widget should show limits")
	}
	for _, view := range []string{"limits", "devices", "usage"} {
		cfg := &WidgetConfig{Enabled: true, View: view}
		if _, err := svc.Save(SaveRequest{Source: "Local", Widget: cfg}); err != nil || WidgetSetting(svc) != *cfg {
			t.Fatalf("save %q: %v", view, err)
		}
	}
	if _, err := svc.Save(SaveRequest{Source: "Local", Widget: &WidgetConfig{View: "unknown"}}); err == nil {
		t.Fatal("unexpected widget view accepted")
	}
	if WidgetSetting(svc).View != "usage" || !WidgetSetting(svc).Enabled {
		t.Fatal("invalid widget view changed the saved configuration")
	}
	if err := SaveWidgetBounds(svc, -440, 47, 310, 405); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Save(SaveRequest{Source: "Local", Widget: &WidgetConfig{Enabled: true, View: "limits"}})
	if err != nil || view.Widget.X == nil || *view.Widget.X != -440 || view.Widget.Y == nil || *view.Widget.Y != 47 || view.Widget.Width != 310 || view.Widget.Height != 405 || view.Widget.View != "limits" {
		t.Fatalf("changing tabs after moving the widget lost its placement: %+v %v", view.Widget, err)
	}
}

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
		Widget: &WidgetConfig{Enabled: true},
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
	for _, secret := range []string{"secret-hub-ingest", "secret-hub-read", "secret-up-ingest", "100.64.0.1"} {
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

func TestValidListenAddress(t *testing.T) {
	tests := []struct {
		name    string
		address string
		valid   bool
	}{
		{name: "all interfaces", address: "0.0.0.0:17321", valid: true},
		{name: "localhost", address: "localhost:17321", valid: true},
		{name: "empty host", address: ":17321", valid: true},
		{name: "ipv6 any", address: "[::]:17321", valid: true},
		{name: "ipv6 loopback", address: "[::1]:0", valid: true},
		{name: "missing port", address: "127.0.0.1", valid: false},
		{name: "unbracketed ipv6", address: "::1:17321", valid: false},
		{name: "non numeric port", address: "127.0.0.1:http", valid: false},
		{name: "port too large", address: "127.0.0.1:65536", valid: false},
		{name: "missing host and port", address: "", valid: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hubwire.ValidListenAddress(tt.address); got != tt.valid {
				t.Fatalf("hubwire.ValidListenAddress(%q) = %v, want %v", tt.address, got, tt.valid)
			}
		})
	}
}

func TestSaveRolesRejectsInvalidListenAddress(t *testing.T) {
	dir := t.TempDir()
	svc := New(filepath.Join(dir, "settings.json"), "io.github.nuitsjp.token-dashboard", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	_, err := svc.Save(SaveRequest{
		Source: "Local",
		Roles: &RolesSave{
			CollectorEnabled: true,
			CollectLimits:    true,
			NodeID:           "work-win-a",
			HubEnabled:       true,
			HubID:            "work-hub",
			HubListen:        "not-an-address",
			HubIngestToken:   "ingest",
			HubReadToken:     "read",
		},
	})
	if err == nil {
		t.Fatal("Save accepted an invalid Hub listen address")
	}
}
