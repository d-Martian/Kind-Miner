package update

import "testing"

// Every release so far has been a release candidate, so the order among them
// — and between them and the final release — is the part that matters most.
func TestCheck(t *testing.T) {
	tests := []struct {
		name            string
		running, latest string
		want            bool
	}{
		{"a newer release candidate is offered", "v0.2.0-rc11", "v0.2.0-rc12", true},
		{"rc10 is newer than rc9, not older by spelling", "v0.2.0-rc9", "v0.2.0-rc10", true},
		{"the final release is newer than its candidates", "v0.2.0-rc12", "v0.2.0", true},
		{"a candidate of the next version is newer", "v0.2.0", "v0.3.0-rc1", true},
		{"beta comes after alpha", "v1.0.0-alpha3", "v1.0.0-beta1", true},
		{"a newer patch is offered", "v0.2.0", "v0.2.1", true},
		{"versions compare as numbers", "v0.9.0", "v0.10.0", true},
		{"the same release is not offered", "v0.2.0-rc11", "v0.2.0-rc11", false},
		{"an older release is never offered", "v0.2.0", "v0.2.0-rc12", false},
		{"no latest in the advisory offers nothing", "v0.2.0-rc11", "", false},
		{"a development build is never told to update", "dev", "v0.2.0", false},
		{"a build past a tag is the user's own", "v0.2.0-rc11-3-gabc1234", "v0.2.0-rc12", false},
		{"a dirty build is the user's own", "v0.2.0-rc11-dirty", "v0.2.0-rc12", false},
		{"a hand-made test build is the user's own", "v0.9.2-test", "v1.0.0", false},
		{"a tag without its v is not a release tag", "0.2.0-rc11", "v0.2.0-rc12", false},
		{"two parts are not a release", "v0.2", "v0.3.0", false},
		{"a plus sign is not a digit", "v0.2.+1", "v0.3.0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, ok := Check(tt.running, tt.latest, AppImage)
			if ok != tt.want {
				t.Fatalf("Check(%q, %q) offered = %v, want %v", tt.running, tt.latest, ok, tt.want)
			}
			if ok && (o.Latest != tt.latest || o.Running != tt.running) {
				t.Errorf("offer = %+v, want latest %q over %q", o, tt.latest, tt.running)
			}
		})
	}
}

// What the advisory may announce must parse, or signing refuses it; a typo
// caught there never reaches a client.
func TestParseRefusesWhatIsNotATag(t *testing.T) {
	for _, s := range []string{"", "v", "latest", "v1.2.3-rc", "v1.2.3-rcX", "v1.2.3-gamma1", "v1.2.3.4", "v1..3", "v1.2.3 ; rm"} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) accepted it", s)
		}
	}
}

func TestDetect(t *testing.T) {
	dpkg := func(pkgs ...string) func(string) bool {
		return func(p string) bool {
			for _, q := range pkgs {
				if p == q {
					return true
				}
			}
			return false
		}
	}
	tests := []struct {
		name     string
		exe      string
		flatpak  bool
		appImage string
		dpkgHas  func(string) bool
		want     Install
	}{
		{"inside a Flatpak", "/app/bin/kind-miner", true, "", dpkg(), Flatpak},
		{"an AppImage, wherever it is mounted", "/tmp/.mount_kindXYZ/usr/bin/kind-miner", false, "/home/u/Apps/kind-miner.AppImage", dpkg(), AppImage},
		{"the desktop .deb", "/opt/kind-miner-desktop/kind-miner", false, "", dpkg("kind-miner"), DebDesktop},
		{"the daemon .deb", "/opt/kind-miner/kind-minerd", false, "", dpkg("kind-minerd"), DebDaemon},
		{"a daemon copied into /opt by hand is not apt's to upgrade", "/opt/kind-miner/kind-minerd", false, "", dpkg(), Archive},
		{"an unpacked archive", "/home/u/kind-miner-v0.2.0-linux-amd64/kind-miner", false, "", dpkg("kind-miner"), Archive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := detect(tt.exe, tt.flatpak, tt.appImage, tt.dpkgHas); got != tt.want {
				t.Errorf("detect = %v, want %v", got, tt.want)
			}
		})
	}
}

// The names are the release recipes' own; a mismatch sends the user looking
// for a file that is not on the page.
func TestAsset(t *testing.T) {
	tests := []struct {
		name          string
		how           Install
		goos, goarch  string
		want, wantDir string
	}{
		{"the AppImage is named by uname", AppImage, "linux", "amd64", "kind-miner-v0.2.0-rc12-linux-x86_64.AppImage", ""},
		{"the Flatpak bundle is named by Go", Flatpak, "linux", "amd64", "kind-miner-v0.2.0-rc12-linux-amd64.flatpak", ""},
		{"a Mac archive", Archive, "darwin", "arm64", "kind-miner-v0.2.0-rc12-darwin-arm64.tar.gz", "kind-miner-v0.2.0-rc12-darwin-arm64"},
		{"a Linux archive", Archive, "linux", "amd64", "kind-miner-v0.2.0-rc12-linux-amd64.tar.gz", "kind-miner-v0.2.0-rc12-linux-amd64"},
		{"Windows gets a zip", Archive, "windows", "amd64", "kind-miner-v0.2.0-rc12-windows-amd64.zip", "kind-miner-v0.2.0-rc12-windows-amd64"},
		{"apt fetches its own", DebDesktop, "linux", "amd64", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := Offer{Latest: "v0.2.0-rc12", Running: "v0.2.0-rc11", Install: tt.how}
			if got := o.Asset(tt.goos, tt.goarch); got != tt.want {
				t.Errorf("Asset = %q, want %q", got, tt.want)
			}
			if tt.wantDir != "" {
				if got := o.ArchiveDir(tt.goos, tt.goarch); got != tt.wantDir {
					t.Errorf("ArchiveDir = %q, want %q", got, tt.wantDir)
				}
			}
		})
	}
	if got, want := (Offer{Latest: "v0.2.0"}).URL(), "https://github.com/d-Martian/Kind-Miner/releases/tag/v0.2.0"; got != want {
		t.Errorf("URL = %q, want %q", got, want)
	}
	app := Offer{Latest: "v0.2.0", Install: AppImage}
	if got, want := app.AssetURL("linux", "amd64"), "https://github.com/d-Martian/Kind-Miner/releases/download/v0.2.0/kind-miner-v0.2.0-linux-x86_64.AppImage"; got != want {
		t.Errorf("AssetURL = %q, want %q", got, want)
	}
	if got := (Offer{Latest: "v0.2.0", Install: DebDesktop}).AssetURL("linux", "amd64"); got != "" {
		t.Errorf("apt's package has a download link, %q", got)
	}
}
