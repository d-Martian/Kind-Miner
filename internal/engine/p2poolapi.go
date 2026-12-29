package engine

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// P2PoolStats is the subset of p2pool's JSON statistics kind-miner uses.
//
// Field names come from p2pool v4.18.1: network/stats and pool/stats are
// written in src/p2pool.cpp, local/stratum in src/stratum_server.cpp, local/p2p
// in src/p2p_server.cpp. Re-check them when the pinned p2pool version changes.
type P2PoolStats struct {
	// NetworkDifficulty is the Monero network difficulty (network/stats).
	NetworkDifficulty uint64
	// NetworkHeight is the Monero chain height (network/stats).
	NetworkHeight uint64
	// BlockReward is the current coinbase reward in atomic units (network/stats).
	BlockReward uint64
	// PoolHashrate is the whole sidechain's hashrate in H/s (pool/stats).
	PoolHashrate uint64
	// SidechainHeight is the p2pool sharechain height (pool/stats).
	SidechainHeight uint64
	// SidechainDifficulty is the difficulty of one p2pool share (pool/stats).
	SidechainDifficulty uint64
	// PPLNSWindowSize is how many sidechain blocks the payout window spans.
	PPLNSWindowSize uint64
	// BlockTime is the sidechain's target block time, which the stat files do
	// not carry; it comes from the chain p2pool was started on. Zero reads as
	// the 10 seconds main and mini use.
	BlockTime time.Duration
	// MinerHashrate15m is our own 15-minute average in H/s (local/stratum).
	MinerHashrate15m uint64
	// SharesFound is how many sidechain shares we have landed.
	SharesFound uint64
	// RewardSharePercent is our current slice of the next block reward.
	RewardSharePercent float64
	// Peers is how many sidechain peers p2pool is connected to, in and out
	// (local/p2p). PeersKnown is false until that file has been read: p2pool
	// writes it on its own timer, and "not yet written" must not read as zero
	// peers.
	Peers      uint64
	PeersKnown bool
	// NodeHeard is when p2pool last heard anything from its Monero node, from
	// zmq_last_active in local/p2p. A live node announces every transaction, so
	// this is normally seconds ago. It is the only sign of a lost node: p2pool
	// goes on serving its last block template, and takes shares for it, for as
	// long as the node is gone. Zero while unknown.
	//
	// p2pool also counts reconnecting as hearing from the node, so one recent
	// time is not proof of a working one.
	NodeHeard time.Time
	// ReportedAt is when p2pool wrote local/p2p, which it does every minute
	// while it runs. Zero while unknown.
	ReportedAt time.Time

	// Workers is p2pool's list of connected miners, one
	// "addr,connected_seconds,difficulty,hashrate,user" string each
	// (local/stratum); hub.ParseWorkers reads them. Not passed on to paired
	// devices, which are sent the parsed list.
	Workers []string `json:"-"`

	UpdatedAt time.Time
}

// sidechainBlockTime is p2pool's target time between sidechain blocks: 10
// seconds on main and mini, 30 on nano (m_targetBlockTime in p2pool's
// side_chain.cpp). The PPLNS window is 2160 blocks on all three, so on nano a
// share earns for three times as long — which is most of why nano suits small
// miners, and why getting this wrong made nano look three times worse than it
// is.
func sidechainBlockTime(chain string) time.Duration {
	if chain == "nano" {
		return 30 * time.Second
	}
	return 10 * time.Second
}

// moneroBlockTime is the Monero network's target block interval. Network
// hashrate is difficulty divided by it.
const moneroBlockTime = 120 * time.Second

// atomicUnitsPerXMR converts piconero — the units every Monero RPC reports
// amounts in — to whole XMR.
const atomicUnitsPerXMR = 1e12

// statsPollInterval is how often the JSON files are re-read. They are rewritten
// by p2pool roughly once per sidechain block, so polling faster gains nothing.
const statsPollInterval = 15 * time.Second

