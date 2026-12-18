//go:build !windows || server

package main

import (
	"context"
	"os"
	"path/filepath"

	"token-monitor-turzx/internal/desktop"
)

func defaultDataDirectory(id string) (string, error) {
	base, err := os.UserConfigDir()
	return filepath.Join(base, id), err
}

func backgroundCommand(appConfig) (bool, error) { return false, nil }

func startBackground(ctx context.Context, worker usageWorker, _ *desktop.Controls, _ func(bool)) (func(), error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.run(ctx, nil)
	}()
	return func() { <-done }, nil
}
