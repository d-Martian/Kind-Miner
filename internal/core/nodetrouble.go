package core

import (
	"fmt"

	"github.com/d-Martian/Kind-Miner/internal/engine"
)

// StartupNote says what p2pool is waiting on while it starts, for the
// progress screen: "" until p2pool has complained about its node, and once it
// is ready.
//
// The progress screen used to say "Starting p2pool…" for three minutes and
// then fail with "check node connectivity", while p2pool's log had named the
// cause in its first four seconds: the node took 862 ms to answer.
func (s *Supervisor) StartupNote() string {
	s.mu.Lock()
	p, addr := s.p2pool, s.nodeAddr
	s.mu.Unlock()
	if p == nil || p.Ready() {
		return ""
	}
	return startupNote(addr, p.NodeTrouble())
}

// startupNote is StartupNote's text for trouble with the node at addr.
func startupNote(addr string, t engine.NodeTrouble) string {
	if t.At.IsZero() {
		return ""
	}
	return "Still waiting: " + describeNodeTrouble(addr, t) + ". P2Pool keeps trying."
}

// describeNodeTrouble says what p2pool found wrong with the node at addr, in
// the words of a sentence that continues after a colon. p2pool warns about a
// ping from 100 ms, so that is the figure given as normal.
func describeNodeTrouble(addr string, t engine.NodeTrouble) string {
	slow := t.PingMS > 0
	ping := fmt.Sprintf("%.0f ms; under 100 ms is normal", t.PingMS)
	switch {
	case slow && t.Failing:
		return fmt.Sprintf("the node at %s answers slowly (%s), and P2Pool's requests to it keep failing", addr, ping)
	case slow:
		return fmt.Sprintf("the node at %s answers slowly (%s)", addr, ping)
	case t.Failing:
		return fmt.Sprintf("P2Pool's requests to the node at %s keep failing", addr)
	}
	return fmt.Sprintf("the node at %s is not answering the way P2Pool needs", addr)
}
