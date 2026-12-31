package gui

import (
	"fyne.io/fyne/v2/lang"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"

	"github.com/d-Martian/Kind-Miner/internal/kindness"
)

// fyneTray renders through Fyne's own tray, used where kind-miner cannot run
// systray itself (macOS and Windows, whose trays hang off the native event
// loop Fyne owns). Fyne cannot change one item: every change re-applies the
// whole menu — rebuilt item by item, and closed if it was open — and that is
// still true of Fyne 2.8. So the numbers are rate-limited and the controls
// are not; see shouldReapplyMenu.
type fyneTray struct {
	u    *uiApp
	desk desktop.App
	menu *fyne.Menu

	status, hashrate, income, uptime, shares, reward *fyne.MenuItem
	payouts, pause, mineNow                          *fyne.MenuItem
	kind, update, open, settings                     *fyne.MenuItem
	kindItems                                        []*fyne.MenuItem

	lastKey  trayMenuKey
	lastAt   time.Time
	lastIcon fyne.Resource
}

func newFyneTray(u *uiApp, desk desktop.App) *fyneTray {
	t := &fyneTray{u: u, desk: desk}
	t.status = disabledItem(lang.L(statusIdle))
	t.hashrate = disabledItem(formatRates(rates{}))
	t.income = disabledItem("≈ " + emDash + " XMR/month")
	t.uptime = disabledItem(lang.L(uptimePrefix) + emDash)
	t.shares = disabledItem(lang.L(sharesPrefix) + emDash)
	t.reward = disabledItem(lang.L(rewardEstimating))
	t.payouts = fyne.NewMenuItem(lang.L(payoutsMenuLabel), nil)
	t.payouts.ChildMenu = payoutsMenu(payoutLines(nil, time.Now()))
	t.pause = fyne.NewMenuItem(lang.L(labelPauseMenu), nil)
	t.pause.ChildMenu = t.snoozeMenu()
	t.mineNow = fyne.NewMenuItem(lang.L(labelMineNow), u.onMineNowToggle)

	current := u.sup.Config().Kindness
	var kinds []*fyne.MenuItem
	for _, preset := range kindness.All() {
		level := preset.Level
		item := fyne.NewMenuItem(kindnessItemLabel(preset), func() { u.setKindness(level) })
		item.Checked = level == current
		kinds = append(kinds, item)
	}
	t.kindItems = kinds
	t.kind = fyne.NewMenuItem(lang.L("Kindness"), nil)
	t.kind.ChildMenu = fyne.NewMenu("", kinds...)
	t.update = fyne.NewMenuItem(lang.L(updateButton), u.showUpdate)
	t.open = fyne.NewMenuItem(lang.L("Open kind-miner"), u.showWindow)
	t.settings = fyne.NewMenuItem(lang.L("Settings"), u.onSettings)

	t.menu = fyne.NewMenu("kind-miner", t.items(false)...)
	desk.SetSystemTrayMenu(t.menu) // Fyne appends a Quit item automatically
	desk.SetSystemTrayIcon(resMining)
	t.lastIcon, t.lastAt = resMining, time.Now()
	return t
}

// items is the menu, with the update item when a newer release is out. A
// Fyne menu item cannot be hidden, so it is left out instead; the menu is
// re-applied whole on any change in any case.
func (t *fyneTray) items(withUpdate bool) []*fyne.MenuItem {
	items := []*fyne.MenuItem{
		t.status, t.hashrate, t.income, t.uptime, t.shares, t.reward, t.payouts,
		fyne.NewMenuItemSeparator(),
		t.kind, t.mineNow, t.pause,
		fyne.NewMenuItemSeparator(),
	}
	if withUpdate {
		items = append(items, t.update)
	}
	return append(items, t.open, t.settings)
}

func (t *fyneTray) snoozeMenu() *fyne.Menu {
	var items []*fyne.MenuItem
	for _, s := range t.u.snoozes() {
		until := s.until
		items = append(items, fyne.NewMenuItem(s.label, func() { t.u.snoozeUntil(until) }))
	}
	return fyne.NewMenu("", items...)
}

func (t *fyneTray) render(v trayView) {
	// Setting the icon re-encodes it and hands it to the main thread, so an
	// unchanged icon is not re-sent.
	if v.icon != t.lastIcon {
		t.lastIcon = v.icon
		t.desk.SetSystemTrayIcon(v.icon)
	}
	toggle := v.pauseLabel
	if v.paused {
		toggle = lang.L(labelResume)
	}
	key := trayMenuKey{
		controls: v.status + "\x00" + toggle + "\x00" + v.mineNowLabel + "\x00" + string(v.kindness) + "\x00" + v.update,
		stats: v.hashrate + "\x00" + v.income + "\x00" + v.uptime + "\x00" + v.shares + "\x00" + v.reward +
			"\x00" + strings.Join(v.payouts, "\x00"),
	}
	now := time.Now()
	if !shouldReapplyMenu(key, t.lastKey, now.Sub(t.lastAt)) {
		return
	}
	t.lastKey, t.lastAt = key, now

	setItem(t.status, v.status)
	setItem(t.hashrate, v.hashrate)
	setItem(t.income, v.income)
	setItem(t.uptime, lang.L(uptimePrefix)+v.uptime)
	setItem(t.shares, lang.L(sharesPrefix)+v.shares)
	setItem(t.reward, v.reward)
	t.payouts.ChildMenu = payoutsMenu(v.payouts)
	t.setToggle(v)
	setItem(t.mineNow, v.mineNowLabel)
	for i, item := range t.kindItems {
		if i < len(kindness.Order) {
			item.Checked = kindness.Order[i] == v.kindness
		}
	}
	if v.update != "" {
		t.update.Label = v.update
	}
	t.menu.Items = t.items(v.update != "")
	t.desk.SetSystemTrayMenu(t.menu) // re-apply to reflect the new labels
}

// setToggle shapes the pause item: a submenu of snoozes while mining, a
// single "Resume mining" while the user has paused.
func (t *fyneTray) setToggle(v trayView) {
	if v.paused {
		t.pause.Label = lang.L(labelResume)
		t.pause.ChildMenu = nil
		t.pause.Action = t.u.onToggle
		return
	}
	t.pause.Label = v.pauseLabel
	t.pause.Action = nil
	if t.pause.ChildMenu == nil {
		t.pause.ChildMenu = t.snoozeMenu()
	}
}

func (t *fyneTray) stop() {}

// trayStatsInterval is how often the Fyne tray may re-apply for the numbers
// alone.
const trayStatsInterval = 30 * time.Second

// trayMenuKey is the rendered text of the dynamic tray items, split by how
// urgently a change must reach the screen.
type trayMenuKey struct {
	// controls is the text that answers "what did my click just do" — the
	// status line and the labels of the items that act. It must never lag.
	controls string
	// stats is the live readout beside them. It moves on its own every tick
	// whether or not anyone is looking at the menu.
	stats string
}

// shouldReapplyMenu decides whether the Fyne tray re-applies its menu. A
// re-apply rebuilds every item over D-Bus on the GLFW main thread that also
// dispatches window input, and the hashrate alone changed every second — so
// the numbers are rate-limited and the controls are not. A user who clicks
// "Pause" sees the label change immediately, while the hashrate ticking
// underneath cannot drag the whole menu along with it.
func shouldReapplyMenu(cur, prev trayMenuKey, since time.Duration) bool {
	if cur.controls != prev.controls {
		return true
	}
	if cur.stats == prev.stats {
		return false
	}
	return since >= trayStatsInterval
}
