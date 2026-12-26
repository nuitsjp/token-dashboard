// Package hubwire defines the messages exchanged over one child-initiated Hub link.
package hubwire

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/coder/websocket"
	fastjson "github.com/segmentio/encoding/json"
)

const (
	Path                 = "/api/v1/ws"
	IngestHeader         = "X-Ingest-Authorization"
	ReadHeader           = "Authorization"
	Ready                = "session.ready"
	Push                 = "usage.push"
	Result               = "usage.result"
	Snapshot             = "usage.snapshot"
	Update               = "usage.update"
	Heartbeat            = 30 * time.Second
	Timeout              = 15 * time.Second
	TransferTimeout      = 2 * time.Minute
	CompressionThreshold = 128
)

// ID correlates a request with its reply, independently of interleaved events.
type Message struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Payload json.RawMessage `json:"payload"`
}

type Permissions struct {
	Send    bool `json:"send"`
	Read    bool `json:"read"`
	Devices bool `json:"devices,omitempty"`
	Manage  bool `json:"manage,omitempty"`
}

// HubIdentity is available to authenticated senders without a usage subscription.
type HubIdentity struct {
	HubID    string `json:"hubId"`
	HubName  string `json:"hubName"`
	NodeName string `json:"nodeName"`
	Version  string `json:"version"`
}

type SessionReady struct {
	Permissions
	Hub *HubIdentity `json:"hub,omitempty"`
}

type Receipt struct {
	Code string `json:"code"`
}

func Read(ctx context.Context, c *websocket.Conn) (Message, error) {
	kind, data, err := c.Read(ctx)
	if err != nil {
		return Message{}, err
	}
	return decodeMessage(kind, data)
}

func decodeMessage(kind websocket.MessageType, data []byte) (Message, error) {
	if kind != websocket.MessageText {
		return Message{}, errors.New("invalid message")
	}
	var m Message
	// Read owns this frame, so the raw payload can reference it until dispatch
	// instead of copying the complete history into another byte slice.
	rest, err := fastjson.Parse(data, &m, fastjson.DontCopyRawMessage)
	if err != nil || len(rest) != 0 || m.Type == "" {
		return Message{}, errors.New("invalid message")
	}
	return m, nil
}

func Write(ctx context.Context, c *websocket.Conn, kind, id string, payload any) error {
	return WriteWithTimeout(ctx, c, kind, id, payload, Timeout)
}

func WriteWithTimeout(ctx context.Context, c *websocket.Conn, kind, id string, payload any, timeout time.Duration) error {
	data, err := json.Marshal(struct {
		Type    string `json:"type"`
		ID      string `json:"id,omitempty"`
		Payload any    `json:"payload"`
	}{kind, id, payload})
	if err != nil {
		return err
	}
	if timeout <= 0 {
		timeout = Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, data)
}

// KeepAlive runs alongside the single reader that handles control frames.
func KeepAlive(ctx context.Context, c *websocket.Conn, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, Timeout)
			err := c.Ping(pingCtx)
			cancel()
			if err != nil {
				c.CloseNow()
				return
			}
		}
	}
}
