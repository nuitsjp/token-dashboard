package antigravity

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRefresh(t *testing.T) {
	for _, tt := range []struct {
		name, status                 string
		syncFails, wantSync, wantErr bool
	}{
		{"not running", `{"detectedConnections":0,"cachedSessions":9}`, false, false, false},
		{"connected", `{"detectedConnections":2}`, false, true, false},
		{"partial update", `{"detectedConnections":1}`, true, true, true},
		{"missing connection count", `{"cachedSessions":9}`, false, false, true},
		{"invalid JSON", `private output`, false, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var syncs int
			attempted, err := refresh(t.Context(), func(_ context.Context, args ...string) ([]byte, error) {
				switch strings.Join(args, " ") {
				case "antigravity status --json":
					return []byte(tt.status), nil
				case "antigravity sync --no-spinner":
					syncs++
					if tt.syncFails {
						return nil, errors.New("exit status 1")
					}
				default:
					t.Fatalf("unexpected command %v", args)
				}
				return nil, nil
			})
			if (err != nil) != tt.wantErr || attempted != tt.wantSync || (syncs == 1) != tt.wantSync {
				t.Fatalf("attempted=%v syncs=%d err=%v", attempted, syncs, err)
			}
			if err != nil && strings.Contains(err.Error(), tt.status) {
				t.Fatal("raw command output in diagnostic")
			}
		})
	}
}

func TestRunDiscoversNewIDEAndRetriesPartialSync(t *testing.T) {
	prevProbe := hasActiveCandidate
	hasActiveCandidate = func(string) bool { return true }
	t.Cleanup(func() { hasActiveCandidate = prevProbe })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		changed := make(chan struct{}, 1)
		calls := make(chan string, 4)
		first := true
		go Run(ctx, time.Minute, func(_ context.Context, args ...string) ([]byte, error) {
			calls <- args[1]
			if args[1] == "status" {
				return []byte(`{"detectedConnections":1}`), nil
			}
			if first {
				first = false
				return nil, errors.New("partial sync")
			}
			return nil, nil
		}, slog.Default(), changed)
		synctest.Wait()
		if len(calls) != 0 {
			t.Fatal("invoked tokscale without an IDE directory")
		}
		if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-ide"), 0o700); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 2; i++ {
			time.Sleep(time.Minute)
			synctest.Wait()
			if len(calls) != 2 || <-calls != "status" || <-calls != "sync" || len(changed) != 1 {
				t.Fatalf("poll %d: expected status, sync and a graph notification", i)
			}
			<-changed
		}
	})
}

func TestRunSkipsTokscaleWhenNoCandidateProcess(t *testing.T) {
	prevProbe := hasActiveCandidate
	hasActiveCandidate = func(string) bool { return false }
	t.Cleanup(func() { hasActiveCandidate = prevProbe })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity-ide"), 0o700); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := 0
		go Run(ctx, time.Minute, func(_ context.Context, _ ...string) ([]byte, error) {
			calls++
			return []byte(`{"detectedConnections":0}`), nil
		}, slog.Default(), nil)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if calls != 0 {
			t.Fatalf("expected 0 tokscale invocations without active candidate, got %d", calls)
		}
	})
}

func TestRunStopsDuringSync(t *testing.T) {
	prevProbe := hasActiveCandidate
	hasActiveCandidate = func(string) bool { return true }
	t.Cleanup(func() { hasActiveCandidate = prevProbe })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "antigravity"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	done := make(chan struct{})
	changed := make(chan struct{}, 1)
	go func() {
		defer close(done)
		Run(ctx, time.Second, func(ctx context.Context, args ...string) ([]byte, error) {
			if args[1] == "status" {
				return []byte(`{"detectedConnections":1}`), nil
			}
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}, slog.Default(), changed)
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("sync did not start")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sync did not stop")
	}
	if len(changed) != 0 {
		t.Fatal("queued a graph after cancellation")
	}
}
