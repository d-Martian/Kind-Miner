package gui

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/d-Martian/Kind-Miner/internal/update"
)

// The update notice: what the signed advisory says is the newest release,
// when this copy is older, and the steps to get it for the way this copy was
// installed. See package update for why it never asks the network itself.

// prefUpdateNotified is the release last announced by notification.
const prefUpdateNotified = "update.notified"

// updateDialogSize is the steps' dialog, inside windowSize.
var updateDialogSize = fyne.NewSize(700, 500)

// upgradeStep is one numbered step: what to do, and the command that does it
// when there is one to paste. openPage puts the release page's button under
// it, for a step that is a download by hand.
type upgradeStep struct {
	text     string
	command  string
	openPage bool
}

// upgradeSteps is how this copy upgrades to o, worked out from where it runs
// — exe, and for an AppImage appImage, the file the image runs from — so each
// command names the actual files rather than asking the user to find them.
//
// Every command that replaces a program downloads beside it first, so the
// last step is a rename within one filesystem. A move across filesystems is a
// copy over the old file: a running binary refuses it, and a running AppImage
// — mounted from that very file — would have its image rewritten under it.
// A rename leaves the running copy its own inode, so the command is safe to
// paste before quitting, while this dialog is still open to copy it from.
func upgradeSteps(o update.Offer, goos, goarch, exe, appImage string) []upgradeStep {
	asset := o.Asset(goos, goarch)
	// Download F and check it against the checksum published beside it, as
	// the README's installs do.
	fetch := []string{
		"F=" + asset,
		"U=" + o.AssetURL(goos, goarch),
		"curl -fLO $U && curl -fLO $U.sha256",
		checksumCommand(goos) + " $F.sha256",
	}

	switch o.Install {
	case update.AppImage:
		if appImage != "" {
			return []upgradeStep{
				{text: lang.L(updateAppImageRun), command: script(
					[]string{"cd " + shellQuote(filepath.Dir(appImage))}, fetch,
					[]string{"rm $F.sha256 && chmod +x $F", "mv $F " + shellQuote(appImage)})},
				{text: lang.L(updateRestart)},
			}
		}
	case update.Flatpak:
		// Each bundle is its own branch, named for its version (see
		// build-flatpak.sh), so the new one installs beside the old, becomes
		// the one that runs, and leaves the old to be removed by name.
		return []upgradeStep{
			{text: lang.L(updateFlatpakRun), command: script(
				[]string{`cd "$(mktemp -d)"`}, fetch,
				[]string{"flatpak install --user --reinstall $F"})},
			{text: lang.L(updateRestart)},
			{text: lang.L(updateFlatpakOld), command: "flatpak uninstall --user " + AppID + "//" + o.Running},
		}
	case update.DebDesktop, update.DebDaemon:
		return []upgradeStep{
			{text: lang.L(updateAptSoon), command: "sudo apt update && sudo apt install kind-miner"},
			{text: lang.L(updateAptRestart)},
		}
	}
	switch {
	case goos == "windows":
		// No shell to paste into, and a running .exe cannot be replaced.
		return []upgradeStep{
			{text: fmt.Sprintf(lang.L(updateDownload), asset), openPage: true},
			{text: lang.L(updateWinQuit)},
			{text: fmt.Sprintf(lang.L(updateWinReplace), filepath.Dir(exe))},
			{text: lang.L(updateWinReopen)},
		}
	case exe == "":
		// Not knowing where this program is, there is nothing to put the
		// new one beside.
		return []upgradeStep{
			{text: fmt.Sprintf(lang.L(updateDownload), asset), openPage: true},
			{text: lang.L(updateRestartPlain)},
		}
	}
	dir := o.ArchiveDir(goos, goarch)
	return []upgradeStep{
		{text: lang.L(updateArchiveRun), command: script(
			[]string{"cd " + shellQuote(filepath.Dir(exe))}, fetch,
			[]string{
				"tar xzf $F",
				"mv " + dir + "/kind-miner " + shellQuote(exe),
				"rm -r " + dir + " $F $F.sha256",
			})},
		{text: lang.L(updateRestartPlain)},
	}
}

// script joins commands one to a line, each run only if the last succeeded.
// A shell reading a line that ends in && waits for the next, so the lines
// paste as one command: a failed download or checksum stops it before
// anything is replaced. One line each, because one long line is the part of
// the dialog nobody can read.
func script(groups ...[]string) string {
	var lines []string
	for _, g := range groups {
		lines = append(lines, g...)
	}
	return strings.Join(lines, " &&\n")
}

// checksumCommand checks a .sha256 file: macOS has shasum, not sha256sum.
func checksumCommand(goos string) string {
	if goos == "darwin" {
		return "shasum -a 256 -c"
	}
	return "sha256sum -c"
}

