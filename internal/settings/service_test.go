//go:build windows

package settings

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/turzx"
)

const (
	first  = `USB\VID_1CBE&PID_0092\633A6E01A48A0706`
	second = `USB\VID_1CBE&PID_0092\8F21C4D09B3E5A17`
)

func newService(t *testing.T, devices *[]turzx.Device) (*Service, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	list := func() ([]turzx.Device, error) { return *devices, nil }
	return New(path, "test.app", list, slog.New(slog.NewTextHandler(io.Discard, nil))), path
}

func fieldErrors(t *testing.T, err error) map[string]string {
	t.Helper()
	var public *fault.Error
	if !errors.As(err, &public) || public.Code != "VALIDATION" {
		t.Fatalf("want validation error, got %v", err)
	}
	return public.FieldErrors
}

func TestServiceRejectsDesktopEditBasedOnStaleSettings(t *testing.T) {
	worker, path := newService(t, &[]turzx.Device{})
	desktop := New(path, "test.app", nil, slog.Default())
	if err := PreserveIdentity(worker); err != nil {
		t.Fatal(err)
	}
	var edit Commit
	RouteWrites(desktop, func(c Commit) error { edit = c; return nil })
	if err := SetWidgetEnabled(desktop, true); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	var stale *fault.Error
	if err := ApplyCommit(worker, edit); !errors.As(err, &stale) || stale.Code != "SETTINGS_CHANGED" {
		t.Fatalf("stale edit returned %v", err)
	}
	view, err := worker.Get()
	if err != nil || view.Source != "Hub" || view.Widget.Enabled {
		t.Fatalf("concurrent save was overwritten: %v, %v", view, err)
	}
	// Reloading the desktop and repeating the edit must keep the Hub change.
	RouteWrites(desktop, func(c Commit) error { return ApplyCommit(worker, c) })
	if err := SetWidgetEnabled(desktop, true); err != nil {
		t.Fatal(err)
	}
	view, err = worker.Get()
	if err != nil || view.Source != "Hub" || !view.Widget.Enabled {
		t.Fatalf("reloaded edit failed: %v, %v", view, err)
	}
}

func TestSaveKeepsSelectedDisplayWhileUnplugged(t *testing.T) {
	devices := []turzx.Device{{ID: first, Name: "TURZX1.0 (633A6E01)"}, {ID: second, Name: "TURZX1.0 (8F21C4D0)"}}
	s, _ := newService(t, &devices)
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "secret", DisplayID: second}); err != nil {
		t.Fatal(err)
	}
	devices = devices[:1]
	view, err := s.Get()
	if err != nil {
		t.Fatal(err)
	}
	if view.DisplayID != second || len(view.Displays) != 2 {
		t.Fatalf("view = %+v", view)
	}
	if d := view.Displays[1]; d.DeviceID != second || d.Name != "TURZX1.0 (8F21C4D0)" || d.Connected {
		t.Fatalf("unplugged display = %+v", d)
	}
	if target, err := DisplayTarget(s); err != nil || target != second {
		t.Fatalf("unplugged target = %q, %v", target, err)
	}
	// Saving again while unplugged keeps the selection and its name.
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", DisplayID: second}); err != nil {
		t.Fatal(err)
	}
	if view, _ := s.Get(); view.Displays[1].Name != "TURZX1.0 (8F21C4D0)" {
		t.Fatalf("view = %+v", view)
	}
}

func TestDisplayTargetAutomaticUsesFirstConnected(t *testing.T) {
	devices := []turzx.Device{{ID: first, Name: "TURZX1.0 (633A6E01)"}, {ID: second, Name: "TURZX1.0 (8F21C4D0)"}}
	s, _ := newService(t, &devices)
	if target, err := DisplayTarget(s); err != nil || target != first {
		t.Fatalf("automatic target = %q, %v", target, err)
	}
}

