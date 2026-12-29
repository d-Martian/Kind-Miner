package gui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/core"
	"github.com/d-Martian/Kind-Miner/internal/hub"
	"strings"
	"testing"

	"github.com/d-Martian/Kind-Miner/internal/kindness"
	"github.com/d-Martian/Kind-Miner/internal/scheduler"
)

// The header exists to answer one question — "am I mining?" — and a live run
// showed it failing: "Paused" beside a "Pause mining" button, with a green
// Connected tile, is three answers at once. These tests pin the contract that
// resolved it: "Paused" belongs to the user's own pause alone, an automatic
// stop says "Standing by" and promises to return, and the button never offers
// to pause a miner that is already stopped.

func noCountdown() (int, bool) { return 0, false }

func TestStatusSummaryAnswersAmIMining(t *testing.T) {
	polite := kindness.Get(kindness.Polite)

	tests := []struct {
		name       string
		state      scheduler.State
		reason     string
		override   scheduler.Override
		wantPrefix string
		wantWords  []string
	}{
		{
			name:       "manual pause is Paused, and says how it ends",
			state:      scheduler.StatePaused,
			reason:     "manual pause",
			override:   scheduler.OverridePause,
			wantPrefix: "Paused",
			wantWords:  []string{"resume"},
		},
		{
			name:       "an automatic stop is Standing by, never Paused",
			state:      scheduler.StatePaused,
			reason:     "waiting for the CPU to cool (88°C)",
			wantPrefix: "Standing by",
			wantWords:  []string{"cool", "resumes on its own"},
		},
		{
			name:       "battery standby carries its reason",
			state:      scheduler.StatePaused,
			reason:     "running on battery",
			wantPrefix: "Standing by",
			wantWords:  []string{"battery"},
		},
		{
			name:       "mining says so, with the preset",
			state:      scheduler.StateFull,
			wantPrefix: "Mining",
			wantWords:  []string{"Polite"},
		},
		{
			name:       "stepping aside is still mining",
			state:      scheduler.StateReduced,
			reason:     "system CPU 55%",
			wantPrefix: "Mining",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, _ := statusSummary(tt.state, tt.reason, false, tt.override, polite, noCountdown, coreCounts{})
			if !strings.HasPrefix(text, tt.wantPrefix) {
				t.Fatalf("summary = %q, want prefix %q", text, tt.wantPrefix)
			}
			for _, w := range tt.wantWords {
				if !strings.Contains(text, w) {
					t.Errorf("summary = %q, want it to mention %q", text, w)
				}
			}
			// The word Paused is reserved: an automatic stop must never use
			// it, or the two states blur back together.
			if tt.override != scheduler.OverridePause && strings.Contains(text, "Paused") {
				t.Errorf("summary = %q uses \"Paused\" for a stop the user did not ask for", text)
			}
		})
	}
}

func TestPauseLabelNeverContradictsTheHeader(t *testing.T) {
	tests := []struct {
		name     string
		override scheduler.Override
		paused   bool
		want     string
	}{
		{"mining offers to pause", scheduler.OverrideNone, false, labelPause},
		{"manual pause offers to resume", scheduler.OverridePause, true, labelResume},
		// The live-run contradiction: standing by must not offer "Pause
		// mining" — the honest action is making the pause stick.
		{"standby offers to keep the pause", scheduler.OverrideNone, true, labelKeepPaused},
		{"mine-now while standing by, likewise", scheduler.OverrideMine, true, labelKeepPaused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pauseLabel(tt.override, tt.paused); got != tt.want {
				t.Errorf("pauseLabel(%v, %v) = %q, want %q", tt.override, tt.paused, got, tt.want)
			}
		})
	}
}

func TestHeldIsAmberAndSaysWhy(t *testing.T) {
	polite := kindness.Get(kindness.Polite)
	text, tint := statusSummary(scheduler.StatePaused, "p2pool has no peers", true, scheduler.OverrideNone, polite, noCountdown, coreCounts{})
	if tint != colorWarn {
		t.Errorf("tint = %v, want amber", tint)
	}
	if !strings.Contains(text, "p2pool has no peers") || !strings.Contains(text, "resumes when it clears") {
		t.Errorf("text = %q, want the reason and how it ends", text)
	}
	if icon := trayIcon(scheduler.StatePaused, true); icon != resWarning {
		t.Errorf("held tray icon = %v, want the amber-badged one", icon.Name())
	}
	if icon := trayIcon(scheduler.StatePaused, false); icon != resPaused {
		t.Errorf("an ordinary stand-down got %v", icon.Name())
	}
}

