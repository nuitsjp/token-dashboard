package updates

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/fault"
)

func fixture(t *testing.T, version string) (Config, ed25519.PrivateKey, Manifest) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	data := []byte("test installer bytes - never executed")
	hash := sha256.Sum256(data)
	m := Manifest{AppID: "test.app", Version: version, OS: "windows", Arch: "amd64", Filename: "setup.exe", Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:])}
	if err = os.WriteFile(filepath.Join(dir, m.Filename), data, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := Sign(m, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, ManifestName), b, 0600); err != nil {
		t.Fatal(err)
	}
	return Config{AppID: m.AppID, Version: "0.1.0", Arch: m.Arch, Source: dir, PublicKey: base64.StdEncoding.EncodeToString(pub), CacheDir: t.TempDir(), Enabled: true}, key, m
}
func testUpdater(cfg Config, state *appstate.State, launch func(string) error, approveQuit func()) *Service {
	return New(cfg, state, slog.New(slog.NewTextHandler(io.Discard, nil)), func(string, any) {}, launch, approveQuit)
}
func TestVerifiedFolderUpdate(t *testing.T) {
	cfg, _, _ := fixture(t, "0.2.0")
	state := &appstate.State{}
	launched, approved := false, false
	s := testUpdater(cfg, state, func(path string) error {
		launched = true
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
		return nil
	}, func() {
		if !launched {
			t.Fatal("quit approved before installer launch")
		}
		approved = true
	})
	status, err := s.Check(context.Background())
	if err != nil || !status.Available {
		t.Fatalf("check %#v %v", status, err)
	}
	status, err = s.Download(context.Background())
	if err != nil || status.Phase != "ready" {
		t.Fatalf("download %#v %v", status, err)
	}
	if err = s.Apply(); err != nil {
		t.Fatal(err)
	}
	if !launched || !approved {
		t.Fatal("update did not hand off")
	}
	if _, err := state.Begin(); err == nil {
		t.Fatal("work accepted after update exit")
	}
}

