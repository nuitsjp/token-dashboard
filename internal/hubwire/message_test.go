package hubwire

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/coder/websocket"
)

func TestDecodeMessage(t *testing.T) {
	const data = "  {\"type\":\"usage.update\",\"payload\":[1,2,3]} \n"
	msg, err := decodeMessage(websocket.MessageText, []byte(data))
	if err != nil || msg.Type != Update || string(msg.Payload) != "[1,2,3]" {
		t.Fatal(msg, err)
	}
	for _, bad := range []string{data + "{}", data + "garbage", `{"payload":[]}`, `{"type":"usage.update","payload":[}`} {
		if _, err := decodeMessage(websocket.MessageText, []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := decodeMessage(websocket.MessageBinary, []byte(data)); err == nil {
		t.Fatal("accepted binary data")
	}
}

func BenchmarkSnapshotEnvelope(b *testing.B) {
	entry := []byte(`{"nodeId":"pc","days":{"2026-12-31":{"tokens":{"input":1000,"output":500},"costUsd":0.25}}}`)
	data := bytes.Join(bytes.Fields(bytes.Repeat(append(entry, ' '), 10000)), []byte(","))
	frame, err := json.Marshal(Message{Type: Snapshot, Payload: json.RawMessage("[" + string(data) + "]")})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(frame)))
	for b.Loop() {
		if _, err := decodeMessage(websocket.MessageText, frame); err != nil {
			b.Fatal(err)
		}
	}
}
