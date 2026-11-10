package gui

import (
	"fmt"
	"fyne.io/fyne/v2/lang"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/d-Martian/Kind-Miner/internal/autoinstall"
	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/engine"
	"github.com/d-Martian/Kind-Miner/internal/hub"
	"github.com/d-Martian/Kind-Miner/internal/kindness"
)

// The settings window, grouped the way the design groups them: payout,
// connection, binaries, kindness, graph, advanced.
//
// The split is not cosmetic. Payout and connection change what the miner does
// and need a restart; kindness and graph take effect while you watch. Keeping
// them apart is what lets the Save button be honest about which is which.

// settingsForm collects the widgets Save reads, so building a tab and applying
// it are not two lists that can drift apart.
type settingsForm struct {
	wallet   *widget.Entry
	mode     *widget.Select
	chain    *widget.Select
	nodeAddr *widget.Entry
	hubCode  *widget.Entry
	worker   *widget.Entry
	hubNote  *widget.Label
	// The connection tab's groups, each shown only for the modes that use
	// it; see showFieldsFor.
	nodeBox, chainBox, hubBox fyne.CanvasObject
	// ownerToken is this desktop's say over the hub it set up, for the
	// pairing code ownerCode; see ownerTokenFor.
	ownerToken, ownerCode string

	xmrigPath  *widget.Entry
	p2poolPath *widget.Entry
	bundled    *widget.RadioGroup

	kindness      *widget.RadioGroup
	kindnessBlurb *widget.Label
	battery       *widget.Check
	thermal       *widget.Check
	onlyLocked    *widget.Check
	tempLimit     *widget.Entry
	threads       *widget.Entry
	idleAfter     *widget.Entry
	startup       *widget.Check

	shadeHeadroom *widget.Check
	markBackoff   *widget.Check
	drawTemp      *widget.Check
	fillMiner     *widget.Check
	chartWindow   *widget.RadioGroup

	// opened is the config as the window opened, so Save can tell the user
	// which changes need a restart. Comparing against cfg after writing to it
	// would always say no.
	opened config.Config
}

// showSettings opens the settings window, or focuses it if already open.
//
// The window is made once and only ever hidden, never closed. Fyne 2.5.3,
// when any window closes, rebuilds its window list without the windows that
// have never been shown, and quits if that list comes out empty. Living in
// the tray, the main window is exactly such a window, so closing Settings —
// Save, Cancel or its ✕ — quit kind-miner without a word, which looked like
// a crash. Hidden, it stays on the list. Each opening builds the form anew
// from the config as it is then.
func (u *uiApp) showSettings() {
	if u.settingsShown {
		u.settingsWin.RequestFocus()
		return
	}

	cfg := u.sup.Config()

	if u.settingsWin == nil {
		u.settingsWin = u.app.NewWindow(lang.L("kind-miner — settings"))
		u.settingsWin.SetCloseIntercept(u.hideSettings)
	}
	w := u.settingsWin
	// Wider than it was at 14-point text: the section headings are single
	// lines that cannot wrap, and at 16 points the longest ran off the edge.
	w.Resize(fyne.NewSize(720, 620))
	w.CenterOnScreen()

	f := u.newSettingsForm(cfg)

	status := canvas.NewText("", colorMuted)
	status.TextSize = textSize(12)
	fail := func(msg string) {
		status.Text = "× " + msg
		status.Color = colorError
		status.Refresh()
	}

	tabs := container.NewAppTabs(
		container.NewTabItem(lang.L("Payout"), padTab(f.payoutTab(u))),
		container.NewTabItem(lang.L("Connection"), padTab(f.connectionTab(u))),
		container.NewTabItem(lang.L("Binaries"), padTab(f.binariesTab())),
		container.NewTabItem(lang.L("Kindness"), padTab(f.kindnessTab())),
		container.NewTabItem(lang.L("Graph"), padTab(f.graphTab())),
		container.NewTabItem(lang.L("Advanced"), padTab(f.advancedTab())),
	)
	tabs.SetTabLocation(container.TabLocationLeading)

	save := widget.NewButton(lang.L("Save"), func() {
		if msg := f.apply(u, cfg); msg != "" {
			fail(msg)
			return
		}
		if f.needsRestart(cfg) {
			status.Text = lang.L("Saved. Restart kind-miner to apply the wallet, mode, node, hub or sidechain change.")
			status.Color = colorOK
			status.Refresh()
			return
		}
		u.hideSettings()
	})
	save.Importance = widget.HighImportance
	cancel := widget.NewButton(lang.L("Cancel"), u.hideSettings)

	actions := container.NewHBox(layoutSpacer(), cancel, save)
	w.SetContent(container.NewBorder(nil, container.NewVBox(status, actions), nil, nil, tabs))
	u.settingsShown = true
	w.Show()
}

