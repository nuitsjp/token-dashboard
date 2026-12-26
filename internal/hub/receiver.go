// Package hub merges the usage messages from a subscribed Hub into the desktop display.
package hub

import (
	"errors"
	"reflect"
	"time"

	"github.com/segmentio/encoding/json"

	"token-monitor-turzx/internal/hubstore"
	"token-monitor-turzx/internal/hubwire"
	"token-monitor-turzx/internal/usage"
)

type Receiver struct {
	state     *usage.State
	now       func() time.Time
	hubID     string
	host      hubstore.Host
	nodes     map[string]hubstore.NodeSnapshot
	lastStats *usage.Stats
	days      usage.DayUpdates
}

func New(state *usage.State) *Receiver { return &Receiver{state: state, now: time.Now} }
func (r *Receiver) Disconnected() {
	r.state.ReadResult(false)
	r.nodes = nil
	r.lastStats = nil
	r.days = usage.DayUpdates{}
}

func (r *Receiver) Receive(m hubwire.Message) error {
	var limits hubstore.Limits
	var unchanged *usage.Stats
	var changedDate string
	var rebuild bool
	switch m.Type {
	case hubwire.Snapshot:
		var msg hubstore.StreamSnapshot
		if json.Unmarshal(m.Payload, &msg) != nil || msg.HubID == "" {
			return errors.New("invalid snapshot")
		}
		r.hubID, r.host = msg.HubID, msg.Host
		r.nodes = make(map[string]hubstore.NodeSnapshot, len(msg.Nodes))
		for _, n := range msg.Nodes {
			r.nodes[n.NodeID] = n
		}
		limits = msg.Limits
	case hubwire.Update:
		// Most updates carry a single node. Avoid the decoder allocating a ten-node array.
		msg := hubstore.StreamUpdate{Nodes: make([]hubstore.NodeSnapshot, 0, 1)}
		if r.nodes == nil || json.Unmarshal(m.Payload, &msg) != nil || msg.HubID != r.hubID {
			return errors.New("invalid update")
		}
		unchanged = r.lastStats
		for _, delta := range msg.Nodes {
			cur, exists := r.nodes[delta.NodeID]
			if !exists {
				unchanged = nil
				rebuild = true
				if delta.Days == nil {
					delta.Days = make(map[string]hubstore.DailyUsage)
				}
				r.nodes[delta.NodeID] = delta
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
			cur.Version = delta.Version
			cur.DisplaySource = delta.DisplaySource
			cur.UpdatedAt = delta.UpdatedAt
			cur.LastSeenAt = delta.LastSeenAt
			for d, u := range delta.Days {
				if prev, ok := cur.Days[d]; ok && prev.Equal(u) {
					continue
				}
				if changedDate != "" && changedDate != d {
					rebuild = true
				}
				changedDate = d
				unchanged = nil
				if cur.Days == nil {
					cur.Days = make(map[string]hubstore.DailyUsage)
				}
				cur.Days[d] = u
			}
			if delta.Limits != nil {
				cur.Limits = delta.Limits
				cur.LimitsUpdatedAt = delta.LimitsUpdatedAt
			}
			if delta.BurnRate != nil {
				cur.BurnRate = delta.BurnRate
			}
			r.nodes[delta.NodeID] = cur
		}
		limits = msg.Limits
	default:
		return errors.New("unexpected usage message")
	}
	if rebuild {
		changedDate = ""
	}
	nodes := make([]hubstore.NodeSnapshot, 0, len(r.nodes))
	for _, n := range r.nodes {
		nodes = append(nodes, n)
	}
	stats := r.days.Build(hubstore.StreamSnapshot{HubID: r.hubID, Host: r.host, Nodes: nodes, Limits: limits}, r.now(), changedDate, unchanged)
	if unchanged == nil || !sameDisplayStats(r.lastStats, stats) {
		r.state.Set(stats)
		r.state.ReadResult(true)
		r.lastStats = stats
	}
	return nil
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
