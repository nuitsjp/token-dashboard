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
	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubupstream"
)

var buildVersion = "1.0.0-dev"

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "token-dashboard-agent:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	status := len(args) > 0 && args[0] == "status"
	if status {
		args = args[1:]
	}
	fs := flag.NewFlagSet("token-dashboard-agent", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: token-dashboard-agent --config FILE\n       token-dashboard-agent status [--config FILE]")
		fs.PrintDefaults()
	}
	configPath := fs.String("config", "", "agent JSON config file (status defaults to agent.json beside the executable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected argument; use token-dashboard-agent status [--config FILE] to check the Hub")
	}
	if status {
		return showStatus(*configPath, os.Stdout)
	}
	if *configPath == "" {
		return errors.New("--config is required")
	}

	cfg, err := agentconfig.Load(*configPath)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	logger.Info("agent_starting",
		"version", buildVersion,
		"os", runtime.GOOS,
		"arch", runtime.GOARCH,
		"hubEnabled", cfg.Hub.Enabled,
		"collectorEnabled", cfg.Collector.Enabled,
		"upstreamEnabled", cfg.Upstream.Enabled,
		"hubId", cfg.HubID,
		"nodeId", cfg.NodeID,
	)

	storeHubID := ""
	if cfg.Hub.Enabled {
		storeHubID = cfg.HubID
	}
	store, err := hubstore.Open(cfg.DataDir, storeHubID)
	if err != nil {
		return err
	}

	if cfg.NodeName == "" {
		cfg.NodeName, err = os.Hostname()
		if err != nil {
			return fmt.Errorf("device name: %w", err)
		}
	}
	store.SetHost(hubstore.Host{
		NodeID: cfg.NodeID, NodeName: cfg.NodeName, HubName: cfg.NodeName,
		CollectorEnabled: cfg.Collector.Enabled,
	})

	var col *collector.Collector
	if cfg.Collector.Enabled {
		col, err = collector.New(collector.Config{
			NodeID:         cfg.NodeID,
			NodeName:       cfg.NodeName,
			DataDir:        cfg.DataDir,
			TokscalePath:   cfg.Collector.TokscalePath,
			CollectLimits:  cfg.Collector.ShouldCollectLimits(),
			PollInterval:   time.Duration(cfg.Collector.PollSeconds) * time.Second,
			LimitsInterval: time.Duration(cfg.Collector.LimitsSeconds) * time.Second,
		}, func(snap hubstore.NodeSnapshot) error {
			_, ingestErr := store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{snap}})
			return ingestErr
		}, logger)
		if err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart := make(chan string, 1)
	manager := fleet.New(ctx, fleet.Config{
		NodeID: cfg.NodeID, HubID: storeHubID, Name: cfg.NodeName, Version: buildVersion,
		Dir: cfg.DataDir, Agent: true, Parent: cfg.Upstream.Enabled, Allow: cfg.AllowRemoteUpdate,
		Store: store, Logger: logger, Install: agentUpdater(cfg.DataDir, logger, stop, restart),
	})
	var forwarder *hubupstream.Forwarder
	if cfg.Upstream.Enabled {
		forwarder, err = hubupstream.New(hubupstream.Config{
			BaseURL: cfg.Upstream.URL,
			Fleet:   manager, UpdateToken: cfg.Upstream.UpdateToken, AllowRemoteUpdate: cfg.AllowRemoteUpdate,
			IngestToken: cfg.Upstream.IngestToken,
			HubID:       storeHubID,
		}, store, logger)
		if err != nil {
			return err
		}
	}

	var hubSrv *hubserver.Server
	var ln net.Listener
	if cfg.Hub.Enabled {
		hubSrv, err = hubserver.New(hubserver.Config{
			IngestToken: cfg.Hub.IngestToken,
			ReadToken:   cfg.Hub.ReadToken,
			Fleet:       manager, UpdateToken: cfg.Hub.UpdateToken,
		}, store, logger)
		if err != nil {
			return err
		}
		ln, err = net.Listen("tcp", cfg.Hub.Listen)
		if err != nil {
			return fmt.Errorf("listen %s: %w", cfg.Hub.Listen, err)
		}
	}

	var forwarderDone chan struct{}
	if forwarder != nil {
		forwarderDone = make(chan struct{})
		go func() {
			defer close(forwarderDone)
			forwarder.Run(ctx)
		}()
	}

	var collectorDone chan struct{}
	if col != nil {
		collectorDone = make(chan struct{})
		go func() {
			defer close(collectorDone)
			col.Run(ctx)
		}()
	}

	var runErr error
	if hubSrv != nil {
		httpSrv := &http.Server{
			Handler:           hubSrv.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			BaseContext:       func(net.Listener) context.Context { return ctx },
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
			stop()
			runErr = serveErr
		case <-ctx.Done():
			logger.Info("agent_stopping")
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := httpSrv.Shutdown(shutdownCtx); err != nil {
				runErr = fmt.Errorf("shutdown http server: %w", err)
			} else {
				runErr = <-errCh
			}
		}
	} else {
		<-ctx.Done()
		logger.Info("agent_stopping")
	}

	if collectorDone != nil {
		<-collectorDone
	}
	if forwarderDone != nil {
		<-forwarderDone
	}
	select {
	case exe := <-restart:
		return restartAgent(exe)
	default:
		return runErr
	}
}
