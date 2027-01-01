package gui

import (
	"errors"
	"fmt"
	"fyne.io/fyne/v2/lang"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/core"
	"github.com/d-Martian/Kind-Miner/internal/engine"
	"github.com/d-Martian/Kind-Miner/internal/hub"
	"github.com/d-Martian/Kind-Miner/internal/kindness"
	"github.com/d-Martian/Kind-Miner/internal/monitor"
	"github.com/d-Martian/Kind-Miner/internal/scheduler"
	"github.com/d-Martian/Kind-Miner/internal/stats"
)

// The dashboard: what the miner is doing, what it has earned, and — the part
// that matters most — a live picture of it getting out of the user's way.

// hashrateWindow is the averaging window for the headline hashrate. Short
// enough to move when the miner throttles, long enough not to flicker.
const hashrateWindow = 5 * time.Second

// dashboard holds the live widgets so refresh can update them in place rather
// than rebuilding the screen every second.
type dashboard struct {
	u *uiApp

	pill   *statusPill
	uptime *canvas.Text
	// update opens the upgrade steps, on a row of its own under the header,
	// shown only while a newer release is out.
	update *widget.Button

	hash   *statTile
	income *statTile
	power  *statTile
	link   *statTile
	// tiles is the row of stat tiles, kept so the power tile can leave it.
	tiles *fyne.Container

	hashDetail   *kvList
	incomeDetail *kvList
	powerDetail  *kvList
	linkDetail   *kvList

	chart    *chart
	totalNow *canvas.Text
	backoff  *canvas.Text

	pause   *widget.Button
	mineNow *widget.Button
	// The legend entries for the two dotted lines, shown only while their
	// line is drawn.
	legendCeiling, legendTemp *fyne.Container
	kindness                  *widget.RadioGroup

	// room is the window height the open details took, to give back.
	room detailsRoom

	object fyne.CanvasObject
}

func (u *uiApp) newDashboard() *dashboard {
	d := &dashboard{u: u}
	header := d.newHeader()
	tiles := d.newTiles()
	details := d.newDetails()
	plot := d.newPlot()
	footer := d.newFooter()

	body := container.NewBorder(
		container.NewVBox(header, d.update, tiles),
		container.NewVBox(details, footer),
		nil, nil,
		plot,
	)
	d.object = container.NewPadded(body)
	return d
}

// newHeader is the top row: the status pill, then uptime and Settings.
func (d *dashboard) newHeader() fyne.CanvasObject {
	d.pill = newStatusPill()
	d.uptime = canvas.NewText("", colorMuted)
	d.uptime.TextSize = textSize(11)
	d.uptime.TextStyle = fyne.TextStyle{Monospace: true}

	settings := widget.NewButton(lang.L("Settings"), d.u.onSettings)
	settings.Importance = widget.LowImportance

	// As quiet as Settings, but not beside it: next to the longest reasons for
	// not mining it made the window wider than 760, in English too. The chart
	// can spare a row's height for the few days a release is news.
	d.update = widget.NewButtonWithIcon(lang.L(updateButton), theme.DownloadIcon(), d.u.showUpdate)
	d.update.Importance = widget.LowImportance
	d.update.Hide()

	return container.NewBorder(nil, nil,
		d.pill.Object(),
		container.NewHBox(d.uptime, settings),
	)
}

// newTiles is the row of four headline figures.
func (d *dashboard) newTiles() fyne.CanvasObject {
	d.hash = newStatTile(lang.L(hashTileLabel))
	d.income = newStatTile(lang.L("Est. XMR / day"))
	d.power = newStatTile(lang.L("Miner power"))
	d.link = newStatTile(lang.L("Node · pool"))
	d.tiles = container.NewGridWithColumns(4,
		d.hash.Object(), d.income.Object(), d.power.Object(), d.link.Object())
	return d.tiles
}