func TestRemoteAgentOnlyHandsOffRequestedSignedArchive(t *testing.T) {
	for _, scenario := range []string{"ok", "wrong-os", "wrong-arch", "wrong-version", "older", "tamper"} {
		t.Run(scenario, func(t *testing.T) {
			cfg, key, m := fixture(t, "2.0.0")
			cfg.AppID, m.AppID, m.OS = AgentID, AgentID, runtime.GOOS
			version := m.Version
			switch scenario {
			case "wrong-os":
				m.OS = "linux"
				if runtime.GOOS == "linux" {
					m.OS = "windows"
				}
			case "wrong-arch":
				m.Arch = "arm64"
			case "wrong-version":
				version = "2.0.1"
			case "older":
				cfg.Version = "2.1.0"
			}
			archive := "token-dashboard-agent-" + m.Version + "-" + m.OS + "-" + m.Arch + ".zip"
			path := filepath.Join(cfg.Source, archive)
			if err := os.Rename(filepath.Join(cfg.Source, m.Filename), path); err != nil {
				t.Fatal(err)
			}
			m.Filename = archive
			envelope, err := Sign(m, key)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cfg.Source, AgentManifestName(runtime.GOOS, cfg.Arch)), envelope, 0600); err != nil {
				t.Fatal(err)
			}
			if scenario == "tamper" {
				if err := os.WriteFile(path, make([]byte, m.Size), 0600); err != nil {
					t.Fatal(err)
				}
			}
			started, quit := false, false
			s := testUpdater(cfg, &appstate.State{}, func(string) error { started = true; return nil }, func() { quit = true })
			err = ApplyVersion(t.Context(), s, version)
			if ok := scenario == "ok"; (err == nil) != ok || started != ok || quit != ok {
				t.Fatalf("started=%t quit=%t err=%v", started, quit, err)
			}
		})
	}
}
func TestTamperingAndWrongKey(t *testing.T) {
	cfg, key, m := fixture(t, "0.2.0")
	b, _ := Sign(m, key)
	var envelope Envelope
	json.Unmarshal(b, &envelope)
	payload, _ := base64.StdEncoding.DecodeString(envelope.Payload)
	payload[5] ^= 1
	envelope.Payload = base64.StdEncoding.EncodeToString(payload)
	tampered, _ := json.Marshal(envelope)
	if _, err := Verify(tampered, key.Public().(ed25519.PublicKey)); err == nil {
		t.Fatal("tampered payload accepted")
	}
	wrong, _, _ := ed25519.GenerateKey(rand.Reader)
	cfg.PublicKey = base64.StdEncoding.EncodeToString(wrong)
	if _, err := testUpdater(cfg, &appstate.State{}, nil, func() {}).Check(context.Background()); err == nil {
		t.Fatal("wrong key accepted")
	}
}
func TestWrongTargetAndOlderVersion(t *testing.T) {
	cfg, _, _ := fixture(t, "0.0.1")
	s := testUpdater(cfg, &appstate.State{}, nil, func() {})
	status, err := s.Check(context.Background())
	if err != nil || status.Available {
		t.Fatalf("downgrade offered %#v %v", status, err)
	}
	if _, err = s.Download(context.Background()); err == nil {
		t.Fatal("downgrade downloadable")
	}
	cfg.AppID = "different.app"
	if _, err = testUpdater(cfg, &appstate.State{}, nil, func() {}).Check(context.Background()); err == nil {
		t.Fatal("wrong target accepted")
	}
}
func TestCorruptDownloadAndRecheckBeforeApply(t *testing.T) {
	cfg, _, m := fixture(t, "0.2.0")
	s := testUpdater(cfg, &appstate.State{}, func(string) error { t.Fatal("untrusted file executed"); return nil }, func() {})
	if _, err := s.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Download(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.staged, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(); err == nil {
		t.Fatal("mutable staged file trusted")
	}
	if err := os.WriteFile(filepath.Join(cfg.Source, m.Filename), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Download(context.Background()); err == nil {
		t.Fatal("corrupt download accepted")
	}
}
func TestLaunchFailureAllowsContinuedUse(t *testing.T) {
	cfg, _, _ := fixture(t, "0.2.0")
	state := &appstate.State{}
	s := testUpdater(cfg, state, func(string) error { return errors.New("blocked") }, func() { t.Fatal("quit approved after failed launch") })
	if _, err := s.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Download(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(); err == nil {
		t.Fatal("expected launch failure")
	}
	done, err := state.Begin()
	if err != nil {
		t.Fatal("application left blocked")
	}
	done()
}
func TestVersionAndPathValidation(t *testing.T) {
	for _, v := range []string{"1", "1.0.0-beta", "01.2.3", "65536.0.0", "1.0.-1"} {
		if _, err := CompareVersion(v, "0.1.0"); err == nil {
			t.Fatalf("invalid version %q accepted", v)
		}
	}
	if n, err := CompareVersion("1.10.0", "1.9.9"); err != nil || n != 1 {
		t.Fatal("not numeric comparison")
	}
	_, key, m := fixture(t, "0.2.0")
	for _, name := range []string{"../setup.exe", `dir\setup.exe`, "https:setup.exe"} {
		m.Filename = name
		if _, err := Sign(m, key); err == nil {
			t.Fatal("unsafe filename accepted")
		}
	}
}
func TestCancelledDownloadCleansStage(t *testing.T) {
	cfg, _, _ := fixture(t, "0.2.0")
	s := testUpdater(cfg, &appstate.State{}, nil, func() {})
	s.Check(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Download(ctx); err == nil {
		t.Fatal("cancellation ignored")
	}
	entries, _ := os.ReadDir(cfg.CacheDir)
	if len(entries) != 0 {
		t.Fatal("failed download retained")
	}
}

func TestBusyCheckLeavesStatusUnchanged(t *testing.T) {
	cfg, _, _ := fixture(t, "0.2.0")
	s := testUpdater(cfg, &appstate.State{}, nil, func() {})
	release, err := s.acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	before := s.GetStatus()
	if _, err = s.Check(context.Background()); fault.Public(err).Code != "BUSY" {
		t.Fatalf("busy check error = %v", err)
	}
	if after := s.GetStatus(); after != before {
		t.Fatalf("busy check changed status: before %#v after %#v", before, after)
	}
}

func waitForReadyStatus(t *testing.T, statuses <-chan Status, version string) Status {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		select {
		case status := <-statuses:
			if status.Version == version {
				return status
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for ready %s", version)
		}
	}
}

func drainReadyStatuses(statuses chan Status) {
	for {
		select {
		case <-statuses:
		default:
			return
		}
	}
}

func TestRunPeriodicallyPreservesReadyAndAvoidsDuplicates(t *testing.T) {
	cfg, key, m := fixture(t, "0.2.0")
	readyStatuses := make(chan Status, 32)
	readyVersions := make(chan string, 8)
	s := New(cfg, &appstate.State{}, slog.New(slog.NewTextHandler(io.Discard, nil)), func(event string, value any) {
		if event == ProgressEvent {
			if status, ok := value.(Status); ok && status.Phase == "ready" {
				readyStatuses <- status
			}
		}
	}, nil, func() {})
	ticks := make(chan time.Time, 4)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runWithTicker(ctx, s, func(version string) { readyVersions <- version }, ticks)
		close(done)
	}()

	select {
	case version := <-readyVersions:
		if version != m.Version {
			t.Fatalf("startup notification version = %s, want %s", version, m.Version)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for startup notification")
	}
	drainReadyStatuses(readyStatuses)

	// A failed periodic manifest request leaves the verified ready state intact.
	missing := t.TempDir()
	s.cfg.Source = filepath.Join(missing, "does-not-exist")
	ticks <- time.Now()
	status := waitForReadyStatus(t, readyStatuses, m.Version)
	if status.Phase != "ready" || !status.Available {
		t.Fatalf("ready state lost after check failure: %#v", status)
	}
	select {
	case version := <-readyVersions:
		t.Fatalf("duplicate notification after failed check: %s", version)
	default:
	}
	s.cfg.Source = cfg.Source

	// A successful same-version check must retain the staged bytes and avoid a
	// second download. Corrupting the source makes a duplicate download fail.
	if err := os.WriteFile(filepath.Join(cfg.Source, m.Filename), []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	drainReadyStatuses(readyStatuses)
	ticks <- time.Now()
	waitForReadyStatus(t, readyStatuses, m.Version)
	if status := s.GetStatus(); status.Phase != "ready" || status.Version != m.Version {
		t.Fatalf("same-version check changed state: %#v", status)
	}
	select {
	case version := <-readyVersions:
		t.Fatalf("duplicate notification for same version: %s", version)
	default:
	}

	// Restore the source and publish a newer signed release. It is staged and
	// announced once, while a later same-version check remains idempotent.
	m = writeTestRelease(t, cfg.Source, key, m, "0.3.0", []byte("new installer bytes"))
	drainReadyStatuses(readyStatuses)
	ticks <- time.Now()
	select {
	case version := <-readyVersions:
		if version != m.Version {
			t.Fatalf("new release notification version = %s, want %s", version, m.Version)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for new release notification")
	}
	waitForReadyStatus(t, readyStatuses, m.Version)
	if status := s.GetStatus(); status.Phase != "ready" || status.Version != m.Version {
		t.Fatalf("new release was not staged: %#v", status)
	}

	drainReadyStatuses(readyStatuses)
	ticks <- time.Now()
	waitForReadyStatus(t, readyStatuses, m.Version)
	select {
	case version := <-readyVersions:
		t.Fatalf("duplicate notification for newer version: %s", version)
	default:
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
}

func writeTestRelease(t *testing.T, dir string, key ed25519.PrivateKey, previous Manifest, version string, data []byte) Manifest {
	t.Helper()
	hash := sha256.Sum256(data)
	m := previous
	m.Version = version
	m.Size = int64(len(data))
	m.SHA256 = hex.EncodeToString(hash[:])
	if err := os.WriteFile(filepath.Join(dir, m.Filename), data, 0600); err != nil {
		t.Fatal(err)
	}
	signed, err := Sign(m, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), signed, 0600); err != nil {
		t.Fatal(err)
	}
	return m
}
