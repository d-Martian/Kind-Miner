package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// P2Pool manages the p2pool subprocess.
type P2Pool struct {
	binPath     string
	wallet      string
	nodeHost    string
	rpcPort     int
	zmqPort     int
	rpcLogin    string // "user:password" for a node with RPC login; "" for none
	noRandomX   bool   // the Nodo profile; see P2PoolOptions.NoRandomX
	lightMode   bool   // see P2PoolOptions.LightMode
	chain       string // "mini" or "main"
	stratumPort int    // local Stratum port XMRig connects to
	tlsCert     string // see P2PoolOptions.TLSCert
	tlsKey      string
	socks5Proxy string // e.g. "127.0.0.1:9050" for Tor; empty = direct
	workDir     string // p2pool's cwd — it writes p2pool.cache/log/peer lists there
	dataAPIDir  string // --data-api target; empty disables the JSON statistics

	mu     sync.Mutex
	cmd    *exec.Cmd
	cancel context.CancelFunc
	ready  bool
	// launched is when this p2pool started, and tipSynced whether its chain
	// tip has reached the real sidechain since; see Synced. quietLog records a
	// run at --loglevel 0, which never prints the tip.
	launched  time.Time
	tipSynced bool
	quietLog  bool
	// closed is set by Close. Start refuses afterwards, so a Reconnect racing a
	// shutdown cannot bring p2pool back once it has been put away.
	closed   bool
	lastLine string // most recent output line, for early-exit diagnostics
	// trouble is what p2pool has said about its node while starting; see
	// NodeTrouble.
	trouble NodeTrouble
	// onPayout receives every payout line p2pool prints; see SetPayoutHandler.
	onPayout func(height, atomic uint64)

	statsState
	statsStop chan struct{}
}

// P2PoolOptions configures a P2Pool manager.
type P2PoolOptions struct {
	// BinPath may be empty to auto-locate the binary.
	BinPath string
	Wallet  string

	// NodeHost is the monerod to follow, with its RPC and ZMQ ports.
	NodeHost string
	RPCPort  int
	ZMQPort  int
	// RPCLogin is "user:password" for a node that requires RPC login.
	RPCLogin string

	// NoRandomX is the profile for running beside the node on a Nodo. p2pool
	// skips its own RandomX dataset and asks monerod to check share PoW, and
	// keeps neither a cache file nor a log file. That is ~2 GB of RAM and
	// nearly all of p2pool's disk writes left to the node, on a board whose
	// memory is the node's page cache and whose disk is the node's database.
	// It needs monerod's unrestricted RPC, which on a Nodo is 127.0.0.1:18081.
	NoRandomX bool

	// LightMode skips p2pool's own ~2 GB RandomX dataset and verifies shares
	// from the 256 MB cache instead. p2pool checks a sidechain block every few
	// seconds, not millions of hashes a second, so the slower verification
	// costs nothing noticeable — while the dataset was the second copy of 2 GB
	// on a machine already giving 2 GB to the miner, and it took the huge
	// pages reserved for the miner because p2pool starts first. Ignored with
	// NoRandomX, which needs neither.
	LightMode bool

	// Chain is "mini" or "main" (see config.ChainMini).
	Chain string

	// StratumPort is the port XMRig connects to. p2pool listens on it on
	// every interface.
	StratumPort int

	// TLSCert and TLSKey (PEM files) make p2pool speak TLS on its stratum
	// port, for the hub: devices on the LAN pin the certificate. TLS is
	// detected per connection, so the miner on the same machine keeps
	// connecting in the clear over loopback, to the same port.
	TLSCert string
	TLSKey  string

	// SOCKS5Proxy routes p2pool through Tor for .onion nodes; "" is direct.
	SOCKS5Proxy string

	// WorkDir is where p2pool keeps its cache and logs (it writes them to its
	// cwd); "" inherits the parent's cwd.
	WorkDir string

	// DataAPIDir makes p2pool write its JSON statistics there. Empty disables
	// them, in which case Stats reports nothing.
	DataAPIDir string
}

// NewP2Pool creates a manager.
func NewP2Pool(o P2PoolOptions) *P2Pool {
	return &P2Pool{
		binPath:     o.BinPath,
		wallet:      o.Wallet,
		nodeHost:    o.NodeHost,
		rpcPort:     o.RPCPort,
		zmqPort:     o.ZMQPort,
		rpcLogin:    o.RPCLogin,
		noRandomX:   o.NoRandomX,
		lightMode:   o.LightMode,
		chain:       o.Chain,
		stratumPort: o.StratumPort,
		tlsCert:     o.TLSCert,
		tlsKey:      o.TLSKey,
		socks5Proxy: o.SOCKS5Proxy,
		workDir:     o.WorkDir,
		dataAPIDir:  o.DataAPIDir,
	}
}