// newDetails is the figures behind each tile.
//
// The design puts this detail in hover tooltips. Fyne 2.5.3 has no tooltip,
// and dropping the numbers would lose the part that lets someone check the
// headline figures — so they live in an accordion under the tiles instead,
// one section per tile.
func (d *dashboard) newDetails() fyne.CanvasObject {
	d.hashDetail = newKVList().
		Add(lang.L("60s average"), emDash).
		Add(lang.L("30 min"), emDash).
		Add("24 h", emDash).
		Add(lang.L("Peak"), emDash).
		Add(lang.L("Threads"), emDash)
	d.incomeDetail = newKVList().
		Add(lang.L("Est. per week"), emDash).
		Add(lang.L("Est. per month"), emDash).
		Add(lang.L("Network hashrate"), emDash).
		Add(lang.L("Difficulty"), emDash).
		Add(lang.L("Your share of the next block"), emDash)
	d.powerDetail = newKVList().
		Add(lang.L("Whole package"), emDash).
		Add(lang.L("Efficiency"), emDash).
		Add(lang.L("CPU temperature"), emDash)
	d.linkDetail = newKVList().
		Add(lang.L("Node"), emDash).
		Add(lang.L(WiFiPowerSaveKey), emDash).
		Add(lang.L("P2Pool chain"), emDash).
		Add(lang.L("Shares found"), emDash).
		Add(lang.L("You land a share"), emDash).
		Add(lang.L("Time in the payout window"), emDash).
		Add(lang.L("Next reward"), emDash)

	// One collapsed row rather than four, so the chart keeps the height it
	// needs — it is the reason this window exists.
	//
	// Two columns rather than four: a collapsed accordion still contributes its
	// content's minimum width, and Fyne sizes the window to that. Four columns
	// of key/value rows set a floor well past the window's own default, so the
	// dashboard opened wider than it was designed for however it was resized.
	return newDisclosure(lang.L("Details"),
		container.NewGridWithColumns(2,
			detailColumn(lang.L("Hashrate"), d.hashDetail),
			detailColumn(lang.L("Earnings"), d.incomeDetail),
			detailColumn(lang.L("Power"), d.powerDetail),
			detailColumn(lang.L("Connection"), d.linkDetail),
		), d.onDetails)
}

// newPlot is the chart under its legend.
func (d *dashboard) newPlot() fyne.CanvasObject {
	d.chart = newChart()
	d.totalNow = canvas.NewText("", colorMuted)
	d.totalNow.TextSize = textSize(11)
	d.totalNow.TextStyle = fyne.TextStyle{Monospace: true}
	d.backoff = canvas.NewText("", colorMuted)
	d.backoff.TextSize = textSize(11)

	// The two dotted lines get dotted swatches: a solid one for the ceiling
	// pointed at the chart's gridlines, and the temperature line was in the
	// chart with no entry here at all.
	d.legendCeiling = container.NewHBox(legendDots(withAlpha(colorMuted, 0x80)), legendText(lang.L("Kindness ceiling")))
	d.legendTemp = container.NewHBox(legendDots(withAlpha(colorWarn, 0xaa)), legendText(lang.L("CPU °C")))
	legend := container.NewBorder(nil, nil,
		container.NewHBox(
			legendSwatch(colorMuted), legendText(lang.L("Everything else")),
			legendSwatch(colorAccent), legendText("kind-miner"),
			d.legendCeiling, d.legendTemp,
		),
		container.NewHBox(d.totalNow, d.backoff),
	)

	return container.NewBorder(legend, nil, nil, nil, d.chart.Object())
}

