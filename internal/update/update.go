// Package update says when a newer kind-miner is out, and how this copy of it
// is upgraded.
//
// It never asks the network anything. What the newest release is comes from
// the signed advisory, which every install already fetches once a day over
// Tor. Asking GitHub's release API instead would tell GitHub, in the clear,
// every address that runs a Monero miner and how often — and would trust an
// answer nobody signed.
//
// The advisory names a version and nothing else; the link is built here, from
// a fixed prefix. So a leaked advisory key can at most announce a release that
// does not exist, which is a dead link on the project's own page, and can
// never send anyone to a download of its choosing. The advisory keeps carrying
// facts, never code.
package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Where a release's page and files live, by tag.
const (
	releaseTagURL      = "https://github.com/d-Martian/Kind-Miner/releases/tag/"
	releaseDownloadURL = "https://github.com/d-Martian/Kind-Miner/releases/download/"
)

// Release is a parsed release tag.
type Release struct {
	major, minor, patch int
	// pre is the pre-release label ("alpha", "beta", "rc"), "" for a final
	// release; preN its number.
	pre  string
	preN int
}

// preRank orders the pre-release labels. A final release ranks above all of
// them.
var preRank = map[string]int{"alpha": 1, "beta": 2, "rc": 3, "": 4}

// Parse reads a release tag: "v1.2.3", or "v1.2.3-rc4" (also -alpha and
// -beta). Anything else is a build of its own rather than a release, and ok
// is false: "dev", a git describe of commits past a tag
// ("v0.2.0-rc11-3-gabc1234"), "-dirty", a hand-made "-test". Not knowing
// what a build is, is not knowing it is old.
func Parse(tag string) (Release, bool) {
	s, ok := strings.CutPrefix(strings.TrimSpace(tag), "v")
	if !ok {
		return Release{}, false
	}
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Release{}, false
	}
	var nums [3]int
	for i, p := range parts {
		n, ok := number(p)
		if !ok {
			return Release{}, false
		}
		nums[i] = n
	}
	r := Release{major: nums[0], minor: nums[1], patch: nums[2]}
	if !hasPre {
		return r, true
	}
	for label := range preRank {
		if label == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(pre, label); ok {
			n, ok := number(rest)
			if !ok {
				return Release{}, false
			}
			r.pre, r.preN = label, n
			return r, true
		}
	}
	return Release{}, false
}

// number is a plain decimal: digits only, so "+1", " 1" and "" are refused.
func number(s string) (int, bool) {
	if s == "" || strings.TrimLeft(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Less reports whether r is an older release than o.
func (r Release) Less(o Release) bool {
	a := [5]int{r.major, r.minor, r.patch, preRank[r.pre], r.preN}
	b := [5]int{o.major, o.minor, o.patch, preRank[o.pre], o.preN}
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Install is how this copy of kind-miner was installed, which decides how it
// is upgraded.
type Install int

const (
	// Archive is a .tar.gz or .zip unpacked by hand — macOS, Windows, a bare
	// Linux binary — or a build from source.
	Archive Install = iota
	AppImage
	// Flatpak is the .flatpak bundle from the releases page.
	Flatpak
	// DebDesktop is the kind-miner .deb, which apt keeps up to date.
	DebDesktop
	// DebDaemon is the kind-minerd .deb, likewise.
	DebDaemon
)

// The .debs install here; see scripts/build-deb.sh and build-deb-desktop.sh.
const (
	debDesktopDir = "/opt/kind-miner-desktop"
	debDaemonDir  = "/opt/kind-miner"
)

// Detect works out how this copy was installed.
func Detect() Install {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	} else if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	return detect(exe, exists("/.flatpak-info"), os.Getenv("APPIMAGE"), func(pkg string) bool {
		return exists("/var/lib/dpkg/info/" + pkg + ".list")
	})
}

// detect is Detect's decision. A .deb is recognised by where it puts the
// program and by dpkg knowing the package: a kind-minerd copied into
// /opt/kind-miner by hand (README, "As a service, by hand") is not one apt
// can upgrade.
func detect(exe string, flatpak bool, appImage string, dpkgHas func(pkg string) bool) Install {
	switch dir := filepath.Dir(exe); {
	case flatpak:
		return Flatpak
	case appImage != "":
		return AppImage
	case dir == debDesktopDir && dpkgHas("kind-miner"):
		return DebDesktop
	case dir == debDaemonDir && dpkgHas("kind-minerd"):
		return DebDaemon
	default:
		return Archive
	}
}

// Offer is a newer release than the one running.
type Offer struct {
	// Latest and Running are release tags, "v0.2.0-rc12".
	Latest, Running string
	Install         Install
}

// Check returns the offer when latest is a newer release than running. No
// offer when either is not a release: an advisory that names none, or a
// build of the user's own.
func Check(running, latest string, how Install) (Offer, bool) {
	have, ok1 := Parse(running)
	want, ok2 := Parse(latest)
	if !ok1 || !ok2 || !have.Less(want) {
		return Offer{}, false
	}
	return Offer{Latest: strings.TrimSpace(latest), Running: strings.TrimSpace(running), Install: how}, true
}

// URL is the release's page: its notes, and every file with its checksum.
func (o Offer) URL() string { return releaseTagURL + o.Latest }

// Asset is the file on the release page this copy wants, for goos/goarch, or
// "" where apt fetches it. The names are the release recipes' own —
// build-appimage.sh (named by `uname -m`), release.yml's Flatpak and archive
// steps, and release-gui-linux.sh for the linux archive — and must move with
// them.
func (o Offer) Asset(goos, goarch string) string {
	switch o.Install {
	case AppImage:
		return fmt.Sprintf("kind-miner-%s-linux-%s.AppImage", o.Latest, unameArch(goarch))
	case Flatpak:
		return fmt.Sprintf("kind-miner-%s-linux-%s.flatpak", o.Latest, goarch)
	case Archive:
		if goos == "windows" {
			return fmt.Sprintf("kind-miner-%s-windows-%s.zip", o.Latest, goarch)
		}
		return fmt.Sprintf("kind-miner-%s-%s-%s.tar.gz", o.Latest, goos, goarch)
	default:
		return ""
	}
}

// AssetURL is where Asset downloads from, or "" where there is none. Like
// URL it is built from a fixed prefix and a tag Parse accepted, so it can
// only ever name a file on the project's own releases.
func (o Offer) AssetURL(goos, goarch string) string {
	a := o.Asset(goos, goarch)
	if a == "" {
		return ""
	}
	return releaseDownloadURL + o.Latest + "/" + a
}

// ArchiveDir is the directory an archive unpacks into.
func (o Offer) ArchiveDir(goos, goarch string) string {
	return fmt.Sprintf("kind-miner-%s-%s-%s", o.Latest, goos, goarch)
}

// unameArch is the architecture as `uname -m` spells it, which is how the
// AppImage is named.
func unameArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	default:
		return goarch
	}
}
