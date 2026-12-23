// Package antigravity refreshes the IDE cache read by tokscale graph.
package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

var hasActiveCandidate = defaultHasActiveCandidate

// OverrideCandidateCheck replaces the OS process check in tests and returns a restore function.
func OverrideCandidateCheck(fn func(string) bool) func() {
	prev := hasActiveCandidate
	hasActiveCandidate = fn
	return func() { hasActiveCandidate = prev }
}

// Run checks for a running IDE independently of Cursor, graph and quota reads.
// The local reader needs a change signal. Collectors already poll graph.
func Run(ctx context.Context, interval time.Duration, run func(context.Context, ...string) ([]byte, error), logger *slog.Logger, changed chan<- struct{}) {
	home, err := os.UserHomeDir()
	if err != nil {
		logger.Warn("antigravity_home_unavailable")
		return
	}
	failed := false
	for ctx.Err() == nil {
		if hasIDEData(home) && hasActiveCandidate(home) {
			attempted, err := refresh(ctx, run)
			if ctx.Err() != nil {
				return
			}
			if err != nil && !failed {
				logger.Warn("antigravity_sync_failed", "cause", err)
			}
			failed = err != nil
			if attempted {
				// Even an unsuccessful sync can have written some sessions.
				select {
				case changed <- struct{}{}:
				default:
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Avoid starting a process to inspect language servers on machines without
// Antigravity. Recheck on each poll so an IDE opened later can be discovered.
func hasIDEData(home string) bool {
	for _, name := range []string{"antigravity", "antigravity-ide", "antigravity-backup"} {
		if info, err := os.Stat(filepath.Join(home, ".gemini", name)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

func refresh(ctx context.Context, run func(context.Context, ...string) ([]byte, error)) (bool, error) {
	raw, err := run(ctx, "antigravity", "status", "--json")
	if err != nil {
		return false, err
	}
	var status struct {
		Connections *int `json:"detectedConnections"`
	}
	if json.Unmarshal(raw, &status) != nil || status.Connections == nil || *status.Connections < 0 {
		return false, errors.New("invalid tokscale antigravity status")
	}
	if *status.Connections == 0 {
		return false, nil
	}
	_, err = run(ctx, "antigravity", "sync", "--no-spinner")
	return true, err
}
