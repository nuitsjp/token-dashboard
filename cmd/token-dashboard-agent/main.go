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
	"strings"
	"sync"
	"syscall"
	"time"

	"token-monitor-turzx/internal/agentconfig"
	"token-monitor-turzx/internal/collector"
	"token-monitor-turzx/internal/fault"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubinvite"
	"token-monitor-turzx/internal/hubserver"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubupstream"
)

var buildVersion = "1.0.0-dev"

type collectorRunner struct {
	mu     sync.Mutex
	store  *hubstore.Store
	logger *slog.Logger
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *collectorRunner) start(parent context.Context, cfg agentconfig.Config) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopLocked()
	if !cfg.Collector.Enabled {
		return nil
	}
	col, err := collector.New(collector.Config{
		NodeID:         cfg.NodeID,
		NodeName:       cfg.NodeName,
		DataDir:        cfg.DataDir,
		TokscalePath:   cfg.Collector.TokscalePath,
		CollectLimits:  cfg.Collector.ShouldCollectLimits(),
		PollInterval:   time.Duration(cfg.Collector.PollSeconds) * time.Second,
		LimitsInterval: time.Duration(cfg.Collector.LimitsSeconds) * time.Second,
	}, func(snap hubstore.NodeSnapshot) error {
		_, ingestErr := r.store.Ingest(hubstore.IngestRequest{Nodes: []hubstore.NodeSnapshot{snap}})
		return ingestErr
	}, r.logger)
	if err != nil {
		return err
	}
	childCtx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	r.cancel = cancel
	r.done = done
	go func() {
		defer close(done)
		col.Run(childCtx)
	}()
	return nil
}

func (r *collectorRunner) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopLocked()
}

func (r *collectorRunner) stopLocked() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	if r.done != nil {
		<-r.done
		r.done = nil
	}
}

func agentRemoteConfigView(cfg agentconfig.Config) fleet.RemoteConfigView {
	v := fleet.RemoteConfigView{
		HubIngestTokenSet: cfg.Hub.IngestToken != "", HubReadTokenSet: cfg.Hub.ReadToken != "",
		HubIngestTokenEnv: os.Getenv(agentconfig.EnvIngestToken) != "", HubReadTokenEnv: os.Getenv(agentconfig.EnvReadToken) != "",
		UpstreamEnabled: cfg.Upstream.Enabled, UpstreamURL: cfg.Upstream.URL, UpstreamTokenSet: cfg.Upstream.IngestToken != "",
		UpstreamTokenEnv: os.Getenv(agentconfig.EnvUpstreamIngestToken) != "",
		Kind:             "agent",
		NodeID:           cfg.NodeID,
		HubID:            cfg.HubID,
		NodeName:         cfg.NodeName,
		CollectorEnabled: cfg.Collector.Enabled,
		CollectLimits:    cfg.Collector.ShouldCollectLimits(),
		HubEnabled:       cfg.Hub.Enabled,
		HubName:          cfg.HubName(),
		HubListen:        cfg.Hub.Listen,
	}
	if cfg.Hub.Enabled {
		v.CanInviteRead = v.HubReadTokenSet
		v.InviteAddresses = hubinvite.Addresses(cfg.Hub.Listen)
	}
	return v
}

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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	restart := make(chan string, 1)
	err = runRoles(ctx, *configPath, cfg, logger, agentUpdater(cfg.DataDir, logger, stop, restart))
	select {
	case exe := <-restart:
		return restartAgent(exe)
	default:
		return err
	}
}

// Check a new port before replacing the file or stopping the live Hub.
// A change of binding on the same port can overlap our own listener.
func checkListener(current agentconfig.HubConfig, req fleet.RemoteConfigSave) error {
	if !req.HubEnabled {
		return nil
	}
	addr := strings.TrimSpace(req.HubListen)
	if addr == "" {
		addr = current.Listen
	}
	if addr == "" {
		addr = agentconfig.DefaultListen
	}
	if current.Enabled && current.Listen == addr {
		return nil
	}
	_, oldPort, _ := net.SplitHostPort(current.Listen)
	_, newPort, err := net.SplitHostPort(addr)
	if err != nil || current.Enabled && oldPort == newPort {
		return nil // Syntax is validated by UpdateRemote.
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fault.Validation(map[string]string{"hubListen": "The Hub cannot listen on this address."})
	}
	return ln.Close()
}

