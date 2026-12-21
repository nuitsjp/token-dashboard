// Package hubserver serves the Token Dashboard Hub and its health check.
package hubserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

type Config struct {
	Fleet             *fleet.Manager
	UpdateToken       string
	IngestToken       string
	ReadToken         string
	HeartbeatInterval time.Duration
	MaxBodyBytes      int64
}

type Server struct {
	cfg    Config
	store  *hubstore.Store
	logger *slog.Logger
	mux    *http.ServeMux
}

func New(cfg Config, store *hubstore.Store, logger *slog.Logger) (*Server, error) {
	if store == nil {
		return nil, errors.New("hub store is required")
	}
	if cfg.IngestToken == "" || cfg.ReadToken == "" {
		return nil, errors.New("ingestToken and readToken are required")
	}
	if cfg.UpdateToken != "" && (cfg.UpdateToken == cfg.IngestToken || cfg.UpdateToken == cfg.ReadToken) {
		return nil, errors.New("the update token must be separate from usage tokens")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = hubwire.Heartbeat
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 16 << 20
	}
	s := &Server{cfg: cfg, store: store, logger: logger, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "hubId": store.HubID()})
	})
	s.mux.HandleFunc("GET "+hubwire.Path, s.connect)
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.mux }

func authorizeBearer(header, expected string) bool {
	provided, ok := strings.CutPrefix(header, "Bearer ")
	return ok && expected != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	permissions := hubwire.Permissions{
		Send: authorizeBearer(r.Header.Get(hubwire.IngestHeader), s.cfg.IngestToken),
		Read: authorizeBearer(r.Header.Get(hubwire.ReadHeader), s.cfg.ReadToken),
	}
	if !permissions.Send && !permissions.Read {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	permissions.Devices = s.cfg.Fleet != nil && (r.TLS != nil || net.ParseIP(host).IsLoopback())
	permissions.Manage = permissions.Devices && authorizeBearer(r.Header.Get(hubwire.UpdateHeader), s.cfg.UpdateToken)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode:      websocket.CompressionContextTakeover,
		CompressionThreshold: hubwire.CompressionThreshold,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(s.cfg.MaxBodyBytes)
	var wg sync.WaitGroup
	defer func() { cancel(); conn.CloseNow(); wg.Wait() }()
	identity := s.store.Host()
	ready := hubwire.SessionReady{Permissions: permissions, Hub: &hubwire.HubIdentity{
		HubID: s.store.HubID(), HubName: identity.HubName, NodeName: identity.NodeName, Version: identity.Version,
	}}
	if err := hubwire.Write(ctx, conn, hubwire.Ready, "", ready); err != nil {
		return
	}
	wg.Go(func() { hubwire.KeepAlive(ctx, conn, s.cfg.HeartbeatInterval) })
	var peer *fleet.Link
	if permissions.Devices {
		peer = s.cfg.Fleet.Connect(false, permissions.Manage)
		defer peer.Close()
		wg.Go(func() { peer.Write(ctx, conn) })
	}
	if permissions.Read {
		snap, updates, stop := s.store.Subscribe()
		defer stop()
		// Stream the initial full snapshot asynchronously so large histories on slow
		// links do not block reading usage.push or fleet messages from the client.
		wg.Go(func() {
			if hubwire.WriteWithTimeout(ctx, conn, hubwire.Snapshot, "", snap, hubwire.TransferTimeout) != nil {
				cancel()
				return
			}
			for {
				select {
				case <-ctx.Done():
					return
				case upd, ok := <-updates:
					if !ok {
						return
					}
					if hubwire.WriteWithTimeout(ctx, conn, hubwire.Update, "", upd, hubwire.TransferTimeout) != nil {
						cancel()
						return
					}
				}
			}
		})
	}
	for {
		m, err := hubwire.Read(ctx, conn)
		if err != nil {
			return
		}
		switch m.Type {
		case hubwire.Push:
			code := "unauthorized"
			if permissions.Send {
				code = s.ingest(m)
			}
			if hubwire.Write(ctx, conn, hubwire.Result, m.ID, hubwire.Receipt{Code: code}) != nil {
				return
			}
		default:
			if peer.Handle(m) {
				continue
			}
			_ = conn.Close(websocket.StatusPolicyViolation, "unsupported message")
			return
		}
	}
}

func (s *Server) ingest(m hubwire.Message) string {
	var req hubstore.IngestRequest
	if m.ID == "" || json.Unmarshal(m.Payload, &req) != nil {
		return "invalid"
	}
	_, err := s.store.Ingest(req)
	switch {
	case err == nil:
		return "accepted"
	case errors.Is(err, hubstore.ErrCycleDetected):
		return "cycle"
	case errors.Is(err, hubstore.ErrInvalidInput):
		return "invalid"
	default:
		s.logger.Error("hub_ingest_failed", "cause", err)
		return "storage"
	}
}