// hideSettings puts the settings window away; see showSettings for why it is
// hidden rather than closed.
func (u *uiApp) hideSettings() {
	u.settingsShown = false
	u.settingsWin.Hide()
}

func padTab(o fyne.CanvasObject) fyne.CanvasObject {
	return container.NewPadded(container.NewVScroll(o))
}

func (u *uiApp) newSettingsForm(cfg *config.Config) *settingsForm {
	f := &settingsForm{opened: *cfg}

	f.wallet = widget.NewEntry()
	f.wallet.SetText(cfg.Wallet)

	f.mode = widget.NewSelect([]string{
		string(config.ModeP2PoolRemote),
		string(config.ModeP2PoolLocal),
		string(config.ModeHub),
	}, nil)
	f.mode.SetSelected(string(cfg.Mode))

	f.chain = widget.NewSelect(config.Chains, nil)
	f.chain.SetSelected(normaliseChain(cfg.P2PoolChain))

	f.nodeAddr = widget.NewEntry()
	f.nodeAddr.SetPlaceHolder(lang.L("leave blank for kind-miner's default node, over Tor"))
	f.nodeAddr.SetText(cfg.RemoteNode)

	f.hubCode = widget.NewEntry()
	f.hubCode.SetPlaceHolder(lang.L("km1-… filled in by Find a hub, or from kind-minerd pair"))
	f.hubCode.SetText(cfg.HubCode)
	f.worker = widget.NewEntry()
	f.worker.SetPlaceHolder(lang.L("blank uses this computer's name"))
	f.worker.SetText(cfg.WorkerName)
	f.hubNote = note(lang.L(hubModeNote))
	f.ownerToken, f.ownerCode = cfg.HubOwnerToken, cfg.HubCode

	f.xmrigPath = widget.NewEntry()
	f.xmrigPath.SetText(cfg.XMRigBinPath)
	f.p2poolPath = widget.NewEntry()
	f.p2poolPath.SetText(cfg.P2PoolBinPath)

	f.bundled = widget.NewRadioGroup([]string{lang.L(binariesBundled), lang.L(binariesOwn)}, func(choice string) {
		own := choice == lang.L(binariesOwn)
		setEntryEnabled(f.xmrigPath, own)
		setEntryEnabled(f.p2poolPath, own)
	})
	// A path that was set by hand is the user having chosen their own build; a
	// path autoinstall wrote is not, so the managed bin directory is excluded.
	if usesOwnBinaries(cfg) {
		f.bundled.Selected = lang.L(binariesOwn)
	} else {
		f.bundled.Selected = lang.L(binariesBundled)
	}

	f.kindness = widget.NewRadioGroup(kindness.Options(), nil)
	f.kindness.Selected = kindness.Get(cfg.Kindness).Option()
	f.kindnessBlurb = note(blurbText(kindness.Get(cfg.Kindness)))
	f.kindness.OnChanged = func(option string) {
		if level, ok := kindness.ByOption(option); ok {
			f.kindnessBlurb.SetText(blurbText(kindness.Get(level)))
		}
	}

	f.battery = widget.NewCheck(lang.L("Pause entirely on battery"), nil)
	f.battery.SetChecked(cfg.PauseOnBattery)
	f.thermal = widget.NewCheck(lang.L("Ease off as the CPU nears its temperature limit"), nil)
	f.thermal.SetChecked(cfg.ThermalGovernor)
	f.onlyLocked = widget.NewCheck(lang.L("Mine only when the screen is locked"), nil)
	f.onlyLocked.SetChecked(cfg.MineOnlyWhenLocked)
	f.startup = widget.NewCheck(lang.L("Start kind-miner when I log in"), nil)
	f.startup.SetChecked(cfg.RunAtStartup)

	f.tempLimit = widget.NewEntry()
	f.tempLimit.SetText(strconv.FormatFloat(cfg.TempLimitCelsius, 'f', -1, 64))
	f.threads = widget.NewEntry()
	f.threads.SetText(strconv.Itoa(cfg.MaxThreads))
	f.idleAfter = widget.NewEntry()
	f.idleAfter.SetText(strconv.Itoa(cfg.IdleFullAfterSeconds))

	f.shadeHeadroom = widget.NewCheck(lang.L("Shade the reserved headroom above the kindness ceiling"), nil)
	f.shadeHeadroom.SetChecked(cfg.Chart.ShadeHeadroom)
	f.markBackoff = widget.NewCheck(lang.L("Mark the moments the miner stepped aside"), nil)
	f.markBackoff.SetChecked(cfg.Chart.MarkBackoff)
	f.drawTemp = widget.NewCheck(lang.L("Draw CPU temperature"), nil)
	f.drawTemp.SetChecked(cfg.Chart.DrawTemp)
	f.fillMiner = widget.NewCheck(lang.L("Fill under the miner line"), nil)
	f.fillMiner.SetChecked(cfg.Chart.FillMiner)

	f.chartWindow = widget.NewRadioGroup(chartWindowLabels(), nil)
	f.chartWindow.Horizontal = true
	f.chartWindow.Selected = chartWindowLabel(cfg.Chart.WindowSeconds)

	return f
}

