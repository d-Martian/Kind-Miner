package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/core"
	"github.com/d-Martian/Kind-Miner/internal/hub"
	"github.com/d-Martian/Kind-Miner/internal/stats"
	"github.com/d-Martian/Kind-Miner/internal/update"
)

// The running daemon writes what it is doing to a small file in its runtime
// directory, and `status` reads it. No socket, no API, nothing to secure: the
// file says only what the owner of the box could already see, and a stale one
// is how `status` knows the daemon is gone.

// daemonStatus is the status file.
type daemonStatus struct {
	Version   string    `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	// Hashrates in H/s; the long ones are absent until the ledger can vouch
	// for them.
	Hashrate    float64  `json:"hashrate"`
	Hashrate30m *float64 `json:"hashrate_30m,omitempty"`
	Hashrate24h *float64 `json:"hashrate_24h,omitempty"`
	Threads     int      `json:"threads"`
	Node        string   `json:"node,omitempty"`
	ViaTor      bool     `json:"via_tor"`
	UptimeSec   int64    `json:"uptime_seconds"`
	SharesFound uint64   `json:"shares_found"`
	Payouts     int      `json:"payouts_seen"`
	// HubPort is the LAN stratum port when this machine is the household
	// hub; MinesTo is the hub's address when it is a device paired with one,
	// and HubError why the hub's statistics could not be read, if they
	// could not. Workers is the household, by the name each device logged
	// in with — the hub's own miner included.
	HubPort  int          `json:"hub_port,omitempty"`
	HubOnion string       `json:"hub_onion,omitempty"`
	MinesTo  string       `json:"mines_to,omitempty"`
	HubError string       `json:"hub_error,omitempty"`
	Workers  []hub.Worker `json:"workers,omitempty"`
	// Engines is the packaged pair running, on a .deb install, and
	// EnginesWarning why it is not the pair the package installed, if not.
	Engines        string `json:"engines,omitempty"`
	EnginesWarning string `json:"engines_warning,omitempty"`
	// AdvisorySerial is the signed advisory in force, if any, and
	// AdvisoryNotes what it says that changes nothing — a fork ahead, a
	// notice, or that it has not been checked for days. A stop shows as the
	// state's reason, like any other hold.
	AdvisorySerial int64    `json:"advisory_serial,omitempty"`
	AdvisoryNotes  []string `json:"advisory_notes,omitempty"`
	// UpdateLatest is a newer release the advisory names, and UpdateHow how
	// this install gets it. Worked out by the daemon, which knows how it was
	// installed, rather than by whoever runs status.
	UpdateLatest string `json:"update_latest,omitempty"`
	UpdateHow    string `json:"update_how,omitempty"`
}

// serviceStatus is where the system service's status file lives: its
// RuntimeDirectory=, which systemd creates world-readable.
const serviceStatus = "/run/kind-miner/status.json"

// statusPath is where this process writes its status: systemd's
// RuntimeDirectory= when running as the service, the user's runtime directory
// otherwise.
func statusPath() string {
	if d := os.Getenv("RUNTIME_DIRECTORY"); d != "" {
		return filepath.Join(d, "status.json")
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "kind-miner", "status.json")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("kind-miner-%d", os.Getuid()), "status.json")
}

// readPath is where status and doctor look: the service's file when there is
// one — an admin asking over SSH means the service, not a daemon of their own
// — else this user's.
func readPath() string {
	if exists(serviceStatus) {
		return serviceStatus
	}
	return statusPath()
}

func snapshot(sup *core.Supervisor, now time.Time) daemonStatus {
	st := daemonStatus{Version: version, UpdatedAt: now}
	if up, ok := sup.Uptime(); ok {
		st.UptimeSec = int64(up / time.Second)
	}
	st.Node, st.ViaTor = sup.Node()
	st.Payouts = len(sup.Payouts().Recent(1 << 10))
	if s := sup.Scheduler(); s != nil {
		state, reason := s.CurrentState()
		st.State, st.Reason = state.String(), reason
		active, _ := s.ActiveThreads()
		st.Threads = active
		st.Hashrate, _ = stats.Mean(s.History(), time.Minute, stats.Hashrate)
		if r, ok := s.Ledger().Rate(30*time.Minute, now); ok {
			st.Hashrate30m = &r
		}
		if r, ok := s.Ledger().Rate(24*time.Hour, now); ok {
			st.Hashrate24h = &r
		}
	}
	if p := sup.P2Pool(); p != nil {
		if ps, ok := p.Stats(); ok {
			st.SharesFound = ps.SharesFound
		}
	}
	if adv := sup.Advisory(); adv.Enabled {
		st.AdvisorySerial, st.AdvisoryNotes = adv.Serial, adv.Warnings
	}
	if o, ok := sup.Update(); ok {
		st.UpdateLatest, st.UpdateHow = o.Latest, daemonUpgrade(o)
	}
	switch cfg := sup.Config(); {
	case sup.Hubbed():
		st.MinesTo = st.Node
		h, ok, err := sup.Household()
		if ok {
			st.Workers = h.Workers
			if h.StatsOK {
				st.SharesFound = h.Stats.SharesFound
			}
		}
		if err != nil {
			st.HubError = err.Error()
		}
	case cfg.Hub.Serve:
		st.HubPort, _ = cfg.HubPorts()
		st.HubOnion = sup.HubOnion()
		st.Workers = sup.Workers()
	}
	return st
}

// daemonUpgrade is how this daemon gets a newer release. The .deb needs
// nothing done: its timer upgrades it early on Thursday and the package
// restarts the service. A copy installed by hand is fetched by hand.
func daemonUpgrade(o update.Offer) string {
	if o.Install == update.DebDaemon {
		return "apt installs it early on Thursday; to upgrade now: sudo apt update && sudo apt install kind-minerd"
	}
	return "download it from " + o.URL()
}

func writeStatus(path string, st daemonStatus) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// keepStatus writes the status file every statusInterval until the returned
// func is called, which removes the file and returns only once it is gone. A
// daemon starting again — for a wallet change, or a rollback — must not have
// its new status deleted by the last run's writer finishing late.
//
// The first status is written before keepStatus returns, not by the writer
// when it gets round to it, so whoever starts it can rely on the file being
// there: a status read just after the daemon began answering on the network
// otherwise found nothing, and said the daemon was not running.
func keepStatus(snap func(time.Time) daemonStatus) (stop func()) {
	if err := writeStatus(statusPath(), snap(time.Now())); err != nil {
		log.Printf("status: %v", err)
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		writeStatusEvery(snap, statusPath(), statusInterval, quit)
	}()
	return func() { close(quit); <-done }
}

func writeStatusEvery(snap func(time.Time) daemonStatus, path string, every time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := writeStatus(path, snap(time.Now())); err != nil {
			log.Printf("status: %v", err)
		}
		select {
		case <-stop:
			os.Remove(path) // a stopped daemon leaves no status behind
			return
		case <-t.C:
		}
	}
}

// readStatus returns the daemon's status, and whether it is running: the
// file exists and is fresh.
func readStatus(path string, now time.Time) (daemonStatus, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return daemonStatus{}, false, nil
	}
	if err != nil {
		return daemonStatus{}, false, err
	}
	var st daemonStatus
	if err := json.Unmarshal(data, &st); err != nil {
		return daemonStatus{}, false, err
	}
	return st, now.Sub(st.UpdatedAt) <= staleAfter, nil
}

// runStatus prints the status and returns the exit code: 0 running, 3 not
// (the LSB code for "not running", which scripts can test for).
func runStatus(asJSON bool, w io.Writer) int {
	st, running, err := readStatus(readPath(), time.Now())
	if err != nil {
		fmt.Fprintf(w, "cannot read status: %v\n", err)
		return 1
	}
	if !running {
		fmt.Fprintln(w, "kind-minerd is not running")
		return 3
	}
	if asJSON {
		data, _ := json.MarshalIndent(st, "", "  ")
		fmt.Fprintln(w, string(data))
		return 0
	}
	fmt.Fprint(w, formatStatus(st))
	return 0
}

// formatStatus is the human summary.
func formatStatus(st daemonStatus) string {
	line := st.State
	if st.Reason != "" {
		line += " — " + st.Reason
	}
	out := fmt.Sprintf("kind-minerd %s: %s\n", st.Version, line)
	if st.State == stateAwaitingSetup {
		return out
	}
	rate := func(p *float64) string {
		if p == nil {
			return "—"
		}
		return fmt.Sprintf("%.0f H/s", *p)
	}
	threads := "threads"
	if st.Threads == 1 {
		threads = "thread" // a Nodo mining as a guest often runs on one
	}
	out += fmt.Sprintf("  hashrate  %.0f H/s now · %s 30 min · %s 24 h on %d %s\n",
		st.Hashrate, rate(st.Hashrate30m), rate(st.Hashrate24h), st.Threads, threads)
	if st.Node != "" {
		via := "direct"
		if st.ViaTor {
			via = "over Tor"
		}
		out += fmt.Sprintf("  node      %s (%s)\n", st.Node, via)
	}
	out += fmt.Sprintf("  shares    %d found · %d payouts seen\n", st.SharesFound, st.Payouts)
	out += fmt.Sprintf("  uptime    %s\n", time.Duration(st.UptimeSec)*time.Second)
	if st.Engines != "" {
		out += fmt.Sprintf("  engines   %s\n", st.Engines)
	}
	if st.EnginesWarning != "" {
		out += fmt.Sprintf("  warning   %s\n", st.EnginesWarning)
	}
	var advisory []string
	if st.AdvisorySerial != 0 {
		advisory = append(advisory, fmt.Sprintf("serial %d", st.AdvisorySerial))
	}
	if advisory = append(advisory, st.AdvisoryNotes...); len(advisory) > 0 {
		out += "  advisory  " + strings.Join(advisory, " · ") + "\n"
	}
	if st.UpdateLatest != "" {
		out += fmt.Sprintf("  update    %s is out\n", st.UpdateLatest)
		if st.UpdateHow != "" {
			out += "            " + st.UpdateHow + "\n"
		}
	}
	switch {
	case st.HubPort != 0:
		out += fmt.Sprintf("  hub       serving stratum on port %d (TLS) · %d connected\n", st.HubPort, len(st.Workers))
		if st.HubOnion != "" {
			out += fmt.Sprintf("            and away from home as %s\n", st.HubOnion)
		}
		out += formatWorkers(st.Workers)
	case st.MinesTo != "":
		line := fmt.Sprintf("mining to the hub at %s", st.MinesTo)
		if st.ViaTor {
			line += " (reached over Tor)"
		}
		if st.HubError != "" {
			line += " · its statistics are unavailable: " + st.HubError
		}
		out += "  hub       " + line + "\n" + formatWorkers(st.Workers)
	}
	return out
}

// formatWorkers lists the devices mining to the hub, by name. A hashrate
// p2pool has not estimated yet — it takes a minute of shares — is a dash, not
// a zero that reads as a device doing nothing.
func formatWorkers(workers []hub.Worker) string {
	var out string
	for _, w := range workers {
		name := w.Name
		if name == "" {
			name = "(logging in)"
		}
		rate := "—"
		if w.Hashrate > 0 {
			rate = fmt.Sprintf("%.0f H/s", float64(w.Hashrate))
		}
		up := w.Connected.Round(time.Minute)
		if w.Connected < time.Minute {
			up = w.Connected.Round(time.Second)
		}
		out += fmt.Sprintf("            %-20s %10s  %-21s up %s\n", name, rate, w.Addr, up)
	}
	return out
}
