package gui

import (
	"fmt"
	"fyne.io/fyne/v2/lang"

	"github.com/d-Martian/Kind-Miner/internal/scheduler"
)

// Tray status lines and the mine-now menu labels.
const (
	statusIdle     = "Mining at full speed when free"
	statusPaused   = "Mining paused"
	statusMineNow  = "Mining now — still yielding to your apps"
	statusYielding = "Backing off — your apps come first"

	// statusAlmostFull stands in for the last minute of the idle wait. Naming
	// the remaining seconds would change this label every second; see
	// countdownLabel for why the tray cannot pay that.
	statusAlmostFull = "Full speed in under a minute"

	labelMineNow  = "Mine at full speed now"
	labelMineAuto = "Return to automatic (wait for idle)"

	// Short forms for the dashboard footer, which shares its row with the
	// kindness control and has no room for the tray's fuller wording.
	labelPause         = "Pause mining"
	labelResume        = "Resume mining"
	labelMineNowShort  = "Skip the wait"
	labelMineAutoShort = "Wait for idle"

	// labelKeepPaused is the pause button while the scheduler has already
	// stood the miner down on its own: pressing it converts the automatic
	// pause into a manual one. "Pause mining" there would contradict the
	// header saying the miner is not running.
	labelKeepPaused = "Keep paused"

	// statusStandby is every status line for an automatic pause. It
	// is deliberately not "Paused" — that word is reserved for the user's own
	// pause, so the two states can never be confused.
	statusStandby = "Standing by — %s"
)

// countdownLabel renders the remaining wait before mining ramps to full speed,
// for the tray.
//
// It is deliberately coarse — never a ticking seconds display. Fyne 2.5.3
// cannot refresh a single menu item, so any change to this string re-applies
// the whole menu: a D-Bus teardown and rebuild of every item, run on the GLFW
// main thread that also dispatches window input, and one that leaks a goroutine
// per item inside Fyne. A per-second label here made that happen every second
// for as long as the app was running. The dashboard still counts down in
// seconds (see formatCountdown) because repainting a canvas.Text is free; the
// tray cannot afford the same thing.
//
// secs is the seconds remaining; ok is false when no countdown applies, which
// covers a disabled gate, a system without idle detection, and the case where
// the user is already idle.
func countdownLabel(secs int, ok bool) string {
	if !ok {
		return lang.L(statusIdle)
	}
	mins := (secs + 59) / 60
	if mins <= 1 {
		return lang.L(statusAlmostFull)
	}
	return fmt.Sprintf(lang.L("Full speed in ~%dm"), mins)
}

// trayStatusLine renders the tray's first line: what the miner is doing and why.
//
// The "why" matters more than it looks. A user who can't tell why their machine
// feels different is liable to uninstall the miner rather than investigate, so
// the line always says whether mining is backing off for them.
func trayStatusLine(countdown func() (int, bool), override scheduler.Override, state scheduler.State, reason string) string {
	// A full stop the scheduler chose reads as standby whatever override is
	// active: "backing off for your apps" would be a lie when the cause is
	// heat or battery, and "paused" belongs to the user alone.
	if override != scheduler.OverridePause && state == scheduler.StatePaused && reason != "" {
		return fmt.Sprintf(lang.L(statusStandby), reasonText(reason))
	}
	switch override {
	case scheduler.OverridePause:
		return lang.L(statusPaused)
	case scheduler.OverrideMine:
		// Mining on request still throttles under load — say so, otherwise the
		// throttling looks like the toggle failed.
		if state != scheduler.StateFull {
			return lang.L(statusYielding)
		}
		return lang.L(statusMineNow)
	}
	if state != scheduler.StateFull && reason != scheduler.ReasonWaitingForIdle && reason != "" {
		return lang.L(statusYielding)
	}
	return countdownLabel(countdown())
}