// newFooter is the controls: the kindness presets, then pause and mine-now.
func (d *dashboard) newFooter() fyne.CanvasObject {
	u := d.u
	// Short labels here: the tray has the room for the fuller wording.
	d.pause = widget.NewButton(lang.L(labelPause), u.onToggle)
	d.mineNow = widget.NewButton(lang.L(labelMineNowShort), u.onMineNowToggle)

	d.kindness = widget.NewRadioGroup(kindness.Labels(), func(label string) {
		level, ok := kindness.ByLabel(label)
		if !ok {
			return
		}
		u.setKindness(level)
	})
	d.kindness.Horizontal = true
	d.kindness.Selected = kindness.Get(u.sup.Config().Kindness).Label

	left := container.NewHBox(d.pause, d.mineNow)
	if !u.hasTray {
		// Without a tray, the tray's Quit has nowhere to live — and closing
		// the window only tucks kind-miner away — so the window carries it.
		left.Add(widget.NewButton(lang.L("Quit"), u.confirmQuit))
	}
	// Two rows, not one: at the body text size people can read, the buttons
	// and the four presets no longer fit side by side in the window, and
	// squeezed together they drew over each other.
	return container.NewVBox(
		container.NewHBox(sectionLabel(lang.L("Kindness")), d.kindness),
		left,
	)
}

// showPowerTile keeps the power tile only where the package energy counter
// can be read. On most Linux desktops it is root's alone, so the tile sat at
// "—" for good: a headline that never answers is noise, and the details
// panel still says the counter is unreadable. The other tiles widen into
// the space rather than leaving a hole.
func (d *dashboard) showPowerTile(readable bool) {
	if d.power.Object().Visible() == readable {
		return
	}
	setVisible(d.power.Object(), readable)
	cols := 3
	if readable {
		cols = 4
	}
	d.tiles.Layout = layout.NewGridLayoutWithColumns(cols)
	d.tiles.Refresh()
}

// skipWaitShown is whether the skip-the-wait button belongs on screen: while
// the wait for idle is holding mining back, or once skipped, so it can be
// undone. Anywhere else — Full, which never waits; a user already away — it
// read as "Mine now" on a machine that was mining.
func skipWaitShown(override scheduler.Override, waiting bool) bool {
	return waiting || override == scheduler.OverrideMine
}

// setVisible shows or hides o, touching it only on a change.
func setVisible(o fyne.CanvasObject, show bool) {
	if o.Visible() == show {
		return
	}
	if show {
		o.Show()
	} else {
		o.Hide()
	}
}

// offerUpdate shows or hides the row that opens the upgrade steps. The tiles
// and the chart move to make room for it, and showing an item does not by
// itself lay out what is around it.
func (d *dashboard) offerUpdate(show bool) {
	if d.update.Visible() == show {
		return
	}
	setVisible(d.update, show)
	d.object.Refresh()
}

// detailColumn heads one group of the details panel, so a value can be found
// without reading all four columns.
func detailColumn(title string, list *kvList) fyne.CanvasObject {
	return container.NewVBox(sectionLabel(title), list.Object())
}

func legendText(s string) fyne.CanvasObject {
	t := canvas.NewText(s, colorMuted)
	t.TextSize = textSize(11)
	return t
}

// refresh pulls the current state and updates every live field. It runs once a
// second, so it must not allocate heavily or block.
func (d *dashboard) refresh() {
	sched := d.u.sup.Scheduler()
	xmrig := d.u.sup.XMRig()
	if sched == nil || xmrig == nil {
		return
	}
	cfg := d.u.sup.Config()
	history := sched.History()
	state, reason := sched.CurrentState()
	override := sched.Override()
	preset := sched.Preset()
	paused := state == scheduler.StatePaused

	d.refreshStatus(sched, state, reason, override, preset)
	d.refreshHashrate(history, sched, xmrig, paused, reason)
	d.refreshEarnings(history)
	d.refreshPower(history)
	d.refreshConnection(cfg)
	d.refreshChart(history, cfg, sched.Ceiling(), paused)

	_, offered := d.u.offer()
	d.offerUpdate(offered)

	d.pause.SetText(pauseLabel(override, paused))
	_, waiting := sched.IdleCountdown()
	setVisible(d.mineNow, skipWaitShown(override, waiting))
	if override == scheduler.OverrideMine {
		d.mineNow.SetText(lang.L(labelMineAutoShort))
	} else {
		d.mineNow.SetText(lang.L(labelMineNowShort))
	}
	if label := preset.Label; d.kindness.Selected != label {
		d.kindness.Selected = label
		d.kindness.Refresh()
	}
}

