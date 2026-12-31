package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeP2Pool writes an executable shell script standing in for the p2pool
// binary, so Start's readiness/exit handling can be tested without the real
// thing (which needs a synced monerod).
func fakeP2Pool(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake-binary tests use a shell script")
	}
	path := filepath.Join(t.TempDir(), "p2pool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestP2PoolStartReady(t *testing.T) {
	bin := fakeP2Pool(t, `echo "StratumServer event loop started"; sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "mini", StratumPort: 3333})
	defer p.Stop()

	start := time.Now()
	if err := p.Start(10 * time.Second); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Start took %s; expected to return as soon as the ready line appeared", elapsed)
	}
	if !p.Ready() {
		t.Error("Ready() = false after Start returned")
	}
}

func TestP2PoolStartFailsFastOnExit(t *testing.T) {
	bin := fakeP2Pool(t, `echo "ZMQReader failed to connect"; exit 1`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "mini", StratumPort: 3333})
	defer p.Stop()

	start := time.Now()
	err := p.Start(30 * time.Second)
	if err == nil {
		t.Fatal("Start succeeded; want early-exit error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Start took %s; expected fail-fast, not the full timeout", elapsed)
	}
	if !strings.Contains(err.Error(), "exited before becoming ready") {
		t.Errorf("error = %q; want early-exit message", err)
	}
	if !strings.Contains(err.Error(), "ZMQReader failed to connect") {
		t.Errorf("error = %q; want p2pool's last output line included", err)
	}
}

func TestP2PoolStartExplainsATakenPort(t *testing.T) {
	// p2pool's exact last words when a p2pool orphaned by an earlier start
	// still held the peer port.
	bin := fakeP2Pool(t, `
echo "P2Pool can't continue execution: panic at /p2pool/src/tcp_server.cpp:254"
echo "2026-10-21 22:02:28.7905 TCPServer failed to listen on tcp server socket 0.0.0.0:37890, error EADDRINUSE"
echo "2026-10-21 22:02:28.7905 Log stopped"
exit 1`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333})
	defer p.Stop()

	err := p.Start(30 * time.Second)
	if err == nil {
		t.Fatal("Start succeeded; want early-exit error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "failed to listen on tcp server socket 0.0.0.0:37890, error EADDRINUSE") {
		t.Errorf("error = %q; want the line that says why p2pool died", msg)
	}
	if strings.Contains(msg, "Log stopped") || strings.Contains(msg, "22:02:28") {
		t.Errorf("error = %q; want neither the sign-off nor the UTC timestamp", msg)
	}
	if !strings.Contains(msg, "still running from an earlier start") {
		t.Errorf("error = %q; want it to name the likely holder of the port", msg)
	}
}

func TestP2PoolLastWords(t *testing.T) {
	for _, tc := range []struct{ name, line, want string }{
		{"a timestamped line loses its UTC stamp",
			"2026-10-21 22:02:28.7905 TCPServer failed to listen on tcp server socket 0.0.0.0:37890, error EADDRINUSE",
			"TCPServer failed to listen on tcp server socket 0.0.0.0:37890, error EADDRINUSE"},
		{"the sign-off on every exit says nothing about why",
			"2026-10-21 22:02:28.7905 Log stopped", ""},
		{"an unstamped line is kept as it is",
			"P2Pool can't continue execution: panic at /p2pool/src/tcp_server.cpp:254",
			"P2Pool can't continue execution: panic at /p2pool/src/tcp_server.cpp:254"},
		{"the reason p2pool refuses its arguments is kept",
			`Invalid wallet address. Try "p2pool --help".`, `Invalid wallet address. Try "p2pool --help".`},
		{"the sign-off after that reason says nothing about why",
			`Invalid or missing command line. Try "p2pool --help".`, ""},
		{"a blank line is nothing", "   ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := lastWords(tc.line); got != tc.want {
				t.Errorf("lastWords(%q) = %q; want %q", tc.line, got, tc.want)
			}
		})
	}
}

func TestP2PoolWorkDir(t *testing.T) {
	// p2pool writes p2pool.cache/log to its cwd; verify Start runs it in the
	// configured work dir, creating the dir if needed.
	bin := fakeP2Pool(t, `pwd > owd.txt; echo "StratumServer event loop started"; sleep 60`)
	workDir := filepath.Join(t.TempDir(), "p2pool-data")
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "mini", StratumPort: 3333, WorkDir: workDir})
	defer p.Stop()

	if err := p.Start(10 * time.Second); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(workDir, "owd.txt"))
	if err != nil {
		t.Fatalf("marker file not written in work dir: %v", err)
	}
	if cwd := strings.TrimSpace(string(got)); cwd != workDir {
		// Symlinked temp dirs (macOS) make an exact match too strict; the
		// marker landing in workDir already proves the cwd. Just log it.
		t.Logf("p2pool cwd = %q (work dir %q)", cwd, workDir)
	}
}

func TestP2PoolArgs(t *testing.T) {
	indexOf := func(args []string, s string) int {
		for i, a := range args {
			if a == s {
				return i
			}
		}
		return -1
	}

	t.Run("the Nodo profile", func(t *testing.T) {
		p := NewP2Pool(P2PoolOptions{Wallet: "w", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083,
			RPCLogin: "nodo:secret", NoRandomX: true, Chain: "nano", StratumPort: 3333})
		args := p.buildArgs()
		for _, flag := range []string{"--no-randomx", "--no-cache", "--no-log-file"} {
			if indexOf(args, flag) < 0 {
				t.Errorf("args lack %s: %v", flag, args)
			}
		}
		// p2pool attaches --rpc-login to the --host before it; ahead of any
		// --host it would create an empty host entry and the login would be lost.
		login, host := indexOf(args, "--rpc-login"), indexOf(args, "--host")
		if login < 0 || host < 0 || login < host || args[login+1] != "nodo:secret" {
			t.Errorf("--rpc-login must follow --host with the login: %v", args)
		}
	})
	t.Run("a desktop runs light and passes no login", func(t *testing.T) {
		p := NewP2Pool(P2PoolOptions{Wallet: "w", NodeHost: "node.example", RPCPort: 18089, ZMQPort: 18083, Chain: "mini", StratumPort: 3333, LightMode: true})
		args := p.buildArgs()
		if indexOf(args, "--light-mode") < 0 {
			t.Errorf("desktop args lack --light-mode, so p2pool takes a second 2 GB: %v", args)
		}
		for _, flag := range []string{"--no-randomx", "--no-cache", "--no-log-file", "--rpc-login"} {
			if indexOf(args, flag) >= 0 {
				t.Errorf("desktop args carry %s: %v", flag, args)
			}
		}
	})
	t.Run("a hub serves TLS on its one stratum port", func(t *testing.T) {
		p := NewP2Pool(P2PoolOptions{Wallet: "w", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano",
			StratumPort: 18087, TLSCert: "/s/hub.crt", TLSKey: "/s/hub.key"})
		args := p.buildArgs()
		// One port only: p2pool 4.18 panics ("all sockets must be listening
		// on the same port number") given 3333 and 18087 together.
		if i := indexOf(args, "--stratum"); i < 0 || args[i+1] != "0.0.0.0:18087" {
			t.Errorf("--stratum: %v", args)
		}
		cert, key := indexOf(args, "--tls-cert"), indexOf(args, "--tls-cert-key")
		if cert < 0 || key < 0 || args[cert+1] != "/s/hub.crt" || args[key+1] != "/s/hub.key" {
			t.Errorf("args lack the certificate pair: %v", args)
		}
	})
	t.Run("half a TLS pair is not passed", func(t *testing.T) {
		// p2pool refuses to start given only one of the TLS pair.
		p := NewP2Pool(P2PoolOptions{Wallet: "w", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano",
			StratumPort: 3333, TLSCert: "/s/hub.crt"})
		args := p.buildArgs()
		if i := indexOf(args, "--stratum"); args[i+1] != "0.0.0.0:3333" {
			t.Errorf("--stratum %q", args[i+1])
		}
		if indexOf(args, "--tls-cert") >= 0 || indexOf(args, "--tls-cert-key") >= 0 {
			t.Errorf("args carry half a TLS pair: %v", args)
		}
	})
	t.Run("the Nodo profile has no use for light mode", func(t *testing.T) {
		// --no-randomx allocates neither dataset nor cache; adding --light-mode
		// would say nothing and suggest p2pool still hashes locally.
		p := NewP2Pool(P2PoolOptions{Wallet: "w", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333, NoRandomX: true, LightMode: true})
		if args := p.buildArgs(); indexOf(args, "--light-mode") >= 0 {
			t.Errorf("Nodo args carry --light-mode: %v", args)
		}
	})
}

func TestP2PoolStartRefusedAfterClose(t *testing.T) {
	bin := fakeP2Pool(t, `echo "StratumServer event loop started"; sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "mini", StratumPort: 3333})
	if err := p.Start(10 * time.Second); err != nil {
		t.Fatalf("Start: %v", err)
	}
	p.Close()
	// What a Nodo config change landing during shutdown would do.
	if err := p.Reconnect(18093, "", 10*time.Second); err == nil {
		p.Stop()
		t.Fatal("Reconnect started p2pool again after Close")
	}
}

