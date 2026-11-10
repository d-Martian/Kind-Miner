package core

import (
	"fmt"

	"github.com/d-Martian/Kind-Miner/internal/engine"
)

// StartupTrouble reports what p2pool has said about its node while it starts,
// and the node's address, for the progress screen to explain the wait. ok is
// false until p2pool has complained, and once it is ready.
//
// The progress screen used to say "Starting p2pool…" for three minutes and
// then fail with "check node connectivity", while p2pool's log had named the
// cause in its first four seconds: the node took 862 ms to answer. The words
// are the GUI's, so they can be translated; this only reports the facts.
func (s *Supervisor) StartupTrouble() (addr string, t engine.NodeTrouble, ok bool) {
	s.mu.Lock()
	p, addr := s.p2pool, s.nodeAddr
	s.mu.Unlock()
	if p == nil || p.Ready() {
		return "", engine.NodeTrouble{}, false
	}
	t = p.NodeTrouble()
	return addr, t, !t.At.IsZero()
}

// describeNodeTrouble says what p2pool found wrong with the node at addr, in
// the words of a sentence that continues after a colon, for the error Start
// returns. p2pool warns about a ping from 100 ms, so that is the figure given
// as normal.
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
