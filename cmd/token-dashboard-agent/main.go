package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"token-monitor-turzx/internal/agentconfig"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
)

var buildVersion = "1.0.0-dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "token-dashboard-agent:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("token-dashboard-agent", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to agent JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" {
		return errors.New("--config is required")
	}

	cfg, err := agentconfig.Load(*configPath)
	if err != nil {
		return err
	}
	if cfg.Collector.Enabled {
		return errors.New("collector role is not enabled in this release stage")
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	logger.Info("agent_starting", "version", buildVersion, "os", runtime.GOOS, "arch", runtime.GOARCH, "hubEnabled", cfg.Hub.Enabled, "hubId", cfg.HubID)

	store, err := hubstore.Open(cfg.DataDir, cfg.HubID)
	if err != nil {
		return err
	}
	hubSrv, err := hubserver.New(hubserver.Config{
		IngestToken: cfg.Hub.IngestToken,
		ReadToken:   cfg.Hub.ReadToken,
	}, store, logger)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Hub.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Hub.Listen, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpSrv := &http.Server{
		Handler:           hubSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Cancel active SSE streams promptly on shutdown while keeping WriteTimeout unlimited.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("hub_listening", "addr", ln.Addr().String(), "hubId", cfg.HubID)
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
			return
		}
		errCh <- nil
	}()

	select {
	case serveErr := <-errCh:
		return serveErr
	case <-ctx.Done():
		logger.Info("agent_stopping")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return <-errCh
	}
}