// StratumAddr returns the address XMRig should use to connect to this p2pool instance.
func (p *P2Pool) StratumAddr() string {
	return fmt.Sprintf("127.0.0.1:%d", p.stratumPort)
}

// Start launches p2pool and waits until it signals readiness (up to timeout).
func (p *P2Pool) Start(timeout time.Duration) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errP2PoolClosed
	}
	if p.cmd != nil {
		p.mu.Unlock()
		return nil
	}

	bin, err := p.resolve()
	if err != nil {
		p.mu.Unlock()
		return err
	}

	args := p.buildArgs()
	// --data-api writes the JSON stat files; --local-api adds the local/ ones
	// (our own hashrate and shares). Both are needed for the reward estimate.
	// --data-api is deliberately not affected by p2pool's --data-dir.
	if p.dataAPIDir != "" {
		if err := os.MkdirAll(p.dataAPIDir, 0o755); err != nil {
			log.Printf("p2pool: cannot create stats dir %s: %v", p.dataAPIDir, err)
			p.dataAPIDir = ""
		} else {
			args = append(args, "--data-api", p.dataAPIDir, "--local-api")
		}
	}
	quiet := log.Writer() == io.Discard
	if quiet {
		args = append(args, "--loglevel", "0")
	}

	var dir string
	if p.workDir != "" {
		// Best effort: p2pool works from any writable cwd, so fall back to
		// inheriting ours rather than failing (e.g. a read-only install prefix).
		if err := os.MkdirAll(p.workDir, 0o755); err == nil {
			dir = p.workDir
		} else {
			log.Printf("p2pool work dir %s unavailable (%v); using current directory", p.workDir, err)
		}
	}

	cmd, stdout, cancel, err := launch("p2pool", bin, args, func(c *exec.Cmd) { c.Dir = dir })
	if err != nil {
		p.mu.Unlock()
		return err
	}

	p.cmd = cmd
	p.cancel = cancel
	p.ready = false
	p.launched = time.Now()
	p.tipSynced = false
	p.quietLog = quiet
	p.trouble = NodeTrouble{}

	readyCh := make(chan struct{}, 1)
	exitCh := make(chan struct{})
	go p.readOutput(stdout, readyCh, exitCh)

	if p.dataAPIDir != "" {
		p.statsStop = make(chan struct{})
		go p.pollStats(p.statsStop)
	}
	p.mu.Unlock() // release before blocking — readOutput needs the lock to set p.ready

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	outwaiting := false
	for {
		select {
		case <-readyCh:
			return nil
		case <-exitCh:
			// p2pool died before the Stratum server came up (bad arguments,
			// unusable binary, port already in use, …). Surface its last words —
			// GUI users never see the [p2pool] log lines.
			p.mu.Lock()
			last := p.lastLine
			p.mu.Unlock()
			return earlyExitError(last)
		case now := <-deadline.C:
			p.mu.Lock()
			trouble, launched := p.trouble, p.launched
			p.mu.Unlock()
			if stillTrying(trouble, launched, now) {
				if !outwaiting {
					outwaiting = true
					log.Printf("p2pool: not ready after %s, but still working on its node; waiting up to %s", timeout, startWaitLimit)
				}
				deadline.Reset(troubleRecheck)
				continue
			}
			return &NotReadyError{Waited: now.Sub(launched).Round(time.Second), Trouble: trouble}
		}
	}
}

// NodeTrouble is what p2pool has said about the node it follows while
// starting: the last ping it called too high, and whether requests to the
// node have been failing. At is when it last complained; zero for never.
type NodeTrouble struct {
	PingMS  float64
	Failing bool
	At      time.Time
}

// NotReadyError is Start giving up on a p2pool that never opened its Stratum
// server, with what p2pool said about the node meanwhile.
type NotReadyError struct {
	Waited  time.Duration
	Trouble NodeTrouble
}

func (e *NotReadyError) Error() string {
	return fmt.Sprintf("p2pool did not become ready within %s; check node connectivity", e.Waited)
}