// chainAdvice tells the user whether the sidechain they are on still suits the
// machine.
//
// It matters more than it looks: a miner on a chain whose share difficulty it
// cannot hit inside the payout window earns almost nothing, and the symptom —
// no payouts — looks identical to the miner being broken.
func chainAdvice(st engine.P2PoolStats, current string) string {
	shareEvery, ok := st.ShareInterval()
	if !ok {
		return lang.L(chainMeasuring)
	}
	window, okWindow := st.PayoutWindow()
	occupancy, okOccupancy := st.WindowOccupancy()
	if !okWindow || !okOccupancy {
		return lang.L(chainMeasuring)
	}
	var text string
	// formatPercent would round anything from 99.5% up to "100%", a certainty
	// that random share arrivals never give.
	if occupancy >= 0.995 {
		text = fmt.Sprintf(lang.L(chainAlways), formatShareEvery(shareEvery), formatETA(window))
	} else {
		text = fmt.Sprintf(lang.L(chainSometimes), formatShareEvery(shareEvery), formatETA(window), formatPercent(occupancy))
	}
	suggested, change := st.SuggestedChain(current)
	switch {
	case change:
		text += " " + fmt.Sprintf(lang.L(chainMove), suggested)
	case current == "nano" && shareEvery > window:
		// It used to say nano suited the machine here too, whatever the
		// numbers, because there is no smaller chain to suggest.
		text += " " + lang.L(chainSmallest)
	case occupancy >= 0.9:
		text += " " + fmt.Sprintf(lang.L(chainSuits), current)
	}
	return text
}

// formatShareEvery is formatETA for "about every …", which "under a minute"
// does not fit.
func formatShareEvery(d time.Duration) string {
	if d < time.Minute {
		return "minute"
	}
	return formatETA(d)
}

// ---- tabs ----

const (
	binariesBundled = "Use the bundled binaries"
	binariesOwn     = "Use binaries already on this machine"
)

