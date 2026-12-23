//go:build windows

package dirwatch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchIgnoresSQLiteNoiseAndTriggersOnRealChanges(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	hits := make(chan struct{}, 16)
	done := make(chan error, 1)
	go func() {
		done <- Watch(ctx, dir, func() {
			select {
			case hits <- struct{}{}:
			default:
			}
		})
	}()

	// Give ReadDirectoryChangesW a moment to arm its overlapped read.
	time.Sleep(50 * time.Millisecond)

	// Noise files: -shm, empty 0-byte -wal, .lock, .tmp must NOT fire.
	for name, body := range map[string][]byte{
		"conv.db-shm":       make([]byte, 32768),
		"conv.db-wal":       nil,
		"session.jsonl.tmp": []byte("tmp"),
		"sync.lock":         []byte("1"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-hits:
		t.Fatal("noise files triggered dirwatch unexpectedly")
	case <-time.After(200 * time.Millisecond):
	}

	// Non-empty -wal MUST fire.
	if err := os.WriteFile(filepath.Join(dir, "conv.db-wal"), []byte("wal-frame"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hits:
	case <-time.After(2 * time.Second):
		t.Fatal("non-empty -wal did not trigger dirwatch")
	}

	// Drain any coalesced hit from the WAL write before checking a regular session file.
	for len(hits) > 0 {
		<-hits
	}

	if err := os.WriteFile(filepath.Join(dir, "rollout.jsonl"), []byte(`{"ok":true}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hits:
	case <-time.After(2 * time.Second):
		t.Fatal("real .jsonl write did not trigger dirwatch")
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Watch exited with error: %v", err)
	}
}