func (d *dashboard) refreshStatus(sched *scheduler.Scheduler, state scheduler.State, reason string, override scheduler.Override, preset kindness.Preset) {
	_, held := sched.Held()
	var cores coreCounts
	if here, away, ok := sched.LayoutSizes(); ok {
		cores = coreCounts{here: here, away: away}
	}
	text, tint := statusSummary(state, reason, held, override, preset, sched.IdleCountdown, cores)
	if until, paused := sched.PausedUntil(); paused && !until.IsZero() {
		// A snooze from the tray ends by itself; saying when is the difference
		// between "paused" and "forgotten".
		text = fmt.Sprintf(lang.L("%s — resumes on its own"), pausedStatus(until, time.Now()))
	}
	d.pill.Set(text, tint)

	if up, ok := d.u.sup.Uptime(); ok {
		setText(d.uptime, fmt.Sprintf(lang.L("up %s"), formatUptime(up)))
	}
}

// statusSummary renders the headline: what the miner is doing, and under which
// preset. When mining is held back, saying why is the whole point — a user who
// cannot tell why their machine feels different tends to uninstall rather than
// investigate.
//
// The one word "Paused" is reserved for the user's own pause. When the
// scheduler stood the miner down itself it says "Standing by" instead, because
// a live run showed what "Paused" does next to a "Pause mining" button: the
// header and the controls contradict each other, and the user cannot tell
// whether they are mining, or ever will be again. Standing by is a promise —
// this is temporary, and the miner comes back on its own.
//
// A hold is still standing by — it lifts itself when the fault clears — but in
// amber, because unlike heat or a busy machine the user may be the one who has
// to fix it.
// coreCounts are the miner's two layouts, by size: the cores it mines on while
// the user is here, and once they are away. Zero means unknown.
type coreCounts struct{ here, away int }

func statusSummary(state scheduler.State, reason string, held bool, override scheduler.Override, preset kindness.Preset, countdown func() (int, bool), cores coreCounts) (string, color.Color) {
	switch {
	case override == scheduler.OverridePause:
		return lang.L("Paused — nothing runs until you resume"), colorMuted
	case held:
		return fmt.Sprintf(lang.L("Standing by · %s · resumes when it clears"), reasonText(reason)), colorWarn
	case state == scheduler.StatePaused && reason != "":
		return fmt.Sprintf(lang.L("Standing by · %s · resumes on its own"), reasonText(reason)), colorAccent
	case state == scheduler.StatePaused:
		return lang.L("Standing by"), colorAccent
	case reason == scheduler.ReasonWaitingForIdle:
		// The lower hashrate while someone is here is the design, not a fault;
		// saying where it is mining and when that changes is what keeps it
		// from reading as broken next to a dedicated miner.
		secs, counting := countdown()
		if cores.here > 0 && cores.here < cores.away {
			if counting {
				return fmt.Sprintf(lang.L(statusGentleCoresCountdown), cores.here, cores.away, cores.away, preset.Label, formatCountdown(secs)), colorAccent
			}
			return fmt.Sprintf(lang.L(statusGentleCores), cores.here, cores.away, preset.Label), colorAccent
		}
		if counting {
			return fmt.Sprintf(lang.L("Mining gently · full %s kindness in %s"), preset.Label, formatCountdown(secs)), colorAccent
		}
		return fmt.Sprintf(lang.L("Mining gently · %s"), preset.Label), colorAccent
	case state == scheduler.StateFull:
		return fmt.Sprintf(lang.L("Mining · %s"), preset.Label), colorOK
	default:
		return fmt.Sprintf(lang.L("Mining, stepping aside · %s"), preset.Label), colorAccent
	}
}

