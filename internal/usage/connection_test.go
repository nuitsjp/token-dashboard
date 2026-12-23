package usage

import (
	"testing"
	"time"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
)

func TestConnectionSeparatesLocalAndUpstreamPeriods(t *testing.T) {
	state := NewState()
	state.SetSource("Hub")
	state.Set(&Stats{Periods: Periods{Month: Period{TotalTokens: 500}, AllTime: Period{TotalTokens: 900}}})
	today := time.Now().Format(time.DateOnly)
	state.SetLocalSnapshot(hubstore.StreamSnapshot{HubID: "local", Nodes: []hubstore.NodeSnapshot{
		{NodeID: "pc", Days: map[string]hubstore.DailyUsage{
			today:        {Tokens: hubstore.TokenCounts{Input: 10, Reasoning: 2}},
			"2020-12-31": {Tokens: hubstore.TokenCounts{Output: 30}},
		}},
		{NodeID: "other", Days: map[string]hubstore.DailyUsage{
			today: {Tokens: hubstore.TokenCounts{Input: 5}},
		}},
	}})
	view := state.Connection()
	if *view.MonthTokens != 500 || *view.AllTimeTokens != 900 ||
		*view.LocalTodayTokens != 15 || *view.LocalMonthTokens != 15 || *view.LocalAllTimeTokens != 45 {
		t.Fatalf("incorrect period totals: %+v", view)
	}
	if pc := view.LocalDevices[0]; pc.TodayTokens != 10 || pc.MonthTokens != 10 || pc.AllTimeTokens != 40 {
		t.Fatalf("incorrect collector totals: %+v", pc)
	}
}

func TestUpstreamIdentityFollowsSessionWithLocalDisplay(t *testing.T) {
	state := NewState()
	state.SetSource("Local")
	<-state.Changed()
	hub := &hubwire.HubIdentity{HubID: "home", Version: "2.0.13"}
	state.SetUpstream(hub)
	if view := state.Connection(); view.Upstream != hub || view.ReadOK != nil || len(state.ConnectionChanged()) != 1 || len(state.Changed()) != 0 {
		t.Fatalf("unexpected local display state: %+v", view)
	}
	<-state.ConnectionChanged()
	state.SetUpstream(nil)
	if state.Connection().Upstream != nil || len(state.ConnectionChanged()) != 1 {
		t.Fatal("disconnected Hub still displayed")
	}
	state.SetUpstream(hub)
	state.InvalidateConnection()
	state.SetUpstream(hub)
	if state.Connection().Upstream != nil {
		t.Fatal("stale identity after destination change")
	}
}

func TestResetSourcePreservesOnlyLiveLinks(t *testing.T) {
	state := NewState()
	state.SetSource("Local")
	state.SetUpstream(&hubwire.HubIdentity{HubID: "home"})
	state.SendResult(true)
	state.ListenResult(true)
	state.ReadResult(true)
	state.ResetSource("Local", true, true)
	view := state.Connection()
	if view.Upstream == nil || view.SendOK == nil || view.ListenOK == nil || view.ReadOK != nil {
		t.Fatalf("lost live links or retained old display result: %+v", view)
	}
	state.ResetSource("Hub", false, true)
	view = state.Connection()
	if view.Upstream != nil || view.SendOK != nil || view.ListenOK == nil {
		t.Fatalf("old session still visible: %+v", view)
	}
}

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