func TestSaveLocalWithoutHubConnectionAndReload(t *testing.T) {
	devices := []turzx.Device{{ID: first, Name: "TURZX1.0 (633A6E01)"}}
	s, path := newService(t, &devices)

	view, err := s.Save(SaveRequest{Source: "Local", DisplayID: first})
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != "Local" || view.URL != "" || view.TokenSet || view.DisplayID != first {
		t.Fatalf("view = %+v", view)
	}

	reloaded := New(path, "test.app", func() ([]turzx.Device, error) { return devices, nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	view, err = reloaded.Get()
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != "Local" || view.DisplayID != first {
		t.Fatalf("reloaded view = %+v", view)
	}
	if source, err := Source(reloaded); err != nil || source != "Local" {
		t.Fatalf("source = %q, %v", source, err)
	}
}

func TestSaveLocalKeepsSavedConnection(t *testing.T) {
	devices := []turzx.Device{}
	s, _ := newService(t, &devices)
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	saved, _, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Connection == "" {
		t.Fatal("Hub connection was not saved")
	}

	view, err := s.Save(SaveRequest{Source: "Local"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Source != "Local" || view.URL != "https://hub.example.com" || !view.TokenSet {
		t.Fatalf("view = %+v", view)
	}
	after, _, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	if after.Source != "Local" || after.Connection != saved.Connection {
		t.Fatalf("saved file = %+v, before = %+v", after, saved)
	}
}

func TestSaveRejectsUnknownDisplay(t *testing.T) {
	devices := []turzx.Device{{ID: first, Name: "TURZX1.0 (633A6E01)"}}
	s, path := newService(t, &devices)
	_, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "secret", DisplayID: second})
	if fieldErrors(t, err)["displayID"] == "" {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected input was saved")
	}
}

func TestSaveValidatesURLAndToken(t *testing.T) {
	devices := []turzx.Device{}
	s, _ := newService(t, &devices)
	for _, url := range []string{"", "ftp://hub", "https://", "https://user@hub", "https://hub/api", "https://hub?x=1", "https://hub#x"} {
		if fieldErrors(t, mustFail(t, s, SaveRequest{Source: "Hub", URL: url, Token: "secret"}))["url"] == "" {
			t.Errorf("accepted %q", url)
		}
	}
	if fieldErrors(t, mustFail(t, s, SaveRequest{Source: "Hub", URL: "https://hub"}))["token"] == "" {
		t.Error("accepted a missing token")
	}
	if fieldErrors(t, mustFail(t, s, SaveRequest{Source: "Hub", URL: "https://hub", Token: "a\nb"}))["token"] == "" {
		t.Error("accepted a control character")
	}
	view, err := s.Save(SaveRequest{Source: "Hub", URL: " http://127.0.0.1:8080/ ", Token: "secret"})
	if err != nil || view.URL != "http://127.0.0.1:8080" {
		t.Fatalf("view = %+v, %v", view, err)
	}
}

func mustFail(t *testing.T, s *Service, req SaveRequest) error {
	t.Helper()
	_, err := s.Save(req)
	if err == nil {
		t.Fatalf("Save(%+v) succeeded", req)
	}
	return err
}

func TestSaveEncryptsAndKeepsTokenWhenBlank(t *testing.T) {
	devices := []turzx.Device{}
	s, path := newService(t, &devices)
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "first-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub.example.com"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{"example.com", "first-secret"} {
		if strings.Contains(string(data), plain) {
			t.Fatalf("settings file contains %q", plain)
		}
	}
	_, conn, err := s.read()
	if err != nil || conn != (connection{URL: "https://hub.example.com", Token: "first-secret"}) {
		t.Fatalf("connection = %+v, %v", conn, err)
	}
	if view, _ := s.Get(); !view.TokenSet || view.DisplayID != "" {
		t.Fatalf("view = %+v", view)
	}
}

func TestSharedHubKeepsSeparateTokensAndPinsForwardingDestination(t *testing.T) {
	s, path := newService(t, &[]turzx.Device{})
	roles := &RolesSave{CollectorEnabled: true, DisplayEnabled: true, UpstreamEnabled: true, UseDisplayHub: true, UpstreamURL: "https://unused.example.com"}
	req := SaveRequest{Source: "Hub", URL: "https://one.example.com/", Token: "read-one", Roles: roles}
	if fieldErrors(t, mustFail(t, s, req))["roles.upstreamToken"] == "" {
		t.Fatal("a read token cannot replace the ingest token")
	}
	roles.UpstreamToken = "send-one"
	view, err := s.Save(req)
	if err != nil || !view.Roles.UseDisplayHub || view.Roles.UpstreamURL != "https://one.example.com" {
		t.Fatalf("failed to share the normalized display URL: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "example.com") || strings.Contains(string(raw), "read-one") || strings.Contains(string(raw), "send-one") {
		t.Fatalf("expected protected URLs and tokens: %v", err)
	}

	// Saving a different display Hub must not silently send a saved ingest token to it.
	req.URL, req.Token, roles.UpstreamToken = "https://two.example.com", "read-two", ""
	if fieldErrors(t, mustFail(t, s, req))["roles.upstreamToken"] == "" {
		t.Fatal("a destination change must require its ingest token")
	}
	reopened := New(path, "test.app", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	check, err := reopened.Get()
	if err != nil || !check.Roles.UseDisplayHub || check.Roles.UpstreamURL != check.URL {
		t.Fatalf("shared destination was not restored: %v", err)
	}
	url, token, err := Connection(reopened)
	if err != nil || url != "https://one.example.com" || token != "read-one" {
		t.Fatalf("failed save changed the display connection: %v", err)
	}
	runtime, err := Roles(reopened)
	if err != nil || runtime.UpstreamURL != url || runtime.UpstreamToken != "send-one" {
		t.Fatalf("failed save changed forwarding: %v", err)
	}
	roles.UpstreamToken = "send-two"
	if _, err := reopened.Save(req); err != nil {
		t.Fatal(err)
	}
	roles.UseDisplayHub, roles.UpstreamURL, roles.UpstreamToken = false, req.URL+"/", ""
	independent, err := reopened.Save(req)
	if err != nil || independent.Roles.UseDisplayHub || independent.Roles.UpstreamURL != req.URL {
		t.Fatalf("an explicitly separate URL must stay separate even when equal: %v", err)
	}
	roles.DisplayEnabled = false
	if _, err := reopened.Save(SaveRequest{Source: "Local", Roles: roles}); err != nil {
		t.Fatal(err)
	}
	runtime, err = Roles(reopened)
	if err != nil || runtime.UpstreamURL != req.URL || runtime.UpstreamToken != "send-two" {
		t.Fatalf("local display lost the independent forwarding credentials: %v", err)
	}
}

func TestLocalForwardingRetainsSharingOnlyForTheSavedDisplayHub(t *testing.T) {
	s, path := newService(t, &[]turzx.Device{})
	const url = "https://one.example.com"
	roles := &RolesSave{CollectorEnabled: true, DisplayEnabled: true, UpstreamEnabled: true, UseDisplayHub: true, UpstreamToken: "send"}
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: url, Token: "read", Roles: roles}); err != nil {
		t.Fatal(err)
	}
	roles.DisplayEnabled = false
	roles.UpstreamToken, roles.UpstreamURL = "", url+"/"
	local := SaveRequest{Source: "Local", URL: "https://unsaved.example.com", Roles: roles}
	if _, err := s.Save(local); err != nil {
		t.Fatal(err)
	}
	reopened := New(path, "test.app", func() ([]turzx.Device, error) { return nil, nil }, slog.Default())
	view, err := reopened.Get()
	if err != nil || !view.Roles.UseDisplayHub || view.Roles.UpstreamURL != url || view.URL != url {
		t.Fatalf("Local mode did not preserve the shared destination: %v", err)
	}
	roles.UpstreamURL = "https://other.example.com"
	if fieldErrors(t, mustFail(t, reopened, local))["roles.upstreamUrl"] == "" {
		t.Fatal("a different Local destination cannot use the saved display URL")
	}
}

func TestUpdateTokenIsSeparateAndBoundToOneHub(t *testing.T) {
	s, _ := newService(t, &[]turzx.Device{})
	roles := &RolesSave{DisplayEnabled: true, CollectorEnabled: true, UpstreamEnabled: true, UseDisplayHub: true, UpstreamToken: "send"}
	req := SaveRequest{Source: "Hub", URL: "https://one.example.com", Token: "read", Roles: roles}
	for _, token := range []string{"read", "send"} {
		roles.UpstreamUpdateToken = token
		if fieldErrors(t, mustFail(t, s, req))["roles.upstreamUpdateToken"] == "" {
			t.Fatal("reused a usage token")
		}
	}
	roles.UpstreamUpdateToken = "manage"
	roles.HubUpdateToken = "read"
	if fieldErrors(t, mustFail(t, s, req))["roles.hubUpdateToken"] == "" {
		t.Fatal("reused the display credential for Hub management")
	}
	roles.HubUpdateToken = ""
	req.URL = "http://one.example.com"
	if fieldErrors(t, mustFail(t, s, req))["roles.upstreamUpdateToken"] == "" {
		t.Fatal("cleartext management allowed")
	}
	req.URL = "https://one.example.com"
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	roles.UpstreamUpdateToken = ""
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	if runtime, err := Roles(s); err != nil || runtime.UpdateURL != req.URL || runtime.UpstreamUpdateToken != "manage" || runtime.AllowRemoteUpdate {
		t.Fatalf("saved management credentials or permission changed: %v", err)
	}
	req.URL = "https://two.example.com"
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	if runtime, err := Roles(s); err != nil || runtime.UpstreamUpdateToken != "" || runtime.UpdateURL != "" {
		t.Fatalf("credential carried to another Hub: %v", err)
	}
}

func TestExistingForwardingPairSurvivesConnectionEdits(t *testing.T) {
	s, path := newService(t, &[]turzx.Device{})
	const url = "https://shared.example.com"
	req := SaveRequest{Source: "Hub", URL: url, Token: "read"}
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	saved, _, err := s.read()
	if err != nil {
		t.Fatal(err)
	}
	// The existing profile has a separate URL and an encrypted ingest token.
	saved.Roles = &storedRoles{UpstreamEnabled: true, UpstreamURL: url}
	saved.RolesSecrets, err = s.sealRolesSecrets(rolesSecrets{UpstreamToken: "send"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.write(saved); err != nil {
		t.Fatal(err)
	}
	v, err := s.Get()
	if err != nil || !v.Roles.UseDisplayHub || v.Roles.UpstreamURL != url || !v.Roles.UpstreamTokenSet {
		t.Fatalf("matching destinations were not recognized: %v", err)
	}
	req.Token = ""
	req.Roles = &RolesSave{CollectorEnabled: true, DisplayEnabled: true, UpstreamEnabled: true, UseDisplayHub: true}
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), url) {
		t.Fatalf("shared destination still stored in plaintext: %v", err)
	}
	req.Roles = &RolesSave{UpstreamEnabled: false, UpstreamURL: "https://other.example.com", UpstreamToken: "hidden-edit"}
	if _, err := s.Save(req); err != nil {
		t.Fatal(err)
	}
	rt, err := Roles(s)
	if err != nil || rt.UpstreamEnabled || rt.UpstreamURL != url || rt.UpstreamToken != "send" {
		t.Fatalf("disabled forwarding changed the saved credentials: %v", err)
	}
}

func TestUnreadableFileIsNotOverwritten(t *testing.T) {
	devices := []turzx.Device{}
	s, path := newService(t, &devices)
	if err := os.WriteFile(path, []byte(`{"connection":"bm90LWRwYXBp","displayID":"","displayName":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var public *fault.Error
	if _, err := s.Save(SaveRequest{Source: "Hub", URL: "https://hub", Token: "secret"}); !errors.As(err, &public) || public.Code != "SETTINGS_UNREADABLE" {
		t.Fatalf("err = %v", err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "bm90LWRwYXBp") {
		t.Fatal("unreadable settings were overwritten")
	}
}

func TestLimitStyleDefaultsToGaugesAndIsSavedInTheFile(t *testing.T) {
	devices := []turzx.Device{}
	s, path := newService(t, &devices)
	if view, err := s.Get(); err != nil || view.LimitStyle != "Gauges" || LimitStyle(s) != "Gauges" {
		t.Fatalf("default view = %+v, %v", view, err)
	}
	if _, err := s.Save(SaveRequest{Source: "Local", LimitStyle: "Bars"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"limitStyle": "Bars"`) {
		t.Fatalf("settings file = %s", data)
	}
	if view, _ := s.Get(); view.LimitStyle != "Bars" || LimitStyle(s) != "Bars" {
		t.Fatalf("saved view = %+v", view)
	}
	// An empty style keeps the saved one, and Gauges can be chosen again.
	if view, err := s.Save(SaveRequest{Source: "Local"}); err != nil || view.LimitStyle != "Bars" {
		t.Fatalf("empty style view = %+v, %v", view, err)
	}
	if view, err := s.Save(SaveRequest{Source: "Local", LimitStyle: "Gauges"}); err != nil || view.LimitStyle != "Gauges" {
		t.Fatalf("gauges view = %+v, %v", view, err)
	}
	_, err := s.Save(SaveRequest{Source: "Local", LimitStyle: "Dials"})
	if got := fieldErrors(t, err)["limitStyle"]; got == "" {
		t.Fatal("an unknown style was accepted")
	}
	if LimitStyle(s) != "Gauges" {
		t.Fatalf("style after a rejected save = %q", LimitStyle(s))
	}
}

func TestCycleDefaultsToOffTenSecondsAndIsSavedInTheFile(t *testing.T) {
	devices := []turzx.Device{}
	s, path := newService(t, &devices)
	if on, seconds := CycleSetting(s); on || seconds != 10 {
		t.Fatalf("default = %v, %d", on, seconds)
	}
	if view, err := s.Get(); err != nil || view.Cycle || view.CycleSeconds != 10 {
		t.Fatalf("default view = %+v, %v", view, err)
	}
	on := true
	var changed int
	s.OnDisplaySaved = func() { changed++ }
	if view, err := s.Save(SaveRequest{Source: "Local", Cycle: &on, CycleSeconds: 30}); err != nil || !view.Cycle || view.CycleSeconds != 30 {
		t.Fatalf("saved view = %+v, %v", view, err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"cycle": true`) || !strings.Contains(string(data), `"cycleSeconds": 30`) {
		t.Fatalf("settings file = %s", data)
	}
	// A request without the cycle values, and a save of other values, keep them.
	if view, err := s.Save(SaveRequest{Source: "Local", LimitStyle: "Bars"}); err != nil || !view.Cycle || view.CycleSeconds != 30 {
		t.Fatalf("kept view = %+v, %v", view, err)
	}
	// Turning it off keeps the seconds, and the same values do not tell the display again.
	off := false
	before := changed
	if _, err := s.Save(SaveRequest{Source: "Local", Cycle: &off}); err != nil || changed != before+1 {
		t.Fatalf("off: %v, notified %d times", err, changed-before)
	}
	if on, seconds := CycleSetting(s); on || seconds != 30 {
		t.Fatalf("after off = %v, %d", on, seconds)
	}
	before = changed
	if _, err := s.Save(SaveRequest{Source: "Local", Cycle: &off, CycleSeconds: 30}); err != nil || changed != before {
		t.Fatalf("same values notified %d times, %v", changed-before, err)
	}
	for _, bad := range []int{4, 3601, -1} {
		_, err := s.Save(SaveRequest{Source: "Local", CycleSeconds: bad})
		if fieldErrors(t, err)["cycleSeconds"] == "" {
			t.Fatalf("%d seconds were accepted", bad)
		}
	}
	if _, seconds := CycleSetting(s); seconds != 30 {
		t.Fatalf("seconds after rejected saves = %d", seconds)
	}
}

func TestOnlyANewSourceOrConnectionRestartsReading(t *testing.T) {
	devices := []turzx.Device{{ID: first, Name: "TURZX1.0 (633A6E01)"}}
	s, _ := newService(t, &devices)
	var sources, styles int
	s.OnSaved = func() { sources++ }
	s.OnDisplaySaved = func() { styles++ }
	save := func(req SaveRequest) {
		t.Helper()
		if _, err := s.Save(req); err != nil {
			t.Fatal(err)
		}
	}
	hub := SaveRequest{Source: "Hub", URL: "https://hub.example.com", Token: "secret"}
	save(hub)
	if sources != 1 {
		t.Fatalf("a new source restarted reading %d times", sources)
	}
	// A display or style choice must not interrupt reading, which would blank the image.
	hub.Token, hub.DisplayID, hub.LimitStyle = "", first, "Bars"
	save(hub)
	if sources != 1 || styles != 1 {
		t.Fatalf("display and style: restarts = %d, style changes = %d", sources, styles)
	}
	hub.DisplayID, hub.LimitStyle = "", "Bars"
	save(hub)
	if sources != 1 || styles != 1 {
		t.Fatalf("same style again: restarts = %d, style changes = %d", sources, styles)
	}
	hub.URL, hub.Token = "https://other.example.com", "new-secret"
	save(hub)
	if sources != 2 {
		t.Fatalf("a new connection restarted reading %d times", sources)
	}
	save(SaveRequest{Source: "Local", LimitStyle: "Bars"})
	if sources != 3 {
		t.Fatalf("a new source restarted reading %d times", sources)
	}
}
