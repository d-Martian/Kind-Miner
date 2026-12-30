package core

import (
	"testing"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/engine"
	"github.com/d-Martian/Kind-Miner/internal/hub"
)

// simP2Pool stands in for p2pool's reporting: it notes when it hears from the
// node, and writes that down once a minute.
type simP2Pool struct {
	// hears is whether something arrives from the node at a second.
	hears func(sec int) bool
	peers func(sec int) uint64
	// stopsAt is the second p2pool itself dies; 0 for never.
	stopsAt int
}

// txEvery is a live node: a transaction every n seconds.
func txEvery(n int) func(int) bool { return func(sec int) bool { return sec%n == 0 } }

func tenPeers(int) uint64 { return 10 }

// run returns the fault at every check, one each 15 seconds, for the given
// time. asleep is a stretch, in seconds, when the whole machine is suspended.
func (p simP2Pool) run(total time.Duration, asleep ...int) []ConnectionFault {
	var w connectionWatch
	var st engine.P2PoolStats
	var out []ConnectionFault
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }
	lastHeard := t0
	for sec := 0; sec <= int(total/time.Second); sec++ {
		if len(asleep) == 2 && sec > asleep[0] && sec < asleep[1] {
			if sec%15 == 0 {
				out = append(out, w.fault)
			}
			continue
		}
		if p.stopsAt == 0 || sec < p.stopsAt {
			if p.hears(sec) {
				lastHeard = at(sec)
			}
			if sec%60 == 10 {
				st = engine.P2PoolStats{NodeHeard: lastHeard, ReportedAt: at(sec), Peers: p.peers(sec), PeersKnown: true}
			}
		}
		if sec%15 == 0 {
			out = append(out, w.observe(at(sec), st))
		}
	}
	return out
}

// between is the faults seen from one minute to another.
func between(faults []ConnectionFault, from, to int) map[ConnectionFault]bool {
	seen := map[ConnectionFault]bool{}
	for _, f := range faults[from*4 : to*4] {
		seen[f] = true
	}
	return seen
}

func only(seen map[ConnectionFault]bool, want ConnectionFault) bool {
	return len(seen) == 1 && seen[want]
}

func TestConnectionWatchLeavesALiveNodeAlone(t *testing.T) {
	for _, tt := range []struct {
		name string
		gap  int
	}{
		{"a transaction every few seconds", 4},
		{"a very quiet hour, with one every 90 seconds", 90},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := simP2Pool{hears: txEvery(tt.gap), peers: tenPeers}.run(time.Hour)
			if !only(between(got, 0, 60), ConnectionOK) {
				t.Errorf("faults on a live node: %v", got)
			}
		})
	}
}

// The outage goes from minute 10 to minute 30.
func TestConnectionWatchHoldsThroughAnOutageAndReleases(t *testing.T) {
	live := func(sec int) bool { return sec%4 == 0 && (sec < 600 || sec >= 1800) }
	for _, tt := range []struct {
		name  string
		hears func(int) bool
		peers func(int) uint64
		want  ConnectionFault
	}{
		{"the node goes, the peers stay", live, tenPeers, NodeSilent},
		{"the Wi-Fi goes", live, func(sec int) uint64 {
			if sec >= 660 && sec < 1800 {
				return 0
			}
			return 10
		}, NetworkDown},
		{
			// p2pool counts a reconnect as hearing from the node, and tries
			// one every five minutes. A node that accepts and says nothing
			// must not get the miner started each time.
			"the node hangs, and p2pool keeps reconnecting to it",
			func(sec int) bool { return live(sec) || (sec >= 600 && sec < 1800 && sec%300 == 0) },
			tenPeers, NodeSilent,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := simP2Pool{hears: tt.hears, peers: tt.peers}.run(40 * time.Minute)
			if !only(between(got, 0, 12), ConnectionOK) {
				t.Errorf("held within two minutes of losing the node: %v", got)
			}
			// The hung node's first reconnect puts its last word at minute 10.
			if !only(between(got, 14, 30), tt.want) {
				t.Errorf("minutes 14 to 30: %v, want %v throughout", between(got, 14, 30), tt.want)
			}
			if !only(between(got, 33, 40), ConnectionOK) {
				t.Errorf("still held three minutes after the node came back: %v", got)
			}
		})
	}
}

// Closing the lid is not an outage. p2pool's last report is hours old when
// the machine wakes, and it is another minute before there is a newer one.
func TestConnectionWatchDoesNotCountSleepAsSilence(t *testing.T) {
	const asleep, awake = 10*60 + 5, 8 * 60 * 60
	got := simP2Pool{hears: txEvery(4), peers: tenPeers}.run(9*time.Hour, asleep, awake)
	if !only(between(got, 0, 9*60), ConnectionOK) {
		t.Error("waking up was taken for a lost connection")
	}
}

func TestConnectionWatchTellsADeadP2PoolFromASilentNode(t *testing.T) {
	got := simP2Pool{hears: txEvery(4), peers: tenPeers, stopsAt: 600}.run(20 * time.Minute)
	if last := got[len(got)-1]; last != P2PoolStopped {
		t.Errorf("fault = %v, want P2PoolStopped", last)
	}
}

// A hub a release behind does not send the node's last word. Its devices must
// go on mining as they did.
func TestConnectionWatchTakesUnknownForNoEvidence(t *testing.T) {
	var w connectionWatch
	for m := range 30 {
		at := t0.Add(time.Duration(m) * 30 * time.Second)
		if f := w.observe(at, engine.P2PoolStats{Peers: 0, PeersKnown: true}); f != ConnectionOK {
			t.Fatalf("fault %v with nothing known about the node", f)
		}
	}
}

func TestNodeHeardThroughTheRelay(t *testing.T) {
	early, late := t0, t0.Add(time.Hour)
	for _, tt := range []struct {
		name                string
		p2pool, relay, want time.Time
	}{
		{"p2pool hears only the relay", late, early, early},
		{"p2pool has stopped, the relay has not", early, late, early},
		{"p2pool has not reported yet", time.Time{}, late, time.Time{}},
		{"nothing has come through the relay yet", late, time.Time{}, late},
	} {
		if got := nodeHeard(tt.p2pool, tt.relay); !got.Equal(tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestEveryConnectionFaultHoldsTheMinerWithAReason(t *testing.T) {
	for _, f := range []ConnectionFault{NodeSilent, NetworkDown, P2PoolStopped} {
		for _, onHub := range []bool{false, true} {
			s := New(config.Defaults())
			s.setConnection(f, onHub)
			if combineHolds(s.holds) == "" || s.Connection() != f {
				t.Errorf("fault %v (on a hub: %v) does not hold the miner", f, onHub)
			}
			s.setConnection(ConnectionOK, onHub)
			if got := combineHolds(s.holds); got != "" {
				t.Errorf("fault %v (on a hub: %v) still holds after it cleared: %q", f, onHub, got)
			}
		}
	}
}

// A held xmrig is suspended, and a suspended xmrig cannot reconnect. Were the
// hold kept while the hub is out of reach, a hub that came back without its
// statistics API would never be mined to again.
func TestAHubOutOfReachReleasesTheHold(t *testing.T) {
	s := New(&config.Config{Mode: config.ModeHub})
	s.setConnection(NodeSilent, true)
	stop := make(chan struct{})
	defer close(stop)
	go s.watchHousehold(hub.Pairing{Host: "127.0.0.1", StratumPort: 1, APIPort: 1}, stop)
	for deadline := time.Now().Add(5 * time.Second); s.Connection() != ConnectionOK; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still held for a hub that does not answer")
		}
	}
}
