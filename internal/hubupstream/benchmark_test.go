package hubupstream

import (
	"strconv"
	"testing"
	"token-monitor-turzx/internal/hubstore"
)

func BenchmarkRelay(b *testing.B) {
	f := Forwarder{cfg: Config{HubID: "local"}, host: hubstore.Host{NodeID: "host"}}
	var nodes []hubstore.NodeSnapshot
	for i := range 50 {
		nodes = append(nodes, hubstore.NodeSnapshot{NodeID: strconv.Itoa(i), Via: []string{"child"}})
	}
	for b.Loop() {
		f.outgoing(nodes)
	}
}