func TestXMRigArgsNeverCarryTheWallet(t *testing.T) {
	// The wallet is p2pool's to hold. With pool mode gone xmrig only ever
	// talks to p2pool on loopback, and must not be handed the address to
	// forward anywhere.
	args := NewXMRig("", "127.0.0.1:3333", 4, 8080).buildArgs()
	for i, a := range args {
		if a == "--user" || a == "-u" {
			t.Errorf("xmrig args pass %s %q: %v", a, args[i+1], args)
		}
	}
}

func TestP2PoolRetargetDropsTorForALocalNode(t *testing.T) {
	bin := fakeP2Pool(t, `echo "StratumServer event loop started"; sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "w", NodeHost: "127.0.0.2", RPCPort: 18089, ZMQPort: 18083,
		SOCKS5Proxy: "127.0.0.1:9050", Chain: "nano", StratumPort: 3333})
	defer p.Close()
	if err := p.Start(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := p.Retarget("127.0.0.1", 18081, 18083, "", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(p.buildArgs(), " ")
	if !strings.Contains(args, "--host 127.0.0.1 --rpc-port 18081 --zmq-port 18083") {
		t.Errorf("args after retarget: %s", args)
	}
	if strings.Contains(args, "--socks5") {
		t.Errorf("a local node is still reached through Tor: %s", args)
	}
	if !p.Ready() {
		t.Error("p2pool is not running after the retarget")
	}
}

func TestP2PoolReportsPayoutsFromItsOutput(t *testing.T) {
	line := "2026-09-27 10:02:14.9105 P2Pool Your wallet 4AB got a payout of 0.000812345678 XMR in block 3412341"
	bin := fakeP2Pool(t, `echo "StratumServer event loop started"; echo "`+line+`"; sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "w", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333})
	defer p.Close()
	got := make(chan [2]uint64, 4)
	p.SetPayoutHandler(func(h, a uint64) { got <- [2]uint64{h, a} })
	if err := p.Start(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case g := <-got:
		if g != [2]uint64{3412341, 812345678} {
			t.Errorf("payout = %v", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the payout line never reached the handler")
	}
}

func TestXMRigStartRefusedAfterClose(t *testing.T) {
	x := NewXMRig("/nonexistent/xmrig", "127.0.0.1:3333", 1, 0)
	x.Close()
	if err := x.Start(); err == nil {
		t.Fatal("Start after Close launched a miner")
	}
}

func TestChainTipHeight(t *testing.T) {
	tests := []struct {
		name   string
		line   string
		want   uint64
		wantOK bool
		// counts is whether that tip is the real sidechain.
		counts bool
	}{
		{
			name:   "the real sidechain's tip, as p2pool prints it",
			line:   "NOTICE  2026-11-09 21:51:26.2134 SideChain new chain tip: next height = 1561324, next difficulty = 158117813, main chain height = 3802883",
			want:   1561324,
			wantOK: true,
			counts: true,
		},
		{
			name:   "a chain of p2pool's own, begun by a share found before the sync",
			line:   "NOTICE  2026-11-09 21:49:51.1246 SideChain new chain tip: next height = 1, next difficulty = 100000, main chain height = 3802883",
			want:   1,
			wantOK: true,
		},
		{
			name: "SYNCHRONIZED does not say which chain it means",
			line: "NOTICE  2026-11-09 21:49:51.1246 SideChain SYNCHRONIZED",
		},
		{
			name: "a block added below the tip is not the tip",
			line: "NOTICE  2026-11-09 21:49:41.1234 SideChain add_block: height = 1561318, id = e52e98, mainchain height = 3802883, verified = 0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := chainTipHeight(tt.line)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("chainTipHeight = %d, %v; want %d, %v", got, ok, tt.want, tt.wantOK)
			}
			if counts := ok && got >= syncedTipHeight; counts != tt.counts {
				t.Errorf("counts as the real sidechain: %v, want %v", counts, tt.counts)
			}
		})
	}
}

