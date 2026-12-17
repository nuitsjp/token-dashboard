// Package hubupstream owns the one outbound WebSocket to a parent Hub.
package hubupstream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"token-monitor-turzx/internal/fleet"
	"token-monitor-turzx/internal/hub"
	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

type Config struct {
	Fleet             *fleet.Manager
	UpdateToken       string
	AllowRemoteUpdate bool
	AllowRemoteConfig bool
	BaseURL           string
	IngestToken       string
	ReadToken         string
	Receiver          *hub.Receiver
	HubID             string
	FirstDelay        time.Duration
	MaxDelay          time.Duration
	OnResult          func(bool)
}

type Forwarder struct {
	cfg     Config
	store   *hubstore.Store
	logger  *slog.Logger
	host    hubstore.Host
	updates <-chan hubstore.StreamUpdate
	// Only the sender changes pending. It survives reconnects until the parent
	// confirms the write. Store.Subscribe coalesces later changes by date.
	pending []hubstore.NodeSnapshot
}

func New(cfg Config, store *hubstore.Store, logger *slog.Logger) (*Forwarder, error) {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" || (cfg.IngestToken == "" && cfg.ReadToken == "") {
		return nil, errors.New("upstream credentials are required")
	}
	if cfg.IngestToken != "" && store == nil {
		return nil, errors.New("hub store is required for upload")
	}
	if (cfg.ReadToken != "") != (cfg.Receiver != nil) {
		return nil, errors.New("a read token and receiver must be configured together")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.FirstDelay <= 0 {
		cfg.FirstDelay = time.Second
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = time.Minute
	}
	return &Forwarder{cfg: cfg, store: store, logger: logger}, nil
}

func (f *Forwarder) Run(ctx context.Context) {
	if f.cfg.IngestToken != "" {
		snap, ch, stop := f.store.Subscribe()
		defer stop()
		f.host = snap.Host
		f.updates = ch
		f.pending = f.outgoing(snap.Nodes)
	}
	delay := f.cfg.FirstDelay
	for ctx.Err() == nil {
		ready := f.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if f.cfg.Receiver != nil {
			f.cfg.Receiver.Disconnected()
		}
		f.report(false)
		if ready {
			delay = f.cfg.FirstDelay
		}
		f.logger.Warn("hub_link_disconnected", "retryIn", delay.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, f.cfg.MaxDelay)
	}
}

func (f *Forwarder) report(ok bool) {
	if f.cfg.OnResult != nil && f.cfg.IngestToken != "" {
		f.cfg.OnResult(ok)
	}
}

func (f *Forwarder) session(parent context.Context) bool {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	headers := make(http.Header)
	if f.cfg.IngestToken != "" {
		headers.Set(hubwire.IngestHeader, "Bearer "+f.cfg.IngestToken)
	}
	if f.cfg.ReadToken != "" {
		headers.Set(hubwire.ReadHeader, "Bearer "+f.cfg.ReadToken)
	}
	secure := hubwire.SecureURL(f.cfg.BaseURL)
	if secure && f.cfg.UpdateToken != "" {
		headers.Set(hubwire.UpdateHeader, "Bearer "+f.cfg.UpdateToken)
	}
	// A redirect must never send credentials to another host.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	dialCtx, stop := context.WithTimeout(ctx, hubwire.Timeout)
	defer stop()
	conn, _, err := websocket.Dial(dialCtx, f.cfg.BaseURL+hubwire.Path, &websocket.DialOptions{HTTPHeader: headers, HTTPClient: client})
	if err != nil {
		return false
	}
	var wg sync.WaitGroup
	defer func() { cancel(); conn.CloseNow(); wg.Wait() }()
	conn.SetReadLimit(32 << 20)
	ready, err := hubwire.Read(dialCtx, conn)
	stop()
	var allowed hubwire.Permissions
	if err != nil || ready.Type != hubwire.Ready || json.Unmarshal(ready.Payload, &allowed) != nil {
		return false
	}
	wg.Go(func() { hubwire.KeepAlive(ctx, conn, hubwire.Heartbeat) })
	acks := make(chan hubwire.Message, 1)
	send := allowed.Send && f.cfg.IngestToken != ""
	read := allowed.Read && f.cfg.Receiver != nil
	var peer *fleet.Link
	if secure && allowed.Devices && f.cfg.Fleet != nil && (send || allowed.Manage || f.cfg.AllowRemoteUpdate || f.cfg.AllowRemoteConfig) {
		peer = f.cfg.Fleet.Connect(true, allowed.Manage && f.cfg.UpdateToken != "")
		defer peer.Close()
		wg.Go(func() { peer.Write(ctx, conn) })
	}
	if send {
		wg.Go(func() { defer cancel(); f.send(ctx, conn, acks) })
	} else {
		f.report(false)
	}
	if !read && f.cfg.Receiver != nil {
		f.cfg.Receiver.Disconnected()
	}
	for {
		m, err := hubwire.Read(ctx, conn)
		if err != nil {
			return true
		}
		switch m.Type {
		case hubwire.Result:
			if !send {
				return false
			}
			select {
			case acks <- m:
			default:
				return false
			}
		case hubwire.Snapshot, hubwire.Update:
			if !read || f.cfg.Receiver.Receive(m) != nil {
				return false
			}
		default:
			if !peer.Handle(m) {
				return false
			}
		}
	}
}

func (f *Forwarder) send(ctx context.Context, conn *websocket.Conn, acks <-chan hubwire.Message) {
	var seq uint64
	split := false
	for {
		if len(f.pending) == 0 {
			select {
			case <-ctx.Done():
				return
			case upd, ok := <-f.updates:
				if !ok {
					return
				}
				f.pending = f.outgoing(upd.Nodes)
				split = false
				continue
			}
		}
		batch := f.pending
		if split {
			batch = batch[:1]
		}
		seq++
		id := strconv.FormatUint(seq, 10)
		if hubwire.Write(ctx, conn, hubwire.Push, id, hubstore.IngestRequest{Nodes: batch}) != nil {
			return
		}
		var receipt hubwire.Receipt
		select {
		case <-ctx.Done():
			return
		case <-time.After(hubwire.Timeout):
			return
		case response := <-acks:
			if response.ID != id || json.Unmarshal(response.Payload, &receipt) != nil {
				return
			}
		}
		switch receipt.Code {
		case "accepted":
			f.report(true)
		case "invalid", "cycle":
			// A permanently rejected node must not discard healthy siblings.
			if len(batch) > 1 {
				split = true
				continue
			}
			f.logger.Warn("upstream_forward_rejected", "nodeId", batch[0].NodeID, "code", receipt.Code)
			f.report(false)
		default:
			return
		}
		f.pending = f.pending[len(batch):]
	}
}

func (f *Forwarder) outgoing(nodes []hubstore.NodeSnapshot) []hubstore.NodeSnapshot {
	out := make([]hubstore.NodeSnapshot, 0, len(nodes))
	for _, n := range nodes {
		if n.NodeID == f.host.NodeID {
			n.NodeName = f.host.NodeName
			n.DisplaySource = f.host.DisplaySource
		} else if f.cfg.HubID == "" {
			// A disabled Hub must not forward its former clients' histories.
			continue
		}
		if id := f.cfg.HubID; id != "" {
			n.Via = append(slices.Clone(n.Via), id)
			n.ViaHosts = maps.Clone(n.ViaHosts)
			if n.ViaHosts == nil {
				n.ViaHosts = make(map[string]hubstore.Host)
			}
			n.ViaHosts[id] = f.host
		}
		out = append(out, n)
	}
	return out
}