// pauseLabel names what pressing the pause button will actually do, given
// where the miner already is. Offering "Pause mining" under a header that says
// the miner is paused was the contradiction that made the live dashboard
// unreadable — when the scheduler has stood the miner down on its own, the
// button's real effect is to make that pause stick until resumed, so that is
// what it says.
func pauseLabel(override scheduler.Override, paused bool) string {
	switch {
	case override == scheduler.OverridePause:
		return lang.L(labelResume)
	case paused:
		return lang.L(labelKeepPaused)
	default:
		return lang.L(labelPause)
	}
}

// hashTileCaption is the hashrate tile's caption. While mining waits for
// P2Pool it names that wait, beside the zero it explains.
func hashTileCaption(paused bool, reason string) (string, color.Color) {
	if paused && reason == scheduler.ReasonP2PoolSyncing {
		return lang.L(hashTileSyncingLabel), colorAccent
	}
	return lang.L(hashTileLabel), colorMuted
}

func (d *dashboard) refreshHashrate(history []stats.Sample, sched *scheduler.Scheduler, xmrig *engine.XMRig, paused bool, reason string) {
	d.hash.SetLabel(hashTileCaption(paused, reason))
	if paused {
		// A suspended miner is doing exactly zero work. The dash means "no
		// reading", which is a different claim — and next to a paused header
		// it left "am I mining?" without a number for an answer.
		d.hash.Set("0", "H/s")
	} else {
		live := xmrig.Hashrate()
		if mean, ok := stats.Mean(history, hashrateWindow, stats.Hashrate); ok && mean > 0 {
			live = mean
		}
		value, unit := hashrateParts(live)
		d.hash.Set(value, unit)
	}

	if mean, ok := stats.Mean(history, time.Minute, stats.Hashrate); ok {
		d.hashDetail.Set(lang.L("60s average"), formatHashrate(mean))
	}
	r := currentRates(history, sched.Ledger(), time.Now())
	d.hashDetail.Set(lang.L("30 min"), rateOrDash(r.m30, r.m30OK))
	d.hashDetail.Set("24 h", rateOrDash(r.d24, r.d24OK))
	if peak, ok := stats.Peak(history, stats.Hashrate); ok {
		d.hashDetail.Set(lang.L("Peak"), formatHashrate(peak))
	}
	active, total := sched.ActiveThreads()
	d.hashDetail.Set(lang.L("Threads"), fmt.Sprintf(lang.L("%d of %d"), active, total))
}

func (d *dashboard) refreshEarnings(history []stats.Sample) {
	st, ok := d.u.sup.PoolStats()
	if !ok {
		if d.u.sup.P2Pool() == nil && !d.u.sup.Hubbed() {
			d.income.Set(emDash, "")
		}
		return
	}
	// The income estimate uses the longest average the ledger can vouch for:
	// a five-second hashrate would make the figure jump every time the miner
	// stepped aside, implying the day's earnings had changed when only the
	// moment had.
	var ledger *stats.Ledger
	if sched := d.u.sup.Scheduler(); sched != nil {
		ledger = sched.Ledger()
	}
	hashrate, ok := currentRates(history, ledger, time.Now()).longest()
	if !ok || hashrate <= 0 {
		hashrate = float64(st.MinerHashrate15m)
	}

	if perDay, ok := st.EstimatedXMRPerDay(hashrate); ok {
		d.income.Set(formatXMR(perDay, 5), "")
		d.incomeDetail.Set(lang.L("Est. per week"), formatXMR(perDay*7, 4)+" XMR")
	}
	if perMonth, ok := st.EstimatedXMRPerMonth(hashrate); ok {
		d.incomeDetail.Set(lang.L("Est. per month"), formatXMR(perMonth, monthlyDecimals([]float64{perMonth}))+" XMR")
	}
	if netHR, ok := st.NetworkHashrate(); ok {
		d.incomeDetail.Set(lang.L("Network hashrate"), formatHashrate(netHR))
	}
	if st.NetworkDifficulty > 0 {
		d.incomeDetail.Set(lang.L("Difficulty"), formatBigNumber(float64(st.NetworkDifficulty)))
	}
	if st.RewardSharePercent > 0 {
		d.incomeDetail.Set(lang.L("Your share of the next block"), fmt.Sprintf("%.3f%%", st.RewardSharePercent))
	}
}