// troubleRecent is how lately p2pool must have complained about the node for
// Start to go on waiting past its timeout. p2pool retries a failed request
// every 1 to 10 seconds and says so each time, so a p2pool still working on
// the node is never quiet this long.
const troubleRecent = 30 * time.Second

// troubleRecheck is how often Start looks again once past its timeout.
const troubleRecheck = 10 * time.Second

// startWaitLimit is the longest Start waits for a p2pool still working on a
// slow node. A dead node keeps p2pool retrying forever; this is when that
// becomes an error.
const startWaitLimit = 15 * time.Minute

// stillTrying reports whether Start should keep waiting past its timeout.
//
// It used to give up at three minutes whatever p2pool was doing. On a node
// whose replies took most of a second, every start downloaded block headers
// for those three minutes and was killed partway; Retry began the download
// from nothing, and only a start that happened to finish inside the window
// mined. Waiting while p2pool was plainly still at it would most likely have
// mined about eleven minutes after launch, with no one pressing anything.
func stillTrying(t NodeTrouble, launched, now time.Time) bool {
	if t.At.IsZero() {
		return false
	}
	return now.Sub(t.At) < troubleRecent && now.Sub(launched) < startWaitLimit
}

// NodeTrouble returns what p2pool has said about its node since it started.
func (p *P2Pool) NodeTrouble() NodeTrouble {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.trouble
}

var (
	// slowPingLine is p2pool's warning that the node answers too slowly; it
	// warns from 100 ms. A ping without the warning is an all-clear.
	slowPingLine = regexp.MustCompile(`ping is ([0-9.]+) ms, this is too high`)
	okPingLine   = regexp.MustCompile(`ping is [0-9.]+ ms$`)
	// failedRequestLine is p2pool reporting a request to the node that failed
	// and will be retried: the headers it needs before it can start, and the
	// RPC calls around them.
	failedRequestLine = regexp.MustCompile(`(?i)couldn't download block header|RPC request.* failed`)
)

// noteNodeTrouble folds one line of p2pool's output into t, reporting whether
// the line said anything about the node.
func noteNodeTrouble(t *NodeTrouble, line string, at time.Time) bool {
	switch {
	case slowPingLine.MatchString(line):
		ms, err := strconv.ParseFloat(slowPingLine.FindStringSubmatch(line)[1], 64)
		if err != nil {
			return false
		}
		t.PingMS, t.At = ms, at
	case okPingLine.MatchString(line):
		t.PingMS = 0
	case failedRequestLine.MatchString(line):
		t.Failing, t.At = true, at
	default:
		return false
	}
	return true
}

// buildArgs is the command line for everything but the stats directory, which
// Start adds once it has managed to create it.
func (p *P2Pool) buildArgs() []string {
	args := []string{
		"--host", p.nodeHost,
		"--rpc-port", fmt.Sprintf("%d", p.rpcPort),
		"--zmq-port", fmt.Sprintf("%d", p.zmqPort),
	}
	// --rpc-login belongs to the --host before it, so it must follow it.
	if p.rpcLogin != "" {
		args = append(args, "--rpc-login", p.rpcLogin)
	}
	args = append(args,
		"--wallet", p.wallet,
		"--stratum", fmt.Sprintf("0.0.0.0:%d", p.stratumPort),
		"--p2p", fmt.Sprintf("0.0.0.0:%d", p2pPortForChain(p.chain)),
		"--no-color",
	)
	// p2pool refuses to start with only one of the pair.
	if p.tlsCert != "" && p.tlsKey != "" {
		args = append(args, "--tls-cert", p.tlsCert, "--tls-cert-key", p.tlsKey)
	}
	if p.socks5Proxy != "" {
		args = append(args, "--socks5", p.socks5Proxy)
	}
	if flag := chainFlag(p.chain); flag != "" {
		args = append(args, flag)
	}
	switch {
	case p.noRandomX:
		args = append(args, "--no-randomx", "--no-cache", "--no-log-file")
	case p.lightMode:
		args = append(args, "--light-mode")
	}
	return args
}

// Reconnect restarts p2pool against the same node with a new ZMQ port and RPC
// login — what the owner changes in Nodo's UI. p2pool reads both only at
// start-up. The miner rides out the gap: xmrig keeps retrying the stratum port
// until p2pool is back.
func (p *P2Pool) Reconnect(zmqPort int, rpcLogin string, timeout time.Duration) error {
	p.Stop()
	p.mu.Lock()
	p.zmqPort, p.rpcLogin = zmqPort, rpcLogin
	p.mu.Unlock()
	return p.Start(timeout)
}

