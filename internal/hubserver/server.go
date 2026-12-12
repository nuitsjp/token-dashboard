// Package hubserver serves the Token Dashboard Hub HTTP and SSE endpoints.
package hubserver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

const (
	defaultHeartbeatInterval = 30 * time.Second
	defaultMaxBodyBytes      = 16 * 1024 * 1024
)

// Config configures the Hub HTTP server behavior and authentication tokens.
type Config struct {
	IngestToken       string
	ReadToken         string
	HeartbeatInterval time.Duration
	MaxBodyBytes      int64
}

// Server exposes /healthz, /api/v1/ingest, and /api/v1/stream backed by a hubstore.Store.
type Server struct {
	store             *hubstore.Store
	ingestToken       string
	readToken         string
	heartbeatInterval time.Duration
	maxBodyBytes      int64
	logger            *slog.Logger
	mux               *http.ServeMux
}

// New constructs a Hub HTTP server. Both ingestToken and readToken are required.
func New(cfg Config, store *hubstore.Store, logger *slog.Logger) (*Server, error) {
	if store == nil {
		return nil, errors.New("hub store is required")
	}
	if cfg.IngestToken == "" || cfg.ReadToken == "" {
		return nil, errors.New("ingestToken and readToken are required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	hb := cfg.HeartbeatInterval
	if hb <= 0 {
		hb = defaultHeartbeatInterval
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	s := &Server{
		store:             store,
		ingestToken:       cfg.IngestToken,
		readToken:         cfg.ReadToken,
		heartbeatInterval: hb,
		maxBodyBytes:      maxBody,
		logger:            logger,
		mux:               http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("POST /api/v1/ingest", s.handleIngest)
	s.mux.HandleFunc("GET /api/v1/stream", s.handleStream)
	return s, nil
}

// Handler returns the http.Handler for the Hub endpoints.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"hubId":  s.store.HubID(),
	})
}

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	if !authorizeBearer(r.Header.Get("Authorization"), s.ingestToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	body := http.MaxBytesReader(w, r.Body, s.maxBodyBytes)
	defer body.Close()

	var req hubstore.IngestRequest
	dec := json.NewDecoder(body)
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}
	// Reject trailing garbage after the first JSON value.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
		return
	}

	upd, err := s.store.Ingest(req)
	if err != nil {
		switch {
		case errors.Is(err, hubstore.ErrInvalidInput):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, hubstore.ErrCycleDetected):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			s.logger.Error("hub_ingest_failed", "cause", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "storage error"})
		}
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"accepted": len(upd.Nodes),
	})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	if !authorizeBearer(r.Header.Get("Authorization"), s.readToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}

	snap, ch, unsubscribe := s.store.Subscribe()
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if err := writeSSEEvent(w, "snapshot", snap); err != nil {
		return
	}
	flusher.Flush()

	ticker := time.NewTicker(s.heartbeatInterval)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case upd, open := <-ch:
			if !open {
				return
			}
			if err := writeSSEEvent(w, "update", upd); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": hb\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func authorizeBearer(header, expected string) bool {
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	provided := strings.TrimPrefix(header, "Bearer ")
	if len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func writeSSEEvent(w io.Writer, event string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw)
	return err
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