func (d *dashboard) refreshPower(history []stats.Sample) {
	pkg, known := stats.MeanWatts(history, time.Minute)
	minerCPU, _ := stats.Mean(history, time.Minute, stats.MinerCPU)
	otherCPU, _ := stats.Mean(history, time.Minute, stats.OtherCPU)

	minerWatts, minerKnown := monitor.AttributeToMiner(pkg, minerCPU, otherCPU)
	d.showPowerTile(known)
	if known && minerKnown {
		d.power.Set(formatWatts(minerWatts, true), "W")
	} else {
		d.power.Set(emDash, "")
	}
	d.powerDetail.Set(lang.L("Whole package"), func() string {
		if !known {
			return lang.L("counter not readable")
		}
		return formatWatts(pkg, true) + " W"
	}())

	hashrate, _ := stats.Mean(history, time.Minute, stats.Hashrate)
	d.powerDetail.Set(lang.L("Efficiency"), formatEfficiency(hashrate, minerWatts, known && minerKnown))

	if latest, ok := stats.Latest(history); ok {
		d.powerDetail.Set(lang.L("CPU temperature"), formatTemp(latest.TempC))
	}
}

func (d *dashboard) refreshConnection(cfg *config.Config) {
	// Set before the early return below: a sleeping radio stalls the network
	// whoever runs p2pool.
	d.linkDetail.Set(lang.L(WiFiPowerSaveKey), wifiPowerSaveText(d.u.sup.WiFiPowerSave()))

	if d.u.sup.Hubbed() {
		d.refreshHub()
		return
	}

	p2pool := d.u.sup.P2Pool()
	if p2pool == nil {
		// manage_p2pool is off: the user runs p2pool, and all kind-miner can
		// say is where the miner is pointed.
		d.link.SetWords(lang.L("Your p2pool"))
		d.link.SetColor(colorForeground)
		d.linkDetail.Set(lang.L("Node"), core.StratumAddr())
		return
	}
	st, ok := p2pool.Stats()
	// Up is not synced: until it is, the header has the miner standing by for
	// P2Pool, and a green tile beside that would contradict it.
	synced, known := p2pool.Synced()
	ready := p2pool.Ready() && (synced || !known)
	text, tint := connectionTile(ready, d.u.sup.Connection(), st)
	d.link.SetWords(text)
	d.link.SetColor(tint)

	addr, viaTor := d.u.sup.Node()
	if addr != "" {
		if viaTor {
			addr = fmt.Sprintf(lang.L("%s · via Tor"), addr)
		}
		d.linkDetail.Set(lang.L("Node"), addr)
	}
	d.linkDetail.Set(lang.L("P2Pool chain"), cfg.P2PoolChain)

	if !ok {
		return
	}
	d.linkDetail.Set(lang.L("Shares found"), fmt.Sprintf("%d", st.SharesFound))
	d.linkDetail.Set(lang.L("You land a share"), formatShareInterval(st.ShareInterval()))
	if occupancy, ok := st.WindowOccupancy(); ok {
		d.linkDetail.Set(lang.L("Time in the payout window"), formatPercent(occupancy))
	}
	d.linkDetail.Set(lang.L("Next reward"), rewardValue(st, true))
}

// connectionTile is the connection card's headline on a machine running its
// own p2pool. "Connected" has to mean the whole way out, to the Monero node and
// the pool's peers. It used to mean only that p2pool had come up, and stayed
// green through hours of mining to nothing after the node went away.
func connectionTile(ready bool, fault core.ConnectionFault, st engine.P2PoolStats) (string, color.Color) {
	switch {
	case fault != core.ConnectionOK:
		return faultLabel(fault), colorWarn
	case !ready:
		return lang.L(linkSyncing), colorAccent
	case st.PeersKnown && st.Peers == 0:
		return lang.L(linkNoPeers), colorWarn
	}
	return lang.L(linkConnected), colorOK
}

