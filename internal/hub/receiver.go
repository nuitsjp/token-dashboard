// Package hub receives the latest statistics from a Token Dashboard Hub over SSE (/api/v1/stream).
package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/usage"
)

const (
	firstDelay = time.Second
	maxDelay   = 60 * time.Second
	// The Hub sends a heartbeat every 30 seconds; silence beyond this means the stream stalled.
	idleTimeout = 90 * time.Second
)

// Receiver keeps one stream open to a Token Dashboard Hub and publishes aggregated usage into state.
type Receiver struct {
	connection func() (url, token string, err error)
	state      *usage.State
	logger     *slog.Logger
	client     *http.Client
	restart    chan struct{}
	now        func() time.Time
}

func New(connection func() (string, string, error), state *usage.State, logger *slog.Logger) *Receiver {
	return &Receiver{
		connection: connection,
		state:      state,
		logger:     logger,
		client:     &http.Client{},
		restart:    make(chan struct{}, 1),
		now:        time.Now,
	}
}

// Restart reconnects with the current connection settings, e.g. after they were saved.
func (r *Receiver) Restart() {
	select {
	case r.restart <- struct{}{}:
	default:
	}
}

// Run receives until ctx ends. After a failure it waits from 1 second, doubling up to 60 seconds.
func (r *Receiver) Run(ctx context.Context) {
	delay := firstDelay
	for {
		received, err := r.receive(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			r.state.ReadResult(false)
		}
		if received {
			delay = firstDelay
		}
		var wait time.Duration
		switch {
		case err == nil: // restarted on request
		case errors.Is(err, errNotConfigured):
			wait = -1 // until the settings are saved
		default:
			r.logger.Warn("hub_receive_failed", "cause", err, "retryIn", delay.String())
			wait, delay = delay, min(delay*2, maxDelay)
		}
		if !r.sleep(ctx, wait) {
			return
		}
	}
}

// sleep waits for wait (forever when negative) or a restart request. It is false once ctx ends.
func (r *Receiver) sleep(ctx context.Context, wait time.Duration) bool {
	var timer <-chan time.Time
	if wait >= 0 {
		timer = time.After(wait)
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.restart:
	case <-timer:
	}
	return true
}

var errNotConfigured = errors.New("hub connection is not configured")

// receive reads one stream until it fails, stalls or a restart is requested (nil error).
// received reports whether a snapshot or update arrived. Errors never contain the URL or token.
func (r *Receiver) receive(ctx context.Context) (received bool, err error) {
	base, token, err := r.connection()
	if err != nil {
		return false, fmt.Errorf("settings: %w", err)
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || token == "" {
		return false, errNotConfigured
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/stream", nil)
	if err != nil {
		return false, errors.New("invalid hub URL")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")
	idle := time.AfterFunc(idleTimeout, func() { cancel(errStalled) })
	defer idle.Stop()
	go func() {
		select {
		case <-r.restart:
			cancel(errRestart)
		case <-ctx.Done():
		}
	}()
	resp, err := r.client.Do(req)
	if err != nil {
		return false, streamError(ctx, "connect failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 32*1024), 32*1024*1024)

	var event string
	var data bytes.Buffer
	var lastStats *usage.Stats
	var hubID string
	var host hubstore.Host
	nodes := make(map[string]hubstore.NodeSnapshot)
	var mergedLimits hubstore.Limits

	publish := func(force bool) {
		nodeList := make([]hubstore.NodeSnapshot, 0, len(nodes))
		for _, n := range nodes {
			nodeList = append(nodeList, n)
		}
		stats := usage.BuildStatsFromSnapshot(hubstore.StreamSnapshot{HubID: hubID, Host: host, Nodes: nodeList, Limits: mergedLimits}, r.now())
		if force || lastStats == nil || !sameDisplayStats(lastStats, stats) {
			r.state.Set(stats)
			r.state.ReadResult(true)
			lastStats = stats
		}
	}

	for scanner.Scan() {
		idle.Reset(idleTimeout)
		line := scanner.Text()
		switch {
		case line == "":
			switch event {
			case "snapshot":
				var msg hubstore.StreamSnapshot
				if err := json.Unmarshal(data.Bytes(), &msg); err != nil {
					return received, errors.New("invalid snapshot event")
				}
				hubID = msg.HubID
				host = msg.Host
				nodes = make(map[string]hubstore.NodeSnapshot, len(msg.Nodes))
				for _, n := range msg.Nodes {
					if n.Days == nil {
						n.Days = make(map[string]hubstore.DailyUsage)
					}
					nodes[n.NodeID] = n
				}
				mergedLimits = msg.Limits
				publish(true)
				received = true
			case "update":
				var msg hubstore.StreamUpdate
				if err := json.Unmarshal(data.Bytes(), &msg); err != nil {
					return received, errors.New("invalid update event")
				}
				if msg.HubID != "" {
					hubID = msg.HubID
				}
				for _, delta := range msg.Nodes {
					cur, exists := nodes[delta.NodeID]
					if !exists {
						if delta.Days == nil {
							delta.Days = make(map[string]hubstore.DailyUsage)
						}
						nodes[delta.NodeID] = delta
						continue
					}
					if delta.NodeName != "" {
						cur.NodeName = delta.NodeName
					}
					if delta.Timezone != "" {
						cur.Timezone = delta.Timezone
					}
					cur.Via = delta.Via
					cur.ViaHosts = delta.ViaHosts
					cur.DisplaySource = delta.DisplaySource
					cur.UpdatedAt = delta.UpdatedAt
					cur.LastSeenAt = delta.LastSeenAt
					if cur.Days == nil {
						cur.Days = make(map[string]hubstore.DailyUsage)
					}
					for d, u := range delta.Days {
						cur.Days[d] = u
					}
					if delta.Limits != nil {
						cur.Limits = delta.Limits
						cur.LimitsUpdatedAt = delta.LimitsUpdatedAt
					}
					if delta.BurnRate != nil {
						cur.BurnRate = delta.BurnRate
					}
					nodes[delta.NodeID] = cur
				}
				mergedLimits = msg.Limits
				publish(false)
				received = true
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	return received, streamError(ctx, "stream ended")
}

func sameDisplayStats(a, b *usage.Stats) bool {
	if a == nil || b == nil {
		return false
	}
	if !reflect.DeepEqual(a.Periods, b.Periods) || !reflect.DeepEqual(a.Limits, b.Limits) {
		return false
	}
	if (a.Details == nil) != (b.Details == nil) {
		return false
	}
	if a.Details == nil {
		return true
	}
	// Compare rich details ignoring only GeneratedAt timestamps.
	da, db := *a.Details, *b.Details
	da.GeneratedAt, db.GeneratedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(da, db)
}

var (
	errRestart = errors.New("restart requested")
	errStalled = errors.New("stream stalled")
)

// streamError says why the stream ended without the request URL, which net/http errors include.
// A requested restart is not an error.
func streamError(ctx context.Context, fallback string) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errRestart):
		return nil
	case errors.Is(cause, errStalled):
		return cause
	default:
		return errors.New(fallback)
	}
}