type networkStatsFile struct {
	Difficulty uint64 `json:"difficulty"`
	Height     uint64 `json:"height"`
	Reward     uint64 `json:"reward"`
}

type poolStatsFile struct {
	PoolStatistics struct {
		HashRate            uint64 `json:"hashRate"`
		Miners              uint64 `json:"miners"`
		PPLNSWindowSize     uint64 `json:"pplnsWindowSize"`
		SidechainDifficulty uint64 `json:"sidechainDifficulty"`
		SidechainHeight     uint64 `json:"sidechainHeight"`
	} `json:"pool_statistics"`
}

type localP2PFile struct {
	Connections uint64 `json:"connections"`
	// ZMQLastActive is seconds since the node was last heard from, as of the
	// file being written. A pointer so that a p2pool that does not report it
	// is not read as one that heard from its node just now.
	ZMQLastActive *uint64 `json:"zmq_last_active"`
}

type localStratumFile struct {
	Hashrate15m        uint64   `json:"hashrate_15m"`
	SharesFound        uint64   `json:"shares_found"`
	RewardSharePercent float64  `json:"block_reward_share_percent"`
	Workers            []string `json:"workers"`
}

// Stats returns the most recent statistics read from p2pool's data API. ok is
// false until a full set has been read, which takes a few minutes from a cold
// start because p2pool has to sync the sidechain first.
func (p *P2Pool) Stats() (P2PoolStats, bool) {
	p.statsMu.Lock()
	defer p.statsMu.Unlock()
	return p.stats, p.statsOK
}

// pollStats refreshes the cached statistics until the context-less stop channel
// closes. Started by Start when a data API directory is configured.
func (p *P2Pool) pollStats(stop <-chan struct{}) {
	t := time.NewTicker(statsPollInterval)
	defer t.Stop()
	for {
		p.readStats()
		select {
		case <-t.C:
		case <-stop:
			return
		}
	}
}

// readStats reads the three JSON files. p2pool writes them atomically, so a
// plain read cannot observe a half-written file.
func (p *P2Pool) readStats() {
	dir := p.dataAPIDir
	if dir == "" {
		return
	}

	var net networkStatsFile
	var pool poolStatsFile
	var local localStratumFile

	if err := readJSONFile(filepath.Join(dir, "network", "stats"), &net); err != nil {
		return
	}
	if err := readJSONFile(filepath.Join(dir, "pool", "stats"), &pool); err != nil {
		return
	}
	// local/stratum only appears once the Stratum server has served a miner, so
	// its absence is normal early on and must not discard the other two files.
	_ = readJSONFile(filepath.Join(dir, "local", "stratum"), &local)
	var p2p localP2PFile
	p2pAt, p2pErr := readDatedJSONFile(filepath.Join(dir, "local", "p2p"), &p2p)

	s := P2PoolStats{
		NetworkDifficulty:   net.Difficulty,
		NetworkHeight:       net.Height,
		BlockReward:         net.Reward,
		PoolHashrate:        pool.PoolStatistics.HashRate,
		SidechainHeight:     pool.PoolStatistics.SidechainHeight,
		SidechainDifficulty: pool.PoolStatistics.SidechainDifficulty,
		PPLNSWindowSize:     pool.PoolStatistics.PPLNSWindowSize,
		BlockTime:           sidechainBlockTime(p.chain),
		MinerHashrate15m:    local.Hashrate15m,
		SharesFound:         local.SharesFound,
		RewardSharePercent:  local.RewardSharePercent,
		// connections already counts incoming ones; incoming_connections is
		// the subset.
		Peers:      p2p.Connections,
		PeersKnown: p2pErr == nil,
		Workers:    local.Workers,
		UpdatedAt:  time.Now(),
	}

	p.statsMu.Lock()
	// The files outlive the process that wrote them. One from before this
	// p2pool started would date the node's last word to the previous run.
	if p2pErr == nil && p2pAt.After(p.launchedAt) {
		s.ReportedAt = p2pAt
		if p2p.ZMQLastActive != nil {
			s.NodeHeard = p2pAt.Add(-time.Duration(*p2p.ZMQLastActive) * time.Second)
		}
	}
	p.stats = s
	p.statsOK = true
	p.statsMu.Unlock()
}