func (f *settingsForm) payoutTab(u *uiApp) fyne.CanvasObject {
	facts := newKVList()
	if st, ok := u.sup.PoolStats(); ok {
		facts.Add(lang.L("Shares found"), fmt.Sprintf("%d", st.SharesFound))
		facts.Add(lang.L("Your share of the next block"), fmt.Sprintf("%.3f%%", st.RewardSharePercent))
	}

	return container.NewVBox(
		sectionLabel(lang.L("Monero payout address")),
		f.wallet,
		note(lang.L("Use a primary address (starts with 4). P2Pool pays straight into the block's coinbase output, so subaddresses and integrated addresses cannot receive payouts.")),
		note(lang.L("Changing this takes effect at the next p2pool restart. Shares already in the payout window pay to the old address.")),
		facts.Object(),
	)
}

func (f *settingsForm) connectionTab(u *uiApp) fyne.CanvasObject {
	suggestion := widget.NewLabel("")
	suggestion.Wrapping = fyne.TextWrapWord
	if p := u.sup.P2Pool(); p != nil {
		if st, ok := p.Stats(); ok {
			suggestion.SetText(chainAdvice(st, u.sup.Config().P2PoolChain))
		}
	}

	f.nodeBox = container.NewVBox(sectionLabel(lang.L("Remote node")), f.nodeAddr, note(lang.L(remoteNodeNote)))
	f.chainBox = container.NewVBox(sectionLabel(lang.L("P2Pool sidechain")), f.chain, suggestion)
	f.hubBox = container.NewVBox(
		sectionLabel(lang.L("Mine to a hub")),
		f.hubNote,
		widget.NewButton(lang.L(findHubButton), func() { f.findHub(u.settingsWin) }),
		f.hubCode,
		sectionLabel(lang.L("This computer's name on the hub")),
		f.worker,
	)
	f.mode.OnChanged = f.showFieldsFor
	f.showFieldsFor(f.mode.Selected)

	return container.NewVBox(
		sectionLabel(lang.L("How to reach the Monero network")),
		f.mode,
		note(lang.L(connectionModeNote)),
		f.nodeBox,
		f.chainBox,
		f.hubBox,
	)
}

// showFieldsFor shows the connection settings mode uses and hides the rest.
// A field for a connection this computer is not making invites filling it in
// without switching — a pairing code pasted while still on p2pool-remote, a
// node address typed in hub mode, where the hub picks the node and the
// sidechain for every computer on it.
func (f *settingsForm) showFieldsFor(mode string) {
	m := config.Mode(mode)
	setVisible(f.nodeBox, m == config.ModeP2PoolRemote)
	setVisible(f.chainBox, m != config.ModeHub)
	setVisible(f.hubBox, m == config.ModeHub)
}

func (f *settingsForm) binariesTab() fyne.CanvasObject {
	return container.NewVBox(
		sectionLabel(lang.L("Which xmrig and p2pool to run")),
		f.bundled,
		note(lang.L("The bundled binaries are pinned and SHA256-verified against the manifest published with this release, and are reproducible builds: build them yourself from the pinned source and you get byte-identical files.")),
		sectionLabel(lang.L("xmrig path")),
		f.xmrigPath,
		sectionLabel(lang.L("p2pool path")),
		f.p2poolPath,
		note(lang.L("kind-miner will launch and supervise binaries you point it at, but cannot vouch for how they were built. It never runs a miner you did not choose, and never mines to any address but yours.")),
	)
}

func (f *settingsForm) kindnessTab() fyne.CanvasObject {
	return container.NewVBox(
		sectionLabel(lang.L("How much of the machine the miner may take, and how fast it lets go")),
		f.kindness,
		f.kindnessBlurb,
		note(lang.L(kindnessWhyNote)),
		widget.NewSeparator(),
		f.battery,
		f.thermal,
		f.onlyLocked,
		f.startup,
		sectionLabel(lang.L("Full kindness after idle (seconds)")),
		f.idleAfter,
		note(lang.L("Until the keyboard and mouse have been quiet this long, mining is held to the Ghost ceiling on the efficiency cores. 0 mines at the chosen kindness immediately; Full never waits.")),
		sectionLabel(lang.L("Temperature limit (°C)")),
		f.tempLimit,
		sectionLabel(lang.L("Maximum threads (0 = half the machine)")),
		f.threads,
	)
}

