package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
)

type limitState struct {
	Warn, Critical, BelowReset bool
	ResetsAt                   int64 `json:"ResetsAt,omitempty"`
}

type alertState struct {
	Limits  map[string]limitState
	CostDay string
	Offline map[string]bool
}

func newState() alertState {
	return alertState{Limits: map[string]limitState{}, Offline: map[string]bool{}}
}

// Keep account labels, device names and notification text out of the state file.
func stateKey(fields ...string) string {
	data, _ := json.Marshal(fields)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

// Open restores suppression flags, not the user's notification history.
func Open(path string, deliver func(Event), logger *slog.Logger) *Engine {
	e := New(deliver, logger)
	e.path = path
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return e
	}
	var saved alertState
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Limits == nil || saved.Offline == nil {
		e.logger.Warn("notification_state_read_failed")
		return e
	}
	e.state = saved
	return e
}

func (e *Engine) saveState() {
	if e.path == "" {
		return
	}
	if err := writeState(e.path, e.state); err != nil {
		e.logger.Warn("notification_state_save_failed", "cause", err)
	}
}

func writeState(path string, state alertState) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".notification-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