func readJSONFile(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// readDatedJSONFile is readJSONFile, with the time the file was written. Both
// come from one open file: p2pool replaces its files, and a path looked up
// twice could pair one version's contents with another's time.
func readDatedJSONFile(path string, v any) (time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), json.NewDecoder(f).Decode(v)
}

// RewardETA estimates how long until this miner's share of a p2pool block
// reward arrives. ok is false when the inputs are not yet known.
//
// The estimate composes two waits:
//
//	T_block  = network difficulty / pool hashrate
//	           how often the whole sidechain finds a Monero block
//	T_share  = sidechain difficulty / our hashrate
//	           how often we land a share
//	T_window = PPLNS window size * 10s
//	           how long a share keeps earning
//
// A miner is paid from every pool block found while at least one of their
// shares sits in the PPLNS window. If shares come faster than the window
// empties (T_share <= T_window) the window is effectively always occupied, so
// the wait is just T_block. Otherwise only a T_window/T_share fraction of pool
// blocks pay out, which stretches the wait by the inverse of that fraction.
//
// This is an expectation, not a schedule: mining is a Poisson process, so any
// individual wait varies widely around it. Present it as an approximation.
func (s P2PoolStats) RewardETA() (time.Duration, bool) {
	if s.PoolHashrate == 0 || s.NetworkDifficulty == 0 {
		return 0, false
	}
	if s.MinerHashrate15m == 0 || s.SidechainDifficulty == 0 || s.PPLNSWindowSize == 0 {
		return 0, false
	}

	blockSecs := float64(s.NetworkDifficulty) / float64(s.PoolHashrate)
	shareSecs := float64(s.SidechainDifficulty) / float64(s.MinerHashrate15m)
	windowSecs := float64(s.PPLNSWindowSize) * s.blockTime().Seconds()

	etaSecs := blockSecs
	if shareSecs > windowSecs {
		etaSecs *= shareSecs / windowSecs
	}

	// Guard against a nonsensical result from a transient reading rather than
	// showing the user a negative or absurd duration.
	if etaSecs <= 0 || etaSecs > float64((10*365*24*time.Hour)/time.Second) {
		return 0, false
	}
	return time.Duration(etaSecs * float64(time.Second)), true
}

// NetworkHashrate returns the whole Monero network's hashrate in H/s, derived
// from difficulty and the target block time. ok is false before difficulty is
// known.
func (s P2PoolStats) NetworkHashrate() (float64, bool) {
	if s.NetworkDifficulty == 0 {
		return 0, false
	}
	return float64(s.NetworkDifficulty) / moneroBlockTime.Seconds(), true
}

// EstimatedXMRPerDay returns the expected daily earnings in XMR for a miner
// running at hashrate H/s.
//
// The expectation is the same whether mining solo or on p2pool, because p2pool
// takes no fee and pays proportionally to work done: over a day this machine
// contributes hashrate × 86400 hashes against a difficulty of that many hashes
// per block, and each block pays BlockReward.
//
// It is a long-run average over a random process. P2Pool pays per block found,
// so actual income arrives in lumps and a single day rarely resembles this.
func (s P2PoolStats) EstimatedXMRPerDay(hashrate float64) (float64, bool) {
	if hashrate <= 0 || s.NetworkDifficulty == 0 || s.BlockReward == 0 {
		return 0, false
	}
	const secondsPerDay = 24 * 60 * 60
	blocksPerDay := hashrate * secondsPerDay / float64(s.NetworkDifficulty)
	return blocksPerDay * float64(s.BlockReward) / atomicUnitsPerXMR, true
}

// secondsPerMonth is an average month, 30.4375 days: a year of 365.25 days
// over twelve.
const secondsPerMonth = 2_629_800

