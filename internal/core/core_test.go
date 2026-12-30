package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/engine"
	"github.com/d-Martian/Kind-Miner/internal/hub"
	"github.com/d-Martian/Kind-Miner/internal/nodes"
	"github.com/d-Martian/Kind-Miner/internal/nodo"
	"github.com/d-Martian/Kind-Miner/internal/stats"
)

func TestTorNeeded(t *testing.T) {
	cases := []struct {
		name   string
		mode   config.Mode
		remote string
		want   bool
	}{
		{"remote default Nodo is .onion", config.ModeP2PoolRemote, "", true},
		{"remote custom .onion node", config.ModeP2PoolRemote, "abcdef.onion:18089", true},
		{"remote custom clearnet node", config.ModeP2PoolRemote, "192.168.8.192:18089", false},
		{"local monerod", config.ModeP2PoolLocal, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(&config.Config{Mode: tc.mode, RemoteNode: tc.remote})
			if got := s.torNeeded(); got != tc.want {
				t.Errorf("torNeeded() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestResolveNodeDoesNotRetryBadAddress guards the difference between a slow
// failure and a fast one. Node selection retries 3x with 30s gaps for a node
// that is merely unreachable; a malformed address parses the same way every
// time, so retrying it only delays the error by a minute.
func TestResolveNodeDoesNotRetryBadAddress(t *testing.T) {
	cfg := &config.Config{Mode: config.ModeP2PoolRemote, RemoteNode: "192.168.8.192"}

	start := time.Now()
	_, err := resolveNode(cfg)
	elapsed := time.Since(start)

	if !errors.Is(err, nodes.ErrBadAddr) {
		t.Fatalf("resolveNode() error = %v, want it to wrap nodes.ErrBadAddr", err)
	}
	// A single retry would put this well past 30s.
	if elapsed > 5*time.Second {
		t.Errorf("resolveNode() took %s; it retried a permanent failure", elapsed)
	}
}

func TestRandomXModeFor(t *testing.T) {
	const gib = int64(1) << 30
	cases := []struct {
		name      string
		available int64
		known     bool
		want      string
	}{
		// A 16 GB Nodo with the node running has about 13 GiB available.
		{"plenty left for the page cache takes fast mode", 13 * gib, true, "fast"},
		// An 8 GB board would give up most of its LMDB cache to the dataset.
		{"a tight board keeps its page cache and mines light", 5 * gib, true, "light"},
		{"unknown memory takes the kind answer", 0, false, "light"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := randomXModeFor(c.available, c.known); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestNodoProfileApplies(t *testing.T) {
	cases := []struct {
		name   string
		mode   config.Mode
		isNodo bool
		want   bool
	}{
		{"a Nodo following its own node", config.ModeP2PoolLocal, true, true},
		{"a Nodo pointed at another node on purpose", config.ModeP2PoolRemote, true, false},
		{"a desktop running its own monerod", config.ModeP2PoolLocal, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nodoProfileApplies(c.mode, c.isNodo); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestNodoNodeUsesTheUnrestrictedRPC(t *testing.T) {
	// Not monero_rpc_port (18089): that is the restricted listener, which
	// refuses the calc_pow calls --no-randomx depends on.
	n := nodoNode(nodo.Node{ZMQPort: 18093})
	if n.Host != "127.0.0.1" || n.RPCPort != 18081 || n.ZMQPort != 18093 {
		t.Errorf("got %+v", n)
	}
}

func TestStatsDirFor(t *testing.T) {
	cases := []struct {
		name                 string
		runtimeDir, xdg, fbk string
		want                 string
	}{
		{"systemd's RuntimeDirectory wins", "/run/kind-miner", "/run/user/1000", "/var/lib/x/api", "/run/kind-miner/api"},
		{"the user's runtime dir otherwise", "", "/run/user/1000", "/var/lib/x/api", "/run/user/1000/kind-miner/api"},
		{"the persistent dir only as a last resort", "", "", "/var/lib/x/api", "/var/lib/x/api"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := statsDirFor(c.runtimeDir, c.xdg, c.fbk); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLedgerSavesOnATimerAndStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	l := stats.NewLedger()
	l.Add(stats.Sample{At: time.Now(), Hashrate: 1000})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { saveLedgerEvery(l, path, 10*time.Millisecond, stop); close(done) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the ledger was never saved")
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the saver outlived Shutdown")
	}

	restored := stats.NewLedger()
	restoreLedger(restored, path)
	if _, ok := restored.Rate(time.Minute, time.Now()); !ok {
		t.Error("the saved minute did not come back on restore")
	}
}

func TestRecordPayoutSavesOncePerBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payouts.json")
	p := stats.NewPayouts()
	now := time.Now()
	recordPayout(p, path, 3412341, 812345678, now)
	first, err := os.Stat(path)
	if err != nil {
		t.Fatalf("a new payout was not saved: %v", err)
	}
	// p2pool's second line for the same block must not rewrite the file.
	time.Sleep(10 * time.Millisecond)
	recordPayout(p, path, 3412341, 812345678, now.Add(time.Millisecond))
	if second, _ := os.Stat(path); !second.ModTime().Equal(first.ModTime()) {
		t.Error("the duplicate log line rewrote the payouts file")
	}
	q := stats.NewPayouts()
	if err := q.Load(path); err != nil || len(q.Recent(5)) != 1 {
		t.Errorf("reloaded %v (err %v), want the one payout", q.Recent(5), err)
	}
}

func TestSnoozeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snooze.json")
	now := time.Date(2026, 9, 27, 22, 0, 0, 0, time.UTC)
	morning := now.Add(8 * time.Hour)

	if paused, _ := loadSnooze(path, now); paused {
		t.Error("no file read as a pause")
	}
	saveSnooze(path, true, morning)
	if paused, until := loadSnooze(path, now.Add(time.Hour)); !paused || !until.Equal(morning) {
		t.Errorf("after a reboot mid-snooze: paused %v until %v", paused, until)
	}
	if paused, _ := loadSnooze(path, morning.Add(time.Minute)); paused {
		t.Error("a snooze that ran out while the machine was off came back")
	}
	saveSnooze(path, true, time.Time{})
	if paused, until := loadSnooze(path, now.Add(1000*time.Hour)); !paused || !until.IsZero() {
		t.Error("until I resume did not survive")
	}
	saveSnooze(path, false, time.Time{})
	if paused, _ := loadSnooze(path, now); paused {
		t.Error("resuming did not clear the saved pause")
	}
	os.WriteFile(path, []byte("{half"), 0o644)
	if paused, _ := loadSnooze(path, now); paused {
		t.Error("a corrupt file paused mining")
	}
}

func TestManagedTorThatMissesItsDeadlineIsStillStopped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tor is a shell script")
	}
	// A Tor that never finishes bootstrapping, as on a network that blocks it.
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	bin := filepath.Join(dir, "tor")
	script := fmt.Sprintf("#!/bin/sh\necho $$ > '%s'\nexec sleep 60\n", pidFile)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	s := New(config.Defaults())
	if err := s.startManagedTor(engine.NewTor(bin, filepath.Join(dir, "data"), 0), 200*time.Millisecond); err == nil {
		t.Fatal("startManagedTor succeeded; the fake tor never bootstraps")
	}
	pid := readPID(t, pidFile)
	if !alive(pid) {
		t.Fatal("tor was stopped at the deadline; it should keep bootstrapping")
	}
	s.Shutdown()
	if alive(pid) {
		t.Error("Shutdown left behind the Tor that missed its deadline")
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				return pid
			}
		}
	}
	t.Fatalf("the fake tor never wrote %s", path)
	return 0
}

func alive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p.Signal(syscall.Signal(0)) == nil
}

// Shutdown is also what cleans up after a Start that failed part-way, and the
// front-ends may call it again on their way out, so every watch it ends must
// be ended exactly once however many times it runs.
func TestShutdownEndsEveryWatchOnce(t *testing.T) {
	s := New(config.Defaults())
	watches := map[string]*chan struct{}{
		"sidechain health": &s.islandStop,
		"connection":       &s.connectionStop,
		"advisory":         &s.advisoryStop,
		"Nodo settings":    &s.nodoStop,
		"local node":       &s.localWatchStop,
		"household":        &s.hhStop,
	}
	running := map[string]chan struct{}{}
	for name, w := range watches {
		*w = make(chan struct{})
		running[name] = *w
	}

	s.Shutdown()
	s.Shutdown() // closing any of them twice would panic

	for name, stop := range running {
		select {
		case <-stop:
		default:
			t.Errorf("the %s watch was not told to stop", name)
		}
		if *watches[name] != nil {
			t.Errorf("the %s watch's stop channel was kept after it was closed", name)
		}
	}
}

// A Nodo's RPC login opens the Nodo's own monerod. On a Nodo mining in
// another mode p2pool follows someone else's node, and the login must not go
// with it.
func TestP2PoolSignsInOnlyToTheNodosOwnNode(t *testing.T) {
	const login = "nodo:secret"
	cases := []struct {
		name    string
		onNodo  nodo.Node
		profile bool
		want    string
	}{
		{"the Nodo profile signs in to the Nodo's own node", nodo.Node{RPCLogin: login}, true, login},
		{"a Nodo following another node keeps its login to itself", nodo.Node{RPCLogin: login}, false, ""},
		{"an ordinary machine has no login to give", nodo.Node{}, false, ""},
	}
	remote := nodes.Node{Host: "127.0.0.1", RPCPort: 41000, ZMQPort: 41001}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := New(config.Defaults())
			opts := s.p2poolOptions(remote, "", c.onNodo, c.profile, hub.Identity{})
			if opts.RPCLogin != c.want {
				t.Errorf("RPCLogin = %q, want %q", opts.RPCLogin, c.want)
			}
		})
	}
}

func TestEndWatchWithNothingRunning(t *testing.T) {
	var stop chan struct{}
	endWatch(&stop) // must not panic on a watch that never started
	if stop != nil {
		t.Error("endWatch made a channel")
	}
}
