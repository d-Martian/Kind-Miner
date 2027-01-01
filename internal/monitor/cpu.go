// Package monitor provides lightweight system health samplers.
package monitor

import (
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/process"
)

// sampleWindow is how long one CPU reading watches the machine.
const sampleWindow = 500 * time.Millisecond

// CPU samples CPU utilization excluding a specific PID so the scheduler can
// measure "other processes" load without counting the miner itself.
type CPU struct{}

// NewCPU returns a CPU monitor.
func NewCPU() *CPU { return &CPU{} }

// OtherUsage returns the fraction of CPU used by processes OTHER than the
// given PID. The sample window is 500ms. Returns a value in [0.0, 1.0].
// If pid is 0, it returns total CPU usage.
func (c *CPU) OtherUsage(pid int) (float64, error) {
	other, _, err := c.Usage(pid)
	return other, err
}

// Usage returns the CPU split between the given PID and everything else, both
// as fractions in [0.0, 1.0] of total capacity, over one 500ms window.
//
// The miner's own share is what makes the two series comparable on a chart: it
// is the difference between "the machine is busy" and "the miner is what's
// making it busy".
//
// Both shares must come from the same window. This once read the miner's
// share from gopsutil's Process.CPUPercent, which is the average since the
// process started, and took it from the last 500ms of the whole machine. The
// two disagree whenever the miner is doing anything other than its lifetime
// average — and it never is, since it is duty-cycled: suspended, it still had
// its average subtracted from a total it was no longer part of, so everything
// else read 0% on a desktop with a browser open (a dashboard showed exactly
// that), and the scheduler saw headroom that was not there. Ramping up, the
// reverse: its own work counted as other load, and it backed off from itself.
func (c *CPU) Usage(pid int) (other, miner float64, err error) {
	var proc *process.Process
	var before float64
	if pid != 0 {
		if p, perr := process.NewProcess(int32(pid)); perr == nil {
			if t, terr := p.Times(); terr == nil {
				proc, before = p, t.User+t.System
			}
		}
	}
	start := time.Now()
	pcts, err := cpu.Percent(sampleWindow, false)
	if err != nil || len(pcts) == 0 {
		return 0, 0, err
	}
	total := pcts[0] / 100.0
	if pid == 0 {
		return total, 0, nil
	}
	if proc == nil {
		// If we can't read the miner's CPU (e.g., it just restarted), report
		// the total as "other" — a conservative over-estimate, which is safe
		// because it only makes the scheduler back off sooner.
		return total, 0, nil
	}
	t, err := proc.Times()
	if err != nil {
		return total, 0, nil // gone mid-window: as above
	}
	cores, _ := cpu.Counts(true)
	other, miner = splitUsage(total, t.User+t.System-before, time.Since(start), cores)
	return other, miner, nil
}

// splitUsage divides the machine's busy fraction over one window between the
// miner and everything else. minerSeconds is the CPU time the miner used in
// that window, summed over its threads.
//
// The miner's share is capped at the total. Process CPU time is counted in
// 10ms ticks and the two readings bracket the window a few microseconds
// apart, so a miner that was the only thing running can come out a hair over
// the machine's own figure; that must not push everything else below zero.
func splitUsage(total, minerSeconds float64, window time.Duration, cores int) (other, miner float64) {
	if window <= 0 || cores <= 0 || minerSeconds <= 0 {
		return total, 0
	}
	miner = minerSeconds / (window.Seconds() * float64(cores))
	if miner > total {
		miner = total
	}
	return total - miner, miner
}