func TestSyncState(t *testing.T) {
	launched := time.Date(2026, 11, 9, 21, 49, 40, 0, time.UTC)
	tests := []struct {
		name       string
		tipSynced  bool
		quietLog   bool
		waited     time.Duration
		wantSynced bool
		wantKnown  bool
	}{
		{name: "just started, it is syncing", wantKnown: true},
		{name: "still syncing just inside the limit", waited: syncWaitLimit - time.Second, wantKnown: true},
		{name: "the tip has arrived", tipSynced: true, waited: 2 * time.Minute, wantSynced: true, wantKnown: true},
		{name: "a tip that arrived late still counts", tipSynced: true, waited: syncWaitLimit + time.Minute, wantSynced: true, wantKnown: true},
		{name: "no tip by the limit is unknown, which stops nothing", waited: syncWaitLimit},
		{name: "a silenced log can never show the tip, so it is unknown from the start", quietLog: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synced, known := syncState(tt.tipSynced, tt.quietLog, launched, launched.Add(tt.waited))
			if synced != tt.wantSynced || known != tt.wantKnown {
				t.Errorf("syncState = synced %v, known %v; want %v, %v", synced, known, tt.wantSynced, tt.wantKnown)
			}
		})
	}
}

func TestP2PoolSyncedFollowsTheChainTip(t *testing.T) {
	// The order of one live start: ready, then a share on a chain of p2pool's
	// own, then the real sidechain.
	bin := fakeP2Pool(t, `
echo "StratumServer event loop started"
echo "SideChain new chain tip: next height = 1, next difficulty = 100000, main chain height = 3802883"
sleep 1
echo "SideChain new chain tip: next height = 1561324, next difficulty = 158117813, main chain height = 3802883"
sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333})
	defer p.Stop()

	if _, known := p.Synced(); known {
		t.Error("a p2pool that was never started reports a known sync state")
	}
	if err := p.Start(10 * time.Second); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if synced, known := p.Synced(); synced || !known {
		t.Errorf("right after ready: synced %v, known %v; want syncing", synced, known)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if synced, _ := p.Synced(); synced {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Synced never turned true after the real tip arrived")
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.Stop()
	if _, known := p.Synced(); known {
		t.Error("a stopped p2pool still reports a known sync state")
	}
}

func TestNoteNodeTrouble(t *testing.T) {
	at := time.Date(2026, 11, 9, 21, 38, 20, 0, time.UTC)
	tests := []struct {
		name        string
		line        string
		wantNoted   bool
		wantPing    float64
		wantFailing bool
	}{
		{
			name:      "p2pool's warning about a slow node",
			line:      "WARNING 2026-11-09 21:38:20.1240 P2Pool 192.168.8.192:RPC 18089:ZMQ 18083 ping is 862.644 ms, this is too high for efficient mining. Try to use a different node, or your own local node.",
			wantNoted: true,
			wantPing:  862.644,
		},
		{
			name:        "the header download it needs before it can start",
			line:        "ERROR   2026-11-09 21:38:35.0749 P2Pool Couldn't download block headers for heights 3799040 - 3800040, error Error",
			wantNoted:   true,
			wantFailing: true,
		},
		{
			name:        "the seed header, which p2pool calls fatal and retries anyway",
			line:        "ERROR   2026-11-09 21:38:21.1250 P2Pool fatal error: couldn't download block header for seed height 3799040, error Error (empty response)",
			wantNoted:   true,
			wantFailing: true,
		},
		{
			name:        "an RPC call it will retry",
			line:        "WARNING 2026-11-09 21:41:31.9999 P2Pool get_miner_data RPC request to host 192.168.8.192:RPC 18089:ZMQ 18083 failed: Error (empty response), trying again in 1 second",
			wantNoted:   true,
			wantFailing: true,
		},
		{
			name: "an ordinary line says nothing about the node",
			line: "NOTICE  2026-11-09 21:38:16.5110 SideChain pool name     = nano",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tr NodeTrouble
			noted := noteNodeTrouble(&tr, tt.line, at)
			if noted != tt.wantNoted || tr.PingMS != tt.wantPing || tr.Failing != tt.wantFailing {
				t.Errorf("noted %v, %+v; want noted %v, ping %v, failing %v", noted, tr, tt.wantNoted, tt.wantPing, tt.wantFailing)
			}
			if tt.wantNoted && !tr.At.Equal(at) {
				t.Errorf("At = %v, want the time of the line", tr.At)
			}
		})
	}

	// A good ping later clears the slow one, without counting as a complaint.
	var tr NodeTrouble
	noteNodeTrouble(&tr, "WARNING P2Pool node ping is 862.644 ms, this is too high for efficient mining.", at)
	noteNodeTrouble(&tr, "NOTICE  2026-11-09 21:49:40.7866 P2Pool 192.168.8.192:RPC 18089:ZMQ 18083 ping is 2.992 ms", at.Add(time.Minute))
	if tr.PingMS != 0 || !tr.At.Equal(at) {
		t.Errorf("after a good ping: %+v; want the ping cleared and At unchanged", tr)
	}
}

func TestStillTrying(t *testing.T) {
	launched := time.Date(2026, 11, 9, 21, 38, 16, 0, time.UTC)
	tests := []struct {
		name    string
		trouble NodeTrouble
		now     time.Time
		want    bool
	}{
		{
			name: "silent since launch: give up at the timeout, as before",
			now:  launched.Add(3 * time.Minute),
		},
		{
			name:    "still retrying the node: keep waiting",
			trouble: NodeTrouble{Failing: true, At: launched.Add(3*time.Minute - 5*time.Second)},
			now:     launched.Add(3 * time.Minute),
			want:    true,
		},
		{
			name:    "complained once, long ago, then went quiet: give up",
			trouble: NodeTrouble{PingMS: 862, At: launched.Add(4 * time.Second)},
			now:     launched.Add(3 * time.Minute),
		},
		{
			name:    "still retrying at the limit: a dead node is an error in the end",
			trouble: NodeTrouble{Failing: true, At: launched.Add(startWaitLimit - time.Second)},
			now:     launched.Add(startWaitLimit),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stillTrying(tt.trouble, launched, tt.now); got != tt.want {
				t.Errorf("stillTrying = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestP2PoolStartOutwaitsItsTimeoutWhileStillTrying(t *testing.T) {
	// A slow node: p2pool retries its header download past the timeout, then
	// gets them and opens its Stratum server.
	bin := fakeP2Pool(t, `
for i in 1 2 3 4 5 6; do
  echo "ERROR   P2Pool Couldn't download block headers for heights 3799040 - 3800040, error Error"
  sleep 0.3
done
echo "StratumServer event loop started"
sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333})
	defer p.Stop()

	if err := p.Start(500 * time.Millisecond); err != nil {
		t.Fatalf("Start gave up on a p2pool still working on its node: %v", err)
	}
	if !p.NodeTrouble().Failing {
		t.Error("NodeTrouble does not record the failing requests")
	}
}

func TestP2PoolStartGivesUpOnASilentStart(t *testing.T) {
	bin := fakeP2Pool(t, `sleep 60`)
	p := NewP2Pool(P2PoolOptions{BinPath: bin, Wallet: "wallet", NodeHost: "127.0.0.1", RPCPort: 18081, ZMQPort: 18083, Chain: "nano", StratumPort: 3333})
	defer p.Stop()

	err := p.Start(300 * time.Millisecond)
	var notReady *NotReadyError
	if !errors.As(err, &notReady) {
		t.Fatalf("Start = %v; want a NotReadyError at the timeout", err)
	}
}
