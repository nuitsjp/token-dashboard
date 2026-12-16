package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"token-monitor-turzx/internal/appstate"
	"token-monitor-turzx/internal/updates"
)

var buildUpdateSource, buildUpdatePublicKey string

// An agent only fetches a package in response to a permitted command. No
// remote message can supply a path, an executable or command-line arguments.
func agentUpdater(dir string, logger *slog.Logger, stop func(), restart chan<- string) func(context.Context, string) error {
	if buildUpdateSource == "" || buildUpdatePublicKey == "" {
		return nil
	}
	cfg := updates.Config{AppID: updates.AgentID, Version: buildVersion, Arch: runtime.GOARCH,
		Source: buildUpdateSource, PublicKey: buildUpdatePublicKey, CacheDir: filepath.Join(dir, "agent-updates"), Enabled: true}
	return func(ctx context.Context, version string) error {
		svc := updates.New(cfg, &appstate.State{}, logger, func(string, any) {}, func(path string) error {
			defer os.Remove(filepath.Dir(path))
			defer os.Remove(path)
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if err = replaceAgent(path, exe); err != nil {
				return err
			}
			restart <- exe
			return nil
		}, stop)
		return updates.ApplyVersion(ctx, svc, version)
	}
}

// Extract exactly the expected binary. Never use archive names to construct
// paths or overwrite the user's config, service unit or data files.
func replaceAgent(archive, exe string) error {
	installed, err := os.Stat(exe)
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	name := "token-dashboard-agent"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	src, err := z.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.CreateTemp(filepath.Dir(exe), ".td-agent-*")
	if err != nil {
		return err
	}
	defer os.Remove(dst.Name())
	const limit = 128 << 20
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err == nil && (n == 0 || n > limit) {
		err = errors.New("invalid Agent size")
	}
	if err == nil {
		err = dst.Chmod(installed.Mode().Perm())
	}
	if err == nil {
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return swapBinary(exe, dst.Name())
}
