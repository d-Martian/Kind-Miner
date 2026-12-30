package core

import (
	"log"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/engine"
)

// p2pool that loses its Monero node does not stop. It goes on handing xmrig
// jobs for the last block it knew of and taking the shares, so the hashrate
// looks healthy while every hash goes to a block somebody else has already
// found. A live run did that for three hours, under a tile reading
// "Connected": the node was off the network, but p2pool still had its peers,
// so the island check had nothing to say. This is the check for it.

// ConnectionFault is what cuts this machine's mining off from the network.
type ConnectionFault int

const (
	ConnectionOK ConnectionFault = iota
	// NodeSilent: p2pool hears nothing from its Monero node, but has peers.
	NodeSilent
	// NetworkDown: p2pool hears from neither its node nor any peer.
	NetworkDown
	// P2PoolStopped: p2pool itself has stopped reporting.
	P2PoolStopped
)

// The connection check's reasons, named because the GUI translates the reasons
// it recognises. The Hub ones are for a machine paired with a hub, whose own
// network is fine.
const (
	ReasonNodeSilent       = "the Monero node is not answering"
	ReasonNetworkDown      = "no network connection"
	ReasonP2PoolStopped    = "p2pool has stopped responding"
	ReasonHubNodeSilent    = "the hub's node is not answering"
	ReasonHubNetworkDown   = "the hub has no network connection"
	ReasonHubP2PoolStopped = "the hub's p2pool has stopped"
)

// reason is the fault as the user reads it, in the header, the tray and
// kind-minerd status. onHub words it for a machine paired with a hub. Short,
// because the header has one line for it.
func (f ConnectionFault) reason(onHub bool) string {
	switch f {
	case NodeSilent:
		if onHub {
			return ReasonHubNodeSilent
		}
		return ReasonNodeSilent
	case NetworkDown:
		if onHub {
			return ReasonHubNetworkDown
		}
		return ReasonNetworkDown
	case P2PoolStopped:
		if onHub {
			return ReasonHubP2PoolStopped
		}
		return ReasonP2PoolStopped
	}
	return ""
}

// connectionCheckInterval is how often the connection is judged. It matches
// how often p2pool's files are read; asking more often learns nothing.
const connectionCheckInterval = 15 * time.Second

// nodeSilentAfter is how long p2pool may hear nothing before mining is held. A
// live node announces a transaction every few seconds, but p2pool writes the
// time down once a minute and we read it up to 15 seconds later, so a healthy
// node can look 75 seconds quiet. The rest is room for a genuinely quiet spell:
// a false alarm stops a working miner, while a minute's delay costs a minute.
const nodeSilentAfter = 3 * time.Minute

// sleepGap is the time between two checks that means the machine was asleep.
const sleepGap = time.Minute

// heardStep is how far the node's last word must move to count as a new one.
// p2pool reports it in whole seconds before a file's timestamp, so the same
// moment reads a second or two apart from one report to the next.
const heardStep = 10 * time.Second

// freshReports is how many new words from the node release the hold. One is
// not enough: p2pool counts connecting as hearing, and it reconnects to a
// silent node every five minutes. A node that accepts the connection and says
// nothing would otherwise have the miner running for three minutes in five.
const freshReports = 2

// connectionWatch turns p2pool's reports into a fault, or none.
type connectionWatch struct {
	fault     ConnectionFault
	heard     time.Time // the node's last word
	fresh     int       // new words since the fault began
	lastCheck time.Time
	// awakeSince is where silence starts counting. Asleep, the machine heard
	// from nobody, and waking up must not read as hours of silence.
	awakeSince time.Time
}

// observe takes p2pool's statistics as of now and returns the fault. now must
// be a wall-clock time: Go's monotonic clock stands still through a suspend on
// Linux, which would hide exactly the gap sleepGap looks for.
func (w *connectionWatch) observe(now time.Time, st engine.P2PoolStats) ConnectionFault {
	if w.lastCheck.IsZero() || now.Sub(w.lastCheck) > sleepGap {
		w.awakeSince = now
	}
	w.lastCheck = now
	if st.NodeHeard.IsZero() {
		return w.fault // unknown is no evidence, for a fault or against one
	}
	news := st.NodeHeard.Sub(w.heard) >= heardStep
	if news {
		w.heard = st.NodeHeard
	}
	silent := func(since time.Time) bool {
		if since.Before(w.awakeSince) {
			since = w.awakeSince
		}
		return now.Sub(since) >= nodeSilentAfter
	}
	switch {
	case silent(st.NodeHeard):
		w.fresh = 0
		switch {
		case silent(st.ReportedAt):
			w.fault = P2PoolStopped
		case st.PeersKnown && st.Peers == 0:
			w.fault = NetworkDown
		default:
			w.fault = NodeSilent
		}
	case w.fault != ConnectionOK && news:
		if w.fresh++; w.fresh >= freshReports {
			w.fault, w.fresh = ConnectionOK, 0
		}
	}
	return w.fault
}

// watchConnection checks that p2pool still hears from its node, and holds or
// releases mining through the scheduler, until stop closes.
func (s *Supervisor) watchConnection(stop <-chan struct{}) {
	var w connectionWatch
	t := time.NewTicker(connectionCheckInterval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		st, ok := s.p2poolStats()
		if !ok {
			continue
		}
		s.setConnection(w.observe(time.Now().Round(0), st), false) // Round strips the monotonic clock
	}
}

// setConnection records fault and holds the miner for it, or releases the hold
// for ConnectionOK. onHub is true where the fault is the hub's, not ours.
func (s *Supervisor) setConnection(fault ConnectionFault, onHub bool) {
	s.mu.Lock()
	was := s.connection
	s.connection = fault
	s.mu.Unlock()
	if fault != was {
		if fault != ConnectionOK {
			log.Printf("warning: holding the miner: %s", fault.reason(onHub))
		} else {
			log.Printf("the connection is back; releasing the miner")
		}
	}
	s.setHold("connection", fault.reason(onHub))
}

// Connection reports what cuts mining off from the network, if anything does.
func (s *Supervisor) Connection() ConnectionFault {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connection
}

// p2poolStats is our p2pool's statistics, with NodeHeard corrected for a node
// reached through the Tor relay. p2pool there is talking to the relay, and
// only the relay knows when the node last spoke.
func (s *Supervisor) p2poolStats() (engine.P2PoolStats, bool) {
	st, ok := s.p2pool.Stats()
	s.mu.Lock()
	relay := s.relay
	s.mu.Unlock()
	if ok && relay != nil {
		st.NodeHeard = nodeHeard(st.NodeHeard, relay.LastHeard())
	}
	return st, ok
}

// nodeHeard is the earlier of p2pool's and the relay's last word from the
// node: the relay's when p2pool is only hearing from the relay, and p2pool's
// when p2pool itself has stopped. Zero, unknown, when p2pool's is.
func nodeHeard(p2pool, relay time.Time) time.Time {
	if p2pool.IsZero() || relay.IsZero() || p2pool.Before(relay) {
		return p2pool
	}
	return relay
}
