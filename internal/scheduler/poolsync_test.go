package scheduler

import (
	"testing"

	"github.com/d-Martian/Kind-Miner/internal/kindness"
)

func TestDecideStopsWhileP2PoolSyncs(t *testing.T) {
	full := policy{preset: kindness.Get(kindness.Full)}
	held := full
	held.hold = "p2pool has no peers"
	onBattery := full
	onBattery.pauseOnBattery = true

	tests := []struct {
		name       string
		p          policy
		c          conditions
		override   Override
		wantReason string
	}{
		{
			name:       "a syncing p2pool stops mining and says why",
			p:          full,
			c:          conditions{poolSyncing: true},
			wantReason: ReasonP2PoolSyncing,
		},
		{
			name:       "the user's own pause still reads as theirs",
			p:          full,
			c:          conditions{poolSyncing: true},
			override:   OverridePause,
			wantReason: "manual pause",
		},
		{
			name:       "a hold is named first, because the user may have to act on it",
			p:          held,
			c:          conditions{poolSyncing: true},
			wantReason: "p2pool has no peers",
		},
		{
			name:       "named over the battery, because it is why a fresh start shows no hashrate",
			p:          onBattery,
			c:          conditions{poolSyncing: true, onBattery: true},
			wantReason: ReasonP2PoolSyncing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, reason, hard := decide(tt.p, tt.c, tt.override)
			if target != 0 || !hard || reason != tt.wantReason {
				t.Errorf("decide = %v, %q, hard %v; want a hard stop for %q", target, reason, hard, tt.wantReason)
			}
		})
	}
}

// poolSync is a SyncSource with a fixed answer.
type poolSync struct{ synced, known bool }

func (p poolSync) Synced() (bool, bool) { return p.synced, p.known }

func TestObserveReadsThePoolSync(t *testing.T) {
	tests := []struct {
		name        string
		src         SyncSource
		wantSyncing bool
	}{
		{name: "no p2pool of ours, as in hub mode"},
		{name: "a p2pool still catching up", src: poolSync{synced: false, known: true}, wantSyncing: true},
		{name: "a p2pool that has caught up", src: poolSync{synced: true, known: true}},
		{name: "a p2pool that cannot say is not syncing", src: poolSync{synced: false, known: false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestScheduler(0, OverrideNone, nil)
			if tt.src != nil {
				s.WatchPoolSync(tt.src)
			}
			c := s.observe(policy{preset: s.preset}, OverrideNone)
			if c.poolSyncing != tt.wantSyncing {
				t.Errorf("poolSyncing = %v, want %v", c.poolSyncing, tt.wantSyncing)
			}
		})
	}
}