var errP2PoolClosed = errors.New("p2pool has been shut down")

// Close stops p2pool for good: any later Start, including one inside a
// Reconnect already under way, returns an error instead of launching it. A
// Start already waiting for readiness returns as soon as its process dies.
func (p *P2Pool) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.Stop()
}

// Retarget restarts p2pool against a different node: another host, its RPC and
// ZMQ ports, and the SOCKS proxy to reach it through ("" for direct). Used when
// a local node becomes usable mid-session. Like Reconnect it is refused after
// Close, so it cannot bring p2pool back during shutdown.
func (p *P2Pool) Retarget(host string, rpcPort, zmqPort int, socks5Proxy string, timeout time.Duration) error {
	p.Stop()
	p.mu.Lock()
	p.nodeHost, p.rpcPort, p.zmqPort = host, rpcPort, zmqPort
	p.socks5Proxy, p.rpcLogin = socks5Proxy, ""
	p.mu.Unlock()
	return p.Start(timeout)
}

// SetPayoutHandler registers fn to receive each payout p2pool announces, as
// the block height and the amount in atomic units. p2pool announces a payout
// twice (see stats.Payouts), so fn sees it twice; the handler survives Stop,
// Reconnect and Retarget, since the payouts belong to the wallet, not to one
// p2pool process.
func (p *P2Pool) SetPayoutHandler(fn func(height, atomic uint64)) {
	p.mu.Lock()
	p.onPayout = fn
	p.mu.Unlock()
}

// Stop terminates the p2pool subprocess.
func (p *P2Pool) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil {
		return
	}
	if p.statsStop != nil {
		close(p.statsStop)
		p.statsStop = nil
	}
	p.cancel()
	_ = p.cmd.Wait()
	p.cmd = nil
	p.cancel = nil
	p.ready = false
}

// Ready reports whether p2pool's Stratum server is up and accepting miners.
// That is not the same as synced: see Synced.
func (p *P2Pool) Ready() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ready
}

// syncedTipHeight is the sidechain height at which p2pool's chain tip counts
// as the real sidechain. A chain p2pool starts by itself begins at 0 and grows
// one share at a time; main, mini and nano are each past a million.
const syncedTipHeight = 100_000

// syncWaitLimit is how long Synced keeps answering "syncing" without seeing
// the tip arrive. Past it the answer is unknown, which stops nothing: a
// p2pool whose log no longer says what we look for must not keep the miner
// stopped for good. A real sync takes a minute or two; over Tor, a few more.
const syncWaitLimit = 15 * time.Minute

// Synced reports whether p2pool has caught up with the sidechain. known is
// false when it cannot be told: p2pool is not running, its log is silenced,
// or syncWaitLimit has passed without an answer.
//
// p2pool opens its Stratum server, and hands out jobs, before it has the
// sidechain. A share found then lands on a chain of p2pool's own, starting at
// height 0, and is lost when the real chain arrives: in one live start the
// miner's first share went that way 11 seconds after p2pool said it was ready,
// and the sync finished nearly two minutes later. p2pool's own "SYNCHRONIZED"
// line does not help, because it prints it on every switch of chain, that
// lost one included. The height of the tip does tell the two apart.
func (p *P2Pool) Synced() (synced, known bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cmd == nil {
		return false, false
	}
	return syncState(p.tipSynced, p.quietLog, p.launched, time.Now())
}

// syncState is Synced's rule, apart from the clock and the process.
func syncState(tipSynced, quietLog bool, launched, now time.Time) (synced, known bool) {
	switch {
	case tipSynced:
		return true, true
	case quietLog, now.Sub(launched) >= syncWaitLimit:
		return false, false
	}
	return false, true
}

// chainTipLine matches p2pool's report of a new sidechain tip.
var chainTipLine = regexp.MustCompile(`SideChain new chain tip: next height = (\d+)`)

// chainTipHeight returns the next sidechain height from a "new chain tip"
// line, or false for any other line.
func chainTipHeight(line string) (uint64, bool) {
	m := chainTipLine.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	h, err := strconv.ParseUint(m[1], 10, 64)
	return h, err == nil
}

