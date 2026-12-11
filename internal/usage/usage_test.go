package usage

import (
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
)

func TestHubActivityAgesWithoutUpdates(t *testing.T) {
	now := time.Now()
	state := NewState()
	start := BuildStatsFromHub("office", []hubstore.NodeSnapshot{
		{NodeID: "pc", LastSeenAt: now, BurnRate: &hubstore.BurnRate{TokensPerMin: 100}},
	}, hubstore.Limits{}, now)
	state.Set(start)
	changes, unsubscribe := state.Subscribe()
	defer unsubscribe()
	state.RefreshActivity(now.Add(5 * time.Minute))
	if len(changes) != 0 {
		t.Fatal("unchanged status triggered a redraw")
	}
	state.RefreshActivity(now.Add(6 * time.Minute))
	d := state.Latest().Details
	if len(changes) != 1 || d.Nodes[0].Status != "stale" || d.OnlineNodes != 0 || d.BurnRate != nil {
		t.Fatalf("stale node still contributes to activity: %+v", d)
	}
	state.RefreshActivity(now.Add(31 * time.Minute))
	if state.Latest().Details.Nodes[0].Status != "offline" || start.Details.Nodes[0].Status != "online" {
		t.Fatal("expected an offline node without mutating the original snapshot")
	}
}
