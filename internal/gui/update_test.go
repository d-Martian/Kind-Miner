package gui

import (
	"fmt"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/core"
	"github.com/d-Martian/Kind-Miner/internal/update"
)

func offerFor(how update.Install) update.Offer {
	return update.Offer{Latest: "v0.2.0-rc12", Running: "v0.2.0-rc11", Install: how}
}

// The steps are the whole feature: each install gets the one way it actually
// upgrades, naming its real files, and every replace is a rename beside the
// running copy — never a copy over it.
func TestUpgradeSteps(t *testing.T) {
	const appImage = "/home/u/Apps/kind-miner-v0.2.0-rc11-linux-x86_64.AppImage"
	tests := []struct {
		name              string
		how               update.Install
		goos, exe, appImg string
		wantIn            []string // in some step's command
		wantNotIn         []string // in no step's command
		wantSteps         int
		wantPageInSteps   bool
	}{
		{
			name: "an AppImage is replaced in place, under the name its menu entry points at",
			how:  update.AppImage, goos: "linux", exe: "/tmp/.mount_x/usr/bin/kind-miner", appImg: appImage,
			wantIn: []string{
				"cd '/home/u/Apps' &&\n",
				"F=kind-miner-v0.2.0-rc12-linux-x86_64.AppImage &&\n",
				"U=https://github.com/d-Martian/Kind-Miner/releases/download/v0.2.0-rc12/kind-miner-v0.2.0-rc12-linux-x86_64.AppImage &&\n",
				"curl -fLO $U && curl -fLO $U.sha256 &&\n",
				"sha256sum -c $F.sha256 &&\n",
				"chmod +x $F",
				"\nmv $F '" + appImage + "'",
			},
			wantNotIn: []string{"mktemp", ".mount_x"},
			wantSteps: 2,
		},
		{
			name: "a Flatpak installs the new bundle and can drop the old branch",
			how:  update.Flatpak, goos: "linux", exe: "/app/bin/kind-miner",
			wantIn: []string{
				"F=kind-miner-v0.2.0-rc12-linux-amd64.flatpak &&\n",
				"flatpak install --user --reinstall $F",
				"flatpak uninstall --user io.github.d_Martian.KindMiner//v0.2.0-rc11",
			},
			wantSteps: 3,
		},
		{
			name: "the desktop .deb is apt's to upgrade, so nothing is downloaded by hand",
			how:  update.DebDesktop, goos: "linux", exe: "/opt/kind-miner-desktop/kind-miner",
			wantIn:    []string{"sudo apt update && sudo apt install kind-miner"},
			wantNotIn: []string{"curl", "github.com"},
			wantSteps: 2,
		},
		{
			name: "a Linux archive puts the new program beside the old, then renames it over",
			how:  update.Archive, goos: "linux", exe: "/home/u/kind-miner-v0.2.0-rc11-linux-amd64/kind-miner",
			wantIn: []string{
				"cd '/home/u/kind-miner-v0.2.0-rc11-linux-amd64' &&\n",
				"F=kind-miner-v0.2.0-rc12-linux-amd64.tar.gz &&\n",
				"tar xzf $F",
				"mv kind-miner-v0.2.0-rc12-linux-amd64/kind-miner '/home/u/kind-miner-v0.2.0-rc11-linux-amd64/kind-miner'",
			},
			wantSteps: 2,
		},
		{
			name: "a Mac checks with shasum, which it has, not sha256sum, which it does not",
			how:  update.Archive, goos: "darwin", exe: "/Users/u/kind-miner/kind-miner",
			wantIn:    []string{"F=kind-miner-v0.2.0-rc12-darwin-amd64.tar.gz", "shasum -a 256 -c $F.sha256"},
			wantNotIn: []string{"sha256sum"},
			wantSteps: 2,
		},
		{
			name: "Windows has no shell to paste into, so the steps are by hand",
			how:  update.Archive, goos: "windows", exe: `C:\Users\u\kind-miner\kind-miner.exe`,
			wantNotIn:       []string{"curl"},
			wantSteps:       4,
			wantPageInSteps: true,
		},
		{
			name: "a path with a quote in it stays one argument",
			how:  update.AppImage, goos: "linux", appImg: "/home/u/Bob's apps/kind-miner.AppImage",
			wantIn:    []string{`cd '/home/u/Bob'\''s apps' &&`, `'/home/u/Bob'\''s apps/kind-miner.AppImage'`},
			wantSteps: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			steps := upgradeSteps(offerFor(tt.how), tt.goos, "amd64", tt.exe, tt.appImg)
			if len(steps) != tt.wantSteps {
				t.Fatalf("%d steps, want %d: %+v", len(steps), tt.wantSteps, steps)
			}
			var commands []string
			for _, s := range steps {
				if s.text == "" {
					t.Error("a step with nothing to say")
				}
				commands = append(commands, s.command)
			}
			all := strings.Join(commands, "\n")
			for _, want := range tt.wantIn {
				if !strings.Contains(all, want) {
					t.Errorf("no command has %q:\n%s", want, all)
				}
			}
			for _, not := range tt.wantNotIn {
				if strings.Contains(all, not) {
					t.Errorf("a command has %q:\n%s", not, all)
				}
			}
			if got := hasOpenPage(steps); got != tt.wantPageInSteps {
				t.Errorf("release page button among the steps = %v, want %v", got, tt.wantPageInSteps)
			}
		})
	}
}