func (f *settingsForm) graphTab() fyne.CanvasObject {
	return container.NewVBox(
		sectionLabel(lang.L("What the dashboard chart draws besides the two lines")),
		f.shadeHeadroom,
		f.markBackoff,
		f.drawTemp,
		f.fillMiner,
		sectionLabel(lang.L("Window")),
		f.chartWindow,
	)
}

func (f *settingsForm) advancedTab() fyne.CanvasObject {
	facts := newKVList().
		Add(lang.L("Config"), config.Path()).
		Add(lang.L("Data"), config.Dir()).
		Add(lang.L("Binaries"), autoinstall.BinDir())

	openCfg := widget.NewButton(lang.L("Open config file"), func() { openInEditor(config.Path()) })
	openDir := widget.NewButton(lang.L("Open data folder"), func() { openFolder(config.Dir()) })

	return container.NewVBox(
		sectionLabel(lang.L("Files")),
		facts.Object(),
		container.NewHBox(openCfg, openDir),
		note(lang.L("Everything above writes to one file. Anything you set there by hand is kept — kind-miner only rewrites the keys it owns.")),
	)
}

// ---- applying ----

// apply saves the form and puts it into effect. It returns an error message
// for display, or "" on success.
//
// cfg is the Supervisor's own, so nothing reaches it until the whole form has
// been checked, the hub has taken any new wallet and the file is written.
// Anything a rejected form left in cfg would be saved by the next change made
// anywhere else — a kindness change on the dashboard — and the launch after
// that would stop at "edit the config file".
func (f *settingsForm) apply(u *uiApp, cfg *config.Config) string {
	next, msg := f.read(cfg)
	if msg != "" {
		return msg
	}

	// The hub first: if it refuses the new wallet, nothing is saved here
	// either, and the reason is on screen.
	if next.Mode == config.ModeHub && next.HubOwnerToken != "" && next.Wallet != "" && next.Wallet != f.opened.Wallet {
		if err := pushWallet(next.HubCode, next.HubOwnerToken, next.Wallet); err != nil {
			return lang.L("The hub's wallet was not changed: ") + err.Error()
		}
	}

	// Register with the OS before saving, so a stored preference never claims a
	// login entry the system refused to create.
	if next.RunAtStartup != cfg.RunAtStartup {
		if err := SetAutostart(next.RunAtStartup); err != nil {
			return lang.L("Could not change the startup setting: ") + err.Error()
		}
	}

	if err := next.Save(); err != nil {
		return err.Error()
	}
	*cfg = next

	if s := u.sup.Scheduler(); s != nil {
		s.UpdateRuntime(cfg)
	}
	u.updateDashboard()
	return ""
}