// faultLabel is a connection fault in the few words a tile has room for; the
// header gives the reason in full.
func faultLabel(f core.ConnectionFault) string {
	switch f {
	case core.NetworkDown:
		return lang.L(linkNoNetwork)
	case core.P2PoolStopped:
		return lang.L(linkP2PoolStopped)
	}
	return lang.L(linkNodeSilent)
}

// refreshHub fills the connection card on a machine paired with a hub: the
// household's figures, since this machine has no p2pool of its own.
func (d *dashboard) refreshHub() {
	addr, viaTor := d.u.sup.Node()
	if viaTor {
		addr = lang.L("over Tor, away from home")
	}
	d.linkDetail.Set(lang.L("Hub"), addr)
	h, ok, err := d.u.sup.Household()
	switch {
	case errors.Is(err, hub.ErrWrongHub):
		// xmrig refuses it too, so nothing is being mined for a stranger —
		// but the user needs to know the pairing no longer matches.
		d.link.SetWords(lang.L(hubWrongCert))
		d.link.SetColor(colorError)
	case err != nil || !ok:
		d.link.SetWords(lang.L(hubUnreachable))
		d.link.SetColor(colorAccent)
	case d.u.sup.Connection() != core.ConnectionOK:
		// The hub answers, but is cut off itself.
		d.link.SetWords(faultLabel(d.u.sup.Connection()))
		d.link.SetColor(colorWarn)
	default:
		d.link.SetWords(lang.L(hubConnected))
		d.link.SetColor(colorOK)
	}
	if !ok {
		return
	}
	d.linkDetail.Set(lang.L("Mining to the hub"), householdLine(h.Workers))
	d.linkDetail.Set(lang.L("P2Pool chain"), h.Chain)
	if !h.StatsOK {
		return
	}
	d.linkDetail.Set(lang.L("Shares found"), fmt.Sprintf("%d", h.Stats.SharesFound))
	d.linkDetail.Set(lang.L("Next reward"), rewardValue(h.Stats, true))
}

// householdLine summarises who is mining to the hub: "3 devices · 4.1 kH/s".
func householdLine(workers []hub.Worker) string {
	if len(workers) == 0 {
		return emDash
	}
	var total float64
	for _, w := range workers {
		total += float64(w.Hashrate)
	}
	if len(workers) == 1 {
		return fmt.Sprintf(lang.L("1 device · %s"), formatHashrate(total))
	}
	return fmt.Sprintf(lang.L("%d devices · %s"), len(workers), formatHashrate(total))
}

func (d *dashboard) refreshChart(history []stats.Sample, cfg *config.Config, ceiling float64, paused bool) {
	d.chart.Set(history, ceiling, cfg.Chart)
	setVisible(d.legendCeiling, cfg.Chart.ShadeHeadroom && ceiling < 1)
	setVisible(d.legendTemp, cfg.Chart.DrawTemp)

	if latest, ok := stats.Latest(history); ok {
		setText(d.totalNow, fmt.Sprintf(lang.L("%s total"), formatPercent(clamp01(latest.Total()))))
	}
	setText(d.backoff, "  ·  "+formatBackoff(stats.CountBackoffs(history, time.Minute), paused))
}

// setText updates a canvas.Text only when it changed, which keeps the
// once-a-second refresh from repainting the whole header.
func setText(t *canvas.Text, s string) {
	if t.Text == s {
		return
	}
	t.Text = s
	t.Refresh()
}

// formatCountdown renders the wait before full kindness, coarsening above 90
// seconds so the label is not restless.
func formatCountdown(secs int) string {
	if secs <= 90 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("~%dm", (secs+59)/60)
}

// formatBigNumber renders large counts (difficulty, hashrates) with a metric
// suffix rather than a wall of digits.
func formatBigNumber(v float64) string {
	switch {
	case v >= 1e12:
		return fmt.Sprintf("%.2f T", v/1e12)
	case v >= 1e9:
		return fmt.Sprintf("%.2f G", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.2f M", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.2f k", v/1e3)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}