func runRoles(ctx context.Context, path string, cfg agentconfig.Config, logger *slog.Logger, install func(context.Context, string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	activeHub := func(c agentconfig.Config) string {
		if c.Hub.Enabled {
			return c.HubID
		}
		return ""
	}
	store, err := hubstore.Open(cfg.DataDir, activeHub(cfg))
	if err != nil {
		return err
	}
	defer func() { _ = store.Flush() }()
	col := &collectorRunner{store: store, logger: logger}
	defer col.stop()
	var mu sync.Mutex
	current := cfg
	snapshot := func() agentconfig.Config {
		mu.Lock()
		defer mu.Unlock()
		return current
	}
	changes := make(chan agentconfig.Config, 1)
	manager := fleet.New(ctx, fleet.Config{
		NodeID: cfg.NodeID, HubID: activeHub(cfg), Name: cfg.NodeName, Version: buildVersion, Dir: cfg.DataDir, Agent: true, Parent: cfg.Upstream.Enabled,
		Store: store, Logger: logger, Install: install,
		GetConfig: func() (fleet.RemoteConfigView, error) { return agentRemoteConfigView(snapshot()), nil },
		Invite: func(address string, display bool) (string, error) {
			c := snapshot()
			if !c.Hub.Enabled {
				return "", fault.New("HUB_UNAVAILABLE", "Hub is disabled.")
			}
			return hubinvite.Invite(c.Hub.Listen, address, c.Hub.IngestToken, c.Hub.ReadToken, display)
		},
		SetConfig: func(req fleet.RemoteConfigSave) (fleet.RemoteConfigView, func(), error) {
			// Serialize commits through acknowledgement so an earlier reply can never roll back a later one.
			mu.Lock()
			if ctx.Err() != nil {
				mu.Unlock()
				return fleet.RemoteConfigView{}, nil, ctx.Err()
			}
			if err := checkListener(current.Hub, req); err != nil {
				mu.Unlock()
				return fleet.RemoteConfigView{}, nil, err
			}
			next, err := agentconfig.UpdateRemote(path, req)
			if err != nil {
				mu.Unlock()
				return fleet.RemoteConfigView{}, nil, err
			}
			current = next
			return agentRemoteConfigView(next), func() {
				defer mu.Unlock()
				select {
				case changes <- next:
				case <-ctx.Done():
				}
			}, nil
		},
	})
	var stopForward, stopServer context.CancelFunc
	var forward sync.WaitGroup
	var server *http.Server
	var served chan error
	closeServer := func() {
		if server != nil {
			stopServer()
			_ = server.Close()
			<-served
			server = nil
			served = nil
		}
	}
	closeForward := func() {
		if stopForward != nil {
			stopForward()
			forward.Wait()
			stopForward = nil
		}
	}
	defer closeServer()
	defer closeForward()
	startServer := func(cfg agentconfig.Config) error {
		srv, err := hubserver.New(hubserver.Config{Fleet: manager, IngestToken: cfg.Hub.IngestToken, ReadToken: cfg.Hub.ReadToken}, store, logger)
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", cfg.Hub.Listen)
		if err != nil {
			return fmt.Errorf("listen %s: %w", cfg.Hub.Listen, err)
		}
		serverCtx, stop := context.WithCancel(ctx)
		stopServer = stop
		server = &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return serverCtx }}
		served = make(chan error, 1)
		logger.Info("hub_listening", "addr", ln.Addr().String(), "hubId", cfg.HubID)
		go func(s *http.Server, result chan<- error) { result <- s.Serve(ln) }(server, served)
		return nil
	}
	initial := true
	var prev agentconfig.Config
	for {
		hubID := activeHub(cfg)
		if cfg.Upstream != prev.Upstream || hubID != activeHub(prev) {
			closeForward()
		}
		if cfg.Hub.Enabled != prev.Hub.Enabled || cfg.Hub.Listen != prev.Hub.Listen || cfg.Hub.IngestToken != prev.Hub.IngestToken || cfg.Hub.ReadToken != prev.Hub.ReadToken {
			closeServer()
		}
		store.SetHubID(hubID)
		store.SetHost(hubstore.Host{Version: buildVersion, NodeID: cfg.NodeID, NodeName: cfg.NodeName, HubName: cfg.HubName(), CollectorEnabled: cfg.Collector.Enabled})
		manager.UpdateSelf(cfg.NodeID, hubID, cfg.NodeName, cfg.Upstream.Enabled, fleet.DeviceRoute{Collector: cfg.Collector.Enabled, Upload: cfg.Upstream.Enabled}, store)
		if cfg.Collector.Enabled && col.cancel == nil || cfg.Collector.Enabled != prev.Collector.Enabled || cfg.Collector.ShouldCollectLimits() != prev.Collector.ShouldCollectLimits() || cfg.NodeName != prev.NodeName {
			if err := col.start(ctx, cfg); err != nil {
				if initial {
					return err
				}
				logger.Error("collector_start_failed", "cause", err)
			}
		}
		if cfg.Hub.Enabled && server == nil {
			if err := startServer(cfg); err != nil {
				if initial {
					return err
				}
				logger.Error("hub_start_failed", "cause", err)
			}
		}
		if cfg.Upstream.Enabled && stopForward == nil {
			fwd, err := hubupstream.New(hubupstream.Config{BaseURL: cfg.Upstream.URL, Fleet: manager, IngestToken: cfg.Upstream.IngestToken, HubID: hubID}, store, logger)
			if err != nil {
				if initial {
					return err
				}
				logger.Error("upstream_start_failed", "cause", err)
			} else {
				parentCtx, stop := context.WithCancel(ctx)
				stopForward = stop
				forward.Go(func() { fwd.Run(parentCtx) })
			}
		}
		prev = cfg
		initial = false
		select {
		case <-ctx.Done():
			logger.Info("agent_stopping")
			return nil
		case err := <-served:
			stopServer()
			server, served = nil, nil
			logger.Error("hub_serve_failed", "cause", err)
			select {
			case <-ctx.Done():
				return nil
			case cfg = <-changes:
			}
		case cfg = <-changes:
		}
	}
}