// read returns cfg as the form would leave it, checked whole: every field
// parsed and the result passing Validate. It returns a message for display
// instead when any of it does not hold. It changes nothing.
func (f *settingsForm) read(cfg *config.Config) (config.Config, string) {
	// A machine mining to a hub is paid through the hub owner's wallet; its
	// own address field may be blank.
	hubbed := config.Mode(f.mode.Selected) == config.ModeHub
	if !(hubbed && strings.TrimSpace(f.wallet.Text) == "") {
		if msg := ValidateAddress(f.wallet.Text); msg != "" {
			return config.Config{}, msg
		}
	}
	if hubbed {
		if _, err := hub.ParseCode(f.hubCode.Text); err != nil {
			return config.Config{}, lang.L("Pairing code: ") + err.Error()
		}
	}
	tempVal, err := strconv.ParseFloat(strings.TrimSpace(f.tempLimit.Text), 64)
	if err != nil {
		return config.Config{}, lang.L("Temperature limit must be a number")
	}
	threadsVal, err := strconv.Atoi(strings.TrimSpace(f.threads.Text))
	if err != nil || threadsVal < 0 {
		return config.Config{}, lang.L("Maximum threads must be 0 or more")
	}
	idleVal, err := strconv.Atoi(strings.TrimSpace(f.idleAfter.Text))
	if err != nil || idleVal < 0 {
		return config.Config{}, lang.L("Full kindness after idle must be 0 or more seconds")
	}
	level, ok := kindness.ByOption(f.kindness.Selected)
	if !ok {
		return config.Config{}, lang.L("Pick a kindness preset")
	}

	next := *cfg
	next.Wallet = strings.TrimSpace(f.wallet.Text)
	next.HubOwnerToken = f.ownerTokenFor(f.hubCode.Text)
	next.Mode = config.Mode(f.mode.Selected)
	next.P2PoolChain = f.chain.Selected
	next.RemoteNode = strings.TrimSpace(f.nodeAddr.Text)
	next.HubCode = strings.TrimSpace(f.hubCode.Text)
	next.WorkerName = strings.TrimSpace(f.worker.Text)
	next.Kindness = level
	next.PauseOnBattery = f.battery.Checked
	next.ThermalGovernor = f.thermal.Checked
	next.MineOnlyWhenLocked = f.onlyLocked.Checked
	next.RunAtStartup = f.startup.Checked
	next.TempLimitCelsius = tempVal
	next.MaxThreads = threadsVal
	next.IdleFullAfterSeconds = idleVal

	if f.bundled.Selected == lang.L(binariesOwn) {
		next.XMRigBinPath = strings.TrimSpace(f.xmrigPath.Text)
		next.P2PoolBinPath = strings.TrimSpace(f.p2poolPath.Text)
	} else {
		// Clearing the paths hands resolution back to autoinstall, which finds
		// the verified bundled copies.
		next.XMRigBinPath = ""
		next.P2PoolBinPath = ""
	}

	next.Chart = config.ChartOptions{
		ShadeHeadroom: f.shadeHeadroom.Checked,
		MarkBackoff:   f.markBackoff.Checked,
		DrawTemp:      f.drawTemp.Checked,
		FillMiner:     f.fillMiner.Checked,
		WindowSeconds: chartWindowSeconds(f.chartWindow.Selected),
	}

	if err := next.Validate(); err != nil {
		return config.Config{}, err.Error()
	}
	return next, ""
}

// needsRestart reports whether the saved change only takes effect once the
// subprocesses are relaunched. It is checked after apply, so it compares
// against the values now in cfg.
func (f *settingsForm) needsRestart(cfg *config.Config) bool {
	// On a desktop mining to a hub the wallet is the hub's, and a change
	// reached it on Save; nothing here restarts for it.
	was := f.opened
	walletChanged := cfg.Wallet != was.Wallet && cfg.Mode != config.ModeHub
	return walletChanged ||
		cfg.Mode != was.Mode ||
		cfg.P2PoolChain != was.P2PoolChain ||
		cfg.RemoteNode != was.RemoteNode ||
		cfg.HubCode != was.HubCode ||
		cfg.WorkerName != was.WorkerName
}

// ---- helpers ----

func normaliseChain(chain string) string {
	for _, c := range config.Chains {
		if c == chain {
			return c
		}
	}
	return config.ChainMini
}

// usesOwnBinaries reports whether the config points at binaries outside the
// directory autoinstall manages.
func usesOwnBinaries(cfg *config.Config) bool {
	managed := autoinstall.BinDir()
	for _, p := range []string{cfg.XMRigBinPath, cfg.P2PoolBinPath} {
		if p != "" && !strings.HasPrefix(p, managed) {
			return true
		}
	}
	return false
}

func setEntryEnabled(e *widget.Entry, enabled bool) {
	if enabled {
		e.Enable()
	} else {
		e.Disable()
	}
}

func chartWindowLabels() []string {
	out := make([]string, 0, len(config.ChartWindows))
	for _, s := range config.ChartWindows {
		out = append(out, chartWindowLabel(s))
	}
	return out
}

func chartWindowLabel(seconds int) string {
	if seconds >= 60 && seconds%60 == 0 {
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

func chartWindowSeconds(label string) int {
	for _, s := range config.ChartWindows {
		if chartWindowLabel(s) == label {
			return s
		}
	}
	return config.Defaults().Chart.WindowSeconds
}
