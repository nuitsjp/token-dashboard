//go:build !windows || server

package main

import (
	"context"
	"token-monitor-turzx/internal/desktop"
)

func backgroundCommand(appConfig) (bool, error) { return false, nil }

func startBackground(ctx context.Context, worker usageWorker, _ *desktop.Controls, _ func(bool)) (func(), error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.run(ctx, nil)
	}()
	return func() { <-done }, nil
}