// shellQuote quotes s for a POSIX shell, so a path with a space or a quote in
// it pastes as the one argument it is.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// offer is the newer release, if there is one. updateOffer stands in for the
// supervisor's in tests.
func (u *uiApp) offer() (update.Offer, bool) {
	if u.updateOffer != nil {
		return u.updateOffer()
	}
	return u.sup.Update()
}

// noticeUpdate sends the one notification a release gets. Which release was
// last announced is kept in the app's preferences, so a restart — kind-miner
// starts with every login — does not announce the same one again.
func (u *uiApp) noticeUpdate() {
	o, ok := u.offer()
	if !ok || u.app == nil {
		return
	}
	prefs := u.app.Preferences()
	if prefs.String(prefUpdateNotified) == o.Latest {
		return
	}
	prefs.SetString(prefUpdateNotified, o.Latest)
	u.app.SendNotification(fyne.NewNotification(fmt.Sprintf(lang.L(updateNoticeTitle), o.Latest), lang.L(updateNoticeBody)))
}

// showUpdate opens the steps, bringing the window up first: it is also
// reached from the tray, with the window hidden.
func (u *uiApp) showUpdate() {
	o, ok := u.offer()
	if !ok {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	} else if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	content := u.updateContent(o, upgradeSteps(o, runtime.GOOS, runtime.GOARCH, exe, os.Getenv("APPIMAGE")))

	u.showWindow()
	if u.updateDialog != nil {
		u.updateDialog.Hide() // one at a time, however often it is asked for
	}
	d := dialog.NewCustom(lang.L(updateTitle), lang.L("Close"), content, u.win)
	d.Resize(updateDialogSize)
	u.updateDialog = d
	d.Show()
}

// updateContent is the dialog's body: what is out, the numbered steps, and
// the release page.
func (u *uiApp) updateContent(o update.Offer, steps []upgradeStep) fyne.CanvasObject {
	wrapped := func(s string) *widget.Label {
		l := widget.NewLabel(s)
		l.Wrapping = fyne.TextWrapWord
		return l
	}
	openPage := func() { u.openURL(o.URL()) }

	box := container.NewVBox(wrapped(fmt.Sprintf(lang.L(updateIntro), o.Latest, o.Running) + " " + lang.L(updateKept)))
	for i, s := range steps {
		box.Add(wrapped(fmt.Sprintf("%d. %s", i+1, s.text)))
		if s.command != "" {
			box.Add(u.commandBox(s.command))
		}
		if s.openPage {
			box.Add(container.NewHBox(widget.NewButtonWithIcon(lang.L(updateOpenPage), theme.DownloadIcon(), openPage)))
		}
	}

	// The release page is there either way: as release notes where apt does
	// the fetching, as the do-it-by-hand route where a command does.
	switch o.Install {
	case update.DebDesktop, update.DebDaemon:
		box.Add(container.NewHBox(widget.NewButton(lang.L(updateWhatsNew), openPage)))
	case update.Flatpak:
		box.Add(note(lang.L(updateFlathub)))
		box.Add(container.NewHBox(widget.NewButton(lang.L(updateOpenPage), openPage)))
	default:
		if !hasOpenPage(steps) {
			box.Add(note(lang.L(updateByHand)))
			box.Add(container.NewHBox(widget.NewButton(lang.L(updateOpenPage), openPage)))
		}
	}
	return container.NewVScroll(box)
}

func hasOpenPage(steps []upgradeStep) bool {
	for _, s := range steps {
		if s.openPage {
			return true
		}
	}
	return false
}

// commandBox is a command to paste, on a panel, with a button that copies it.
// Fyne 2.5.3's labels cannot be selected, so without the button the command
// could only be retyped.
func (u *uiApp) commandBox(cmd string) fyne.CanvasObject {
	text := widget.NewLabel(cmd)
	text.TextStyle = fyne.TextStyle{Monospace: true}
	text.Wrapping = fyne.TextWrapBreak
	panel := canvas.NewRectangle(colorBackground)
	panel.CornerRadius = 4

	var copyButton *widget.Button
	copyButton = widget.NewButtonWithIcon(lang.L(updateCopy), theme.ContentCopyIcon(), func() {
		if u.win != nil {
			u.win.Clipboard().SetContent(cmd)
		}
		copyButton.SetText(lang.L(updateCopied))
	})
	return container.NewBorder(nil, nil, nil, container.NewVBox(copyButton), container.NewStack(panel, text))
}

// openURL opens a link in the browser.
func (u *uiApp) openURL(link string) {
	parsed, err := url.Parse(link)
	if err != nil || u.app == nil {
		return
	}
	if err := u.app.OpenURL(parsed); err != nil {
		log.Printf("update: could not open %s: %v", link, err)
	}
}