func TestHouseholdLine(t *testing.T) {
	tests := []struct {
		name    string
		workers []hub.Worker
		want    string
	}{
		// Nobody connected yet is unknown, not "0 devices".
		{"no devices yet", nil, emDash},
		{"one device", []hub.Worker{{Hashrate: 900}}, "1 device · " + formatHashrate(900)},
		{"the household adds up", []hub.Worker{{Hashrate: 900}, {Hashrate: 3100}}, "2 devices · " + formatHashrate(4000)},
	}
	for _, tt := range tests {
		if got := householdLine(tt.workers); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// While the user is here the miner deliberately runs on fewer cores at the
// Ghost ceiling. Saying so — and when it changes — is what keeps a lower
// hashrate than a dedicated miner's from reading as a fault.
func TestStatusSummaryExplainsMiningGently(t *testing.T) {
	balanced := kindness.Get(kindness.Balanced)
	countdown := func() (int, bool) { return 272, true }
	tests := []struct {
		name      string
		cores     coreCounts
		countdown func() (int, bool)
		want      string
	}{
		{"names the cores and when all of them are used", coreCounts{here: 8, away: 12}, countdown,
			"Mining gently on 8 of 12 cores · all 12 at Balanced in ~5m"},
		{"without a countdown still names the cores", coreCounts{here: 8, away: 12}, noCountdown,
			"Mining gently on 8 of 12 cores while you're here · Balanced"},
		{"unknown layouts keep the plain wording", coreCounts{}, countdown,
			"Mining gently · full Balanced kindness in ~5m"},
		{"one layout for both says nothing about cores", coreCounts{here: 12, away: 12}, noCountdown,
			"Mining gently · Balanced"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, _ := statusSummary(scheduler.StateReduced, scheduler.ReasonWaitingForIdle, false, scheduler.OverrideNone, balanced, tt.countdown, tt.cores)
			if text != tt.want {
				t.Errorf("summary = %q\n want %q", text, tt.want)
			}
		})
	}
}

func TestSkipWaitShown(t *testing.T) {
	cases := []struct {
		name     string
		override scheduler.Override
		waiting  bool
		want     bool
	}{
		{"while the wait for idle holds mining back", scheduler.OverrideNone, true, true},
		{"once skipped, so it can be undone", scheduler.OverrideMine, false, true},
		{"not when there is no wait: Full, or you are away", scheduler.OverrideNone, false, false},
		{"not while paused", scheduler.OverridePause, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := skipWaitShown(c.override, c.waiting); got != c.want {
				t.Errorf("skipWaitShown = %v, want %v", got, c.want)
			}
		})
	}
}

func TestPowerTileLeavesWhenTheCounterIsUnreadable(t *testing.T) {
	test.NewApp().Settings().SetTheme(kindTheme{})
	d := &dashboard{
		hash: newStatTile("a"), income: newStatTile("b"), power: newStatTile("c"), link: newStatTile("d"),
	}
	d.tiles = container.NewGridWithColumns(4, d.hash.Object(), d.income.Object(), d.power.Object(), d.link.Object())

	d.showPowerTile(false)
	if d.power.Object().Visible() {
		t.Error("the power tile stays with no readable counter")
	}
	d.tiles.Resize(fyne.NewSize(600, 80))
	if w := d.hash.Object().Size().Width; w < 190 {
		t.Errorf("the other tiles did not widen into the space: %v wide", w)
	}

	d.showPowerTile(true)
	if !d.power.Object().Visible() {
		t.Error("the power tile does not come back once the counter reads")
	}
}

func TestHashTileCaption(t *testing.T) {
	tests := []struct {
		name   string
		paused bool
		reason string
		want   string
	}{
		{name: "mining shows the plain caption", want: hashTileLabel},
		{name: "waiting for P2Pool says so beside the zero", paused: true, reason: scheduler.ReasonP2PoolSyncing, want: hashTileSyncingLabel},
		{name: "any other stop leaves the explaining to the header", paused: true, reason: "running on battery", want: hashTileLabel},
		{name: "the user's pause is not a wait for P2Pool", paused: true, reason: "manual pause", want: hashTileLabel},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := hashTileCaption(tt.paused, tt.reason); got != tt.want {
				t.Errorf("caption = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatusSummaryWaitsForP2PoolWithoutAlarm(t *testing.T) {
	// It ends by itself and needs nothing from the user, so it reads like heat
	// or a busy machine, not like a hold.
	text, tint := statusSummary(scheduler.StatePaused, scheduler.ReasonP2PoolSyncing, false, scheduler.OverrideNone,
		kindness.Get(kindness.Polite), func() (int, bool) { return 0, false }, coreCounts{})
	if !strings.HasPrefix(text, "Standing by") || !strings.Contains(text, "P2Pool is syncing") || !strings.Contains(text, "resumes on its own") {
		t.Errorf("status = %q; want it standing by for P2Pool, resuming on its own", text)
	}
	if tint == colorWarn {
		t.Error("waiting for P2Pool is tinted as a fault")
	}
}

func TestStartupNoteTakesTheBlurbsPlace(t *testing.T) {
	test.NewApp()
	for _, shown := range []bool{false, true} {
		u := &uiApp{sup: core.New(config.Defaults())}
		u.startupNote = widget.NewLabel("Still waiting: the node answers slowly.")
		u.noteShown = shown
		u.progressScreen(core.StepStartP2Pool)
		if u.startupBlurb == nil {
			t.Fatal("progressScreen did not record its blurb for the note to stand in for")
		}
		if got := u.startupBlurb.Visible(); got == shown {
			t.Errorf("note shown %v: blurb visible %v; want only one of them", shown, got)
		}
	}
}