// EstimatedXMRPerMonth is EstimatedXMRPerDay over an average month:
// H × 2,629,800 s × R ÷ D. Monthly is the unit the tray quotes, because a
// desktop's daily figure has too many leading zeros to read at a glance.
func (s P2PoolStats) EstimatedXMRPerMonth(hashrate float64) (float64, bool) {
	perDay, ok := s.EstimatedXMRPerDay(hashrate)
	if !ok {
		return 0, false
	}
	return perDay * secondsPerMonth / (24 * 60 * 60), true
}

// ShareInterval returns the average time between this miner's p2pool shares.
// Landing shares is what puts a miner in the payout window, so it is the
// number that decides whether the chosen sidechain suits the machine.
func (s P2PoolStats) ShareInterval() (time.Duration, bool) {
	return s.ShareIntervalAt(float64(s.MinerHashrate15m))
}

// ShareIntervalAt is ShareInterval for a hashrate kind-miner measured itself,
// such as the 30-minute rate from the ledger. p2pool's own 15-minute figure
// only counts hashes it received, so it overstates a throttled miner's pace
// the same way XMRig's does.
func (s P2PoolStats) ShareIntervalAt(hashrate float64) (time.Duration, bool) {
	if hashrate <= 0 || s.SidechainDifficulty == 0 {
		return 0, false
	}
	secs := float64(s.SidechainDifficulty) / hashrate
	return time.Duration(secs * float64(time.Second)), true
}

// PayoutWindow returns how long a share keeps earning.
func (s P2PoolStats) PayoutWindow() (time.Duration, bool) {
	if s.PPLNSWindowSize == 0 {
		return 0, false
	}
	return time.Duration(s.PPLNSWindowSize) * s.blockTime(), true
}

func (s P2PoolStats) blockTime() time.Duration {
	if s.BlockTime > 0 {
		return s.BlockTime
	}
	return sidechainBlockTime("")
}

// WindowOccupancy returns the fraction of the time this miner has at least one
// share in the PPLNS payout window — in other words, the share of pool blocks
// it is in line to be paid from.
//
// Shares arrive at random, not on a timetable: at a mean interval T they are a
// Poisson process, so the chance that at least one landed in the last W is
// 1 − e^(−W/T). It used to be W/T capped at 1, which called a share every 16
// hours against nano's 18-hour window "continuously" in the window; it is in
// there about two-thirds of the time. Mining harder still has diminishing
// returns here, which is the part the old cap had right: past a few shares per
// window the fraction is near 1, and more hashrate shortens the wait for a
// block rather than raising the fraction of them that pay.
func (s P2PoolStats) WindowOccupancy() (float64, bool) {
	shareEvery, ok := s.ShareInterval()
	if !ok {
		return 0, false
	}
	window, ok := s.PayoutWindow()
	if !ok {
		return 0, false
	}
	return 1 - math.Exp(-float64(window)/float64(shareEvery)), true
}

// SuggestedChain names the sidechain that suits this miner's hashrate, and
// whether it differs from the one in use.
//
// The rule is the share interval: a miner wants shares often enough to stay in
// the payout window, and the window is the same length on every chain, so the
// right chain is the one whose difficulty this machine can hit inside it.
func (s P2PoolStats) SuggestedChain(current string) (string, bool) {
	window, ok := s.PayoutWindow()
	if !ok {
		return current, false
	}
	shareEvery, ok := s.ShareInterval()
	if !ok {
		return current, false
	}
	// Comfortably inside the window on the current chain: no reason to move.
	if shareEvery <= window {
		return current, false
	}
	switch current {
	case "main":
		return "mini", true
	case "mini":
		return "nano", true
	}
	return current, false
}

// statsState is embedded in P2Pool; kept here so the API fields live with the
// code that maintains them.
type statsState struct {
	statsMu sync.Mutex
	stats   P2PoolStats
	statsOK bool
	// launchedAt is when the running p2pool was started.
	launchedAt time.Time
}