// A replace that is not a rename within one directory would copy over a
// running program. Every command that ends in mv must have cd'd to where the
// target lives.
func TestUpgradeCommandsRenameBesideTheTarget(t *testing.T) {
	cases := []struct {
		how           update.Install
		exe, appImage string
	}{
		{update.AppImage, "", "/home/u/Apps/km.AppImage"},
		{update.Archive, "/home/u/km/kind-miner", ""},
	}
	for _, c := range cases {
		for _, s := range upgradeSteps(offerFor(c.how), "linux", "amd64", c.exe, c.appImage) {
			if !strings.Contains(s.command, "\nmv ") {
				continue
			}
			target := c.appImage + c.exe
			dir := target[:strings.LastIndex(target, "/")]
			if !strings.HasPrefix(s.command, "cd "+shellQuote(dir)+" &&\n") {
				t.Errorf("%v: replaces %s without working beside it: %s", c.how, target, s.command)
			}
		}
	}
}

// One notification per release, kept across restarts: kind-miner starts at
// every login, and an announcement each time would be the nagging this app
// exists not to do.
func TestUpdateNotifiesOncePerRelease(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	offer, offered := offerFor(update.AppImage), true
	u := &uiApp{app: a, sup: core.New(config.Defaults()), updateOffer: func() (update.Offer, bool) { return offer, offered }}

	want := fyne.NewNotification(fmt.Sprintf(updateNoticeTitle, "v0.2.0-rc12"), updateNoticeBody)
	test.AssertNotificationSent(t, want, u.noticeUpdate)
	test.AssertNotificationSent(t, nil, u.noticeUpdate) // the next second's refresh

	// A restart is a new uiApp on the same preferences.
	u2 := &uiApp{app: a, sup: u.sup, updateOffer: u.updateOffer}
	test.AssertNotificationSent(t, nil, u2.noticeUpdate)

	offer.Latest = "v0.2.0-rc13"
	test.AssertNotificationSent(t, fyne.NewNotification(fmt.Sprintf(updateNoticeTitle, "v0.2.0-rc13"), updateNoticeBody), u2.noticeUpdate)

	offered = false
	test.AssertNotificationSent(t, nil, u2.noticeUpdate)
}

// The dialog's body and the dashboard with its update button must lay out
// for every kind of install, through Fyne's software driver.
func TestUpdateRenders(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(kindTheme{})
	cfg := config.Defaults()
	cfg.Wallet = sampleAddress

	for _, how := range []update.Install{update.AppImage, update.Flatpak, update.DebDesktop, update.Archive} {
		o := offerFor(how)
		u := &uiApp{app: a, sup: core.New(cfg), updateOffer: func() (update.Offer, bool) { return o, true }}
		content := u.updateContent(o, upgradeSteps(o, "linux", "amd64", "/home/u/km/kind-miner", "/home/u/km.AppImage"))
		w := test.NewWindow(content)
		w.Resize(fyne.NewSize(620, 460))
		if img := w.Canvas().Capture(); img == nil || img.Bounds().Dx() == 0 {
			t.Errorf("install %v: the update steps rendered nothing", how)
		}
		w.Close()
	}

	u := &uiApp{app: a, sup: core.New(cfg), updateOffer: func() (update.Offer, bool) { return offerFor(update.AppImage), true }}
	d := u.newDashboard()
	if d.update.Visible() {
		t.Error("the update button shows before the dashboard has asked whether there is one")
	}
	w := test.NewWindow(d.object)
	defer w.Close()
	w.Resize(windowSize)
	if img := w.Canvas().Capture(); img == nil || img.Bounds().Dx() == 0 {
		t.Error("the dashboard rendered nothing")
	}
}

// The row pushes the tiles down rather than being drawn over the header, and
// gives the room back once there is nothing to install.
func TestUpdateRowMakesRoom(t *testing.T) {
	a := test.NewApp()
	a.Settings().SetTheme(kindTheme{})
	cfg := config.Defaults()
	cfg.Wallet = sampleAddress
	u := &uiApp{app: a, sup: core.New(cfg)}
	w := test.NewWindow(u.dashboardScreen())
	defer w.Close()
	w.Resize(windowSize)
	before := u.dash.tiles.Position().Y

	u.dash.offerUpdate(true)
	row := u.dash.update
	if row.Position().Y < u.dash.pill.Object().Size().Height {
		t.Errorf("the row is at %v, over the header", row.Position())
	}
	if bottom := row.Position().Y + row.Size().Height; bottom > u.dash.tiles.Position().Y {
		t.Errorf("the row ends at %.0f, over the tiles at %.0f", bottom, u.dash.tiles.Position().Y)
	}
	if row.Size().Width < row.MinSize().Width {
		t.Errorf("the row is %.0f wide and needs %.0f", row.Size().Width, row.MinSize().Width)
	}

	u.dash.offerUpdate(false)
	if after := u.dash.tiles.Position().Y; after != before {
		t.Errorf("the tiles are at %.0f once the row is gone, were at %.0f", after, before)
	}
}
