package usage

import "testing"

func TestConnectionResultsNotifyOnlyTransitions(t *testing.T) {
	state := NewState()
	state.SetSource("Hub")
	<-state.Changed()
	for name, report := range map[string]func(bool){
		"read": state.ReadResult, "send": state.SendResult,
		"collect": state.CollectResult, "listen": state.ListenResult,
	} {
		report(true)
		if len(state.ConnectionChanged()) != 1 {
			t.Fatalf("%s: first result not signaled", name)
		}
		<-state.ConnectionChanged()
		report(true)
		if len(state.ConnectionChanged()) != 0 {
			t.Fatalf("%s: repeated success signaled", name)
		}
		report(false)
		report(true)
		if len(state.ConnectionChanged()) != 1 {
			t.Fatalf("%s: changes not coalesced", name)
		}
		<-state.ConnectionChanged()
	}
	if len(state.Changed()) != 0 {
		t.Fatal("connection-only result triggered display redraw")
	}

	old := state.Connection()
	state.SendResult(false)
	if !*old.SendOK || *state.Connection().SendOK {
		t.Fatal("published status mutated")
	}
	<-state.ConnectionChanged()
	state.InvalidateConnection()
	state.SendResult(true)
	if view := state.Connection(); view.SendOK != nil || len(state.ConnectionChanged()) != 0 {
		t.Fatal("late result from previous destination")
	}
}

func TestConnectionPreservesRouteAndClearsPreviousUsage(t *testing.T) {
	state := NewState()
	state.SetSource("Hub")
	state.Set(&Stats{Periods: Periods{Today: Period{TotalTokens: 123}},
		Details: &Details{HubID: "home", Nodes: []NodeSummary{
			{NodeID: "pc", NodeName: "Office", Via: []string{"sub"}, Status: "online", TodayTokens: 123, MonthTokens: 999},
		}},
	})
	view := state.Connection()
	if view.HubID != "home" || view.TodayTokens == nil || *view.TodayTokens != 123 || len(view.Devices) != 1 {
		t.Fatalf("incorrect summary: %+v", view)
	}
	n := view.Devices[0]
	if n.NodeID != "pc" || n.NodeName != "Office" || len(n.Via) != 1 || n.Via[0] != "sub" || n.TodayTokens != 123 || n.Status != "online" {
		t.Fatalf("incorrect route: %+v", n)
	}
	state.InvalidateConnection()
	if current := state.Connection(); current.TodayTokens != nil || len(current.Devices) > 0 || current.HubID != "" {
		t.Fatal("previous data still visible")
	}
	state.SetSource("Local")
	if current := state.Connection(); current.Source != "Local" || current.TodayTokens != nil {
		t.Fatal("incorrect initial Local state")
	}
}