// readOutput scans p2pool stdout, signals readyCh when the Stratum server is
// up, notes when the sidechain is synced, and closes exitCh when the stream
// ends (i.e. the process has died).
func (p *P2Pool) readOutput(r io.Reader, readyCh chan<- struct{}, exitCh chan<- struct{}) {
	scanner := bufio.NewScanner(r)
	signalled := false
	for scanner.Scan() {
		line := scanner.Text()
		log.Printf("[p2pool] %s", line)
		p.mu.Lock()
		if msg := lastWords(line); msg != "" {
			p.lastLine = msg
		}
		if !p.ready {
			noteNodeTrouble(&p.trouble, line, time.Now())
		}
		p.mu.Unlock()
		if height, atomic, ok := PayoutFromLog(line); ok {
			p.mu.Lock()
			handle := p.onPayout
			p.mu.Unlock()
			if handle != nil {
				handle(height, atomic)
			}
		}
		if !signalled && isP2PoolReady(line) {
			p.mu.Lock()
			p.ready = true
			p.mu.Unlock()
			readyCh <- struct{}{}
			signalled = true
		}
		if h, ok := chainTipHeight(line); ok && h >= syncedTipHeight {
			p.mu.Lock()
			p.tipSynced = true
			p.mu.Unlock()
		}
	}
	close(exitCh)
}

// p2poolStamp is the UTC timestamp at the start of p2pool's console lines.
var p2poolStamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d+\s+`)

// lastWords returns line as it should be quoted if p2pool dies next, or ""
// for a line that says nothing about why. p2pool signs off every exit, clean
// or fatal, with "Log stopped". Quoting the literal last line once showed a
// user exactly that and hid the EADDRINUSE printed just before it. The
// timestamp is dropped too: it is UTC, and next to the user's own clock it
// reads as hours off.
//
// Refusing its arguments, p2pool signs off differently: the reason first
// ("Invalid wallet address. …"), then always badArguments. Before 4.19
// neither reached us — p2pool aborted with both still in its buffers — so
// 4.19 is the first version that needs the second one skipped.
func lastWords(line string) string {
	msg := p2poolStamp.ReplaceAllString(strings.TrimSpace(line), "")
	if msg == "Log stopped" || msg == badArguments {
		return ""
	}
	return msg
}

// badArguments is the line p2pool ends on whenever it refuses its command
// line, whatever was wrong with it (get_params in p2pool's main.cpp).
const badArguments = `Invalid or missing command line. Try "p2pool --help".`

// earlyExitError is the error for a p2pool that died before becoming ready,
// quoting its last words.
func earlyExitError(last string) error {
	switch {
	case last == "":
		return errors.New("p2pool exited before becoming ready and produced no output")
	case strings.Contains(last, "EADDRINUSE"):
		// In practice the port's holder is a p2pool left over from an earlier
		// start, which nothing in p2pool's own message would point the user to.
		return fmt.Errorf("p2pool exited before becoming ready; last output: %s. "+
			"Something else holds that port, usually a p2pool still running from "+
			"an earlier start. Stop it, then retry", last)
	}
	return fmt.Errorf("p2pool exited before becoming ready; last output: %s", last)
}

// chainFlag returns the p2pool argument that selects a sidechain. The main
// chain is p2pool's default and has no flag, so an unrecognised chain yields
// "" and joins main — which is why config validates the value first.
func chainFlag(chain string) string {
	switch chain {
	case "mini":
		return "--mini"
	case "nano":
		return "--nano"
	}
	return ""
}

// p2pPortForChain returns the sidechain's default peer-to-peer port. Each
// sidechain has its own peer network, so they must not share a port.
func p2pPortForChain(chain string) int {
	switch chain {
	case "mini":
		return 37888
	case "nano":
		return 37890
	}
	return 37889
}

// isP2PoolReady returns true when the p2pool log line indicates the Stratum
// server is up and accepting miner connections.
func isP2PoolReady(line string) bool {
	// p2pool v4+ logs "StratumServer event loop started" when ready.
	return strings.Contains(line, "StratumServer event loop started")
}

func (p *P2Pool) resolve() (string, error) {
	if p.binPath != "" {
		if _, err := os.Stat(p.binPath); err == nil {
			return p.binPath, nil
		}
		return "", fmt.Errorf("p2pool not found at configured path %q", p.binPath)
	}

	exe, _ := os.Executable()
	name := "p2pool"
	if runtime.GOOS == "windows" {
		name = "p2pool.exe"
	}
	bundled := filepath.Join(filepath.Dir(exe), "bin", name)
	if _, err := os.Stat(bundled); err == nil {
		return bundled, nil
	}

	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("p2pool binary not found; install it or set p2pool_path in config")
	}
	return path, nil
}
