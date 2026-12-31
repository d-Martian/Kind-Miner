# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

kind-miner is a single-binary Monero miner (Go + Fyne GUI) that mines on P2Pool
over Tor using only the CPU the user isn't using. The product promise is
*restraint*: the miner must be unnoticeable, and must be visibly seen to get out
of the way. Most of the non-obvious design below exists to serve that promise.

## Commands

```sh
go build ./...                              # compile everything
make build                                  # the real binary, with release flags
go test ./...                               # full suite; no display needed
go test ./internal/scheduler -run TestDecide # one test
go test ./internal/gui -run TestScreensRender -v

make reproduce        # the linux release archive, in the pinned build container (podman)
make verify-repro     # build twice locally, compare SHA256 — fast determinism check
make vendor           # only for the Flatpak build; vendor/ is gitignored, and reproduce.sh ignores it (-mod=mod)
make build-minerd     # the headless daemon: pure Go, CGO_ENABLED=0, no Fyne
```

The GUI uses cgo (Fyne/GLFW/OpenGL), so the build host needs GL/X11/Wayland dev
headers — see README "Building from source" for the per-distro package list.
Go 1.26+.

Regenerating the AppStream/README screenshots (a capture utility, skipped in
normal runs — it renders through Fyne's software test driver, so no display or
supervisor is involved). Run from the repo root; the path must be absolute:

```sh
KM_SHOT_DIR="$PWD/assets/screenshots" go test -mod=mod ./internal/gui -run TestCaptureScreenshots
```

There is no linter configured and no lint step in CI.

## Architecture

Layering is strict and worth preserving: **presentation never talks to
subprocesses.**

```
cmd/kind-miner  → decides UI mode (GUI / tray / headless), owns signals
cmd/kind-minerd → the headless daemon (init/run/status/doctor/pair); pure Go, never imports internal/gui;
                  with no config, `run` waits to be set up from a desktop (setup.go)
  internal/core → Supervisor: owns the whole mining stack for one config
    internal/autoinstall → the engine pins; downloads + SHA256-verifies them for unpackaged builds
    internal/engine      → XMRig, P2Pool, Monerod, Tor subprocesses
    internal/scheduler   → the 2s control loop that decides how much CPU mining gets
      internal/monitor   → CPU / battery / temp / idle / session-lock / power samplers
      internal/kindness  → the presets (ceiling + fall/rise rates)
      internal/stats     → rolling history ring, feeds the chart
    internal/hub         → household hub: cert + tokens, pairing code, pinned-TLS API, LAN search
    internal/rollout     → packaged engines: probation, health verdict, which pair to run
    internal/advisory    → the signed advisory manifest: minisign check, policy, Tor fetch
    internal/update      → newest release (from the advisory) vs this build; how this install upgrades
  internal/gui  → Fyne window, dashboard, settings, tray (reads via Supervisor)
```

`core.Supervisor` is the seam that makes three front-ends possible: it reports
startup progress through a callback and **returns errors instead of exiting**,
so the GUI can show a progress screen and an error dialog where the terminal
build prints and dies. Anything that calls `os.Exit` or `log.Fatal` below
`cmd/` breaks this.

### The control loop (internal/scheduler)

Every 2s: sample the machine, compute a *continuous* CPU allowance, hand it to
the miner as a duty fraction.

```
target  = kindness ceiling − CPU used by everything except the miner
allowed = allowed + (target − allowed) × (falling ? Fall : Rise)
duty    = allowed ÷ (miner's full-tilt share of the machine)
```

Three things here are load-bearing and easy to undo by accident:

- **Fall ≫ Rise.** Symmetric smoothing oscillates against bursty desktop load
  and the user feels every swing. Fast down, slow up is the entire trick.
- **Hard vs soft zero.** A hard stop (manual pause, battery, temperature limit)
  zeroes the allowance instantly. A *soft* zero — a transient spike leaving no
  headroom — only pulls it down at the fall rate. Without that split, one
  background task every few seconds resets the allowance before it can ever
  accumulate and the miner idles forever on a 95%-free machine. This was a real
  observed failure, not a hypothetical.
- **The idle gate.** Until the keyboard/mouse have been quiet for
  `idle_full_after_seconds`, the ceiling is clamped to Ghost's regardless of
  preset. CPU load alone can't tell "reading a page" from "away".

### Throttling is duty-cycling, never re-threading

`XMRig.SetDuty` suspends/resumes the process (SIGSTOP/SIGCONT) on a 500ms
period. RandomX spends ~3s allocating its dataset on every launch, so anything
that restarts xmrig to throttle it re-initialises forever and never hashes; the
scheduler's `miner` interface has no restart for exactly that reason.

Which cores the duty cycle applies to is a separate, slower choice: xmrig runs
from a watched `xmrig.json`, and `XMRig.SetLayout` rewrites its thread list.
Measured on 6.26, xmrig re-threads in ~7 ms and keeps the dataset. The
scheduler uses it to move between a small layout while the user is present
(E-cores on hybrid parts) and a full one when they are away
(`scheduler/layout.go`, from sysfs topology). The one exception is memory: a suspended miner still holds its ~2.3 GB
dataset, so under memory pressure the scheduler stops the process outright and
starts it again only after a long calm (`scheduler/memory.go`, via the separate
`starter` interface). Shutdown uses `XMRig.Close`, which refuses a later
`Start`, so that restart can never outlive the app.

### Testability pattern

Policy is extracted into pure functions — `decide`, `approach`, `thermalFactor`,
`dutyFor`, `stateForDuty`, `decideMode` — and dependencies are narrow interfaces
(`miner`, `idleSource`, `idleBackend`, `lockBackend`). Tests are table-driven
with prose case names describing the *behaviour*, and never spawn a subprocess,
touch a clock, or need a desktop. Keep new policy in that shape.

### Fyne 2.5.3 constraints (internal/gui)

The pinned version shapes a lot of this code; don't "clean it up" without
bumping Fyne:

- No `fyne.Do`, so background goroutines mutate widgets and call `Refresh`
  directly. A bump to 2.6 should route these through `fyne.Do`.
- No chart widget and no path API — the dashboard plot is rasterised with
  `x/image/vector` into a `canvas.Raster` (`chart.go`, `chartdraw.go`).
- No card/tile/pill widgets — composed by hand in `widgets.go`.
- Fyne's tray cannot refresh a single item — changing one label re-applies the
  whole menu with new item IDs, which closes it if open — and Fyne 2.8 still
  works this way. So on Linux/BSD kind-miner drives `fyne.io/systray` itself
  (`tray_systray.go`): items are created once and updated in place. macOS and
  Windows keep Fyne's tray (`tray_fyne.go`, re-apply guarded by
  `shouldReapplyMenu`), because there systray needs the native event loop Fyne
  owns. Both render the same `trayView` (`tray.go`).
- `setScreen` re-asserts window size on every screen swap, because Fyne shrinks
  the window to content minimum on `SetContent` and never grows it back.

User-facing prose lives in `copy.go`; display formatting in `format.go`.
Every string the GUI shows goes through Fyne's `lang.L`, keyed by its English
text, with one file per language in `internal/gui/translations/` (`i18n.go`).
Write whole sentences with `%s` placeholders rather than joining fragments, so
a translation can order its own words. After changing any shown text,
regenerate `en.json` (`KM_UPDATE_TRANSLATIONS=1 go test ./internal/gui -run
TestTranslationKeys`) and add the key to every other language;
`TestTranslationsMatchEnglish` fails until each has it with the same verbs in
the same order, and `TestScreensFitInEveryLanguage` fails if a translation
widens a screen past its window. Reasons from the scheduler and the island
and connection checks are made below the GUI in English and translated by `reasonText`, which
recognises them by their exported constants. The house rule in `format.go`: never show more precision than the number deserves,
and show `—` rather than a zero for "unknown" (a modelled figure next to a
measured one is indistinguishable from a real measurement).

### Platform code

Per-OS files with build tags, in one of two shapes: a four-way split
(`*_linux.go` / `*_darwin.go` / `*_windows.go` / `*_other.go`, the last guarded
by `//go:build !linux && !darwin && !windows`) where each OS differs, or a
`*_unix.go` / `*_windows.go` pair where they don't. Either way every capability
has a fallback for platforms it isn't implemented on, and monitors must degrade
rather than fail: a sampler that cannot answer returns the value that changes
nothing, and where a fact is genuinely unknowable the API returns a `known`
bool (`Session.Locked`, `Power.Watts`) so callers can't read "not locked" or
"0 W" as a fact.

## Invariants that span files

- **Build flags in three places** must stay in sync: `Makefile`
  (`GO_BUILD_FLAGS`), `scripts/reproduce.sh`, and
  `.github/workflows/release.yml` (macOS/Windows). The linux GUI and the
  .deb are built by `scripts/release-gui-linux.sh` / `release-deb.sh` in the
  digest-pinned container `packaging/buildenv/Containerfile` (Debian 12 by
  digest, packages from one snapshot.debian.org moment, Go by SHA256) — the
  same scripts `scripts/rebuild-release.sh` runs on a second machine. Change
  those recipes, never inline a build in the workflow, or a rebuilder stops
  matching. Archive flags have one home:
  `scripts/package.sh`. See REPRODUCIBLE.md.
- **Dependency pins in three places**: `internal/autoinstall/deps.json` (source
  of truth, embedded and verified at runtime), `scripts/download-xmrig.sh`,
  `scripts/download-p2pool.sh` — plus p2pool's source tarball in
  `engines/p2pool/sources.lock`, and the Flathub engine modules in
  `flatpak/flathub/engines.yml`. Runtime never follows `/releases/latest` —
  moving a version requires editing `deps.json`. XMRig has no linux-arm64
  prebuilt, so its absence is intentional.
- **xmrig is also built from source** (`scripts/build-xmrig.sh`, recipe in
  `engines/xmrig/`), with exactly two patches: no minimum donation (upstream's
  1% floor connects outside Tor) and THP advice for the RandomX cache. Its pins
  live in `engines/xmrig/sources.lock`, whose xmrig version must match
  `deps.json`; the script refuses to build when they differ. Each architecture
  is built on its own kind of machine; CI (`xmrig-build.yml`) builds twice on
  native x86_64 and aarch64 runners and fails if the hashes differ. A full
  build takes ~7 minutes.
- **`kindness.Level` strings are the on-disk config format.** Renaming one needs
  an entry in `aliases` (see `greedy` → `full`) so old configs migrate.
  `internal/kindness` is also the source of truth for UI ordering and labels —
  add a preset there, not in the GUI.
- **Config migration is one-way and silent**: `Load` applies it (e.g.
  `throttle_sensitivity` → `kindness`) and `Save` drops the dead key via
  `omitempty`. `Load` also has to distinguish "key absent" from "key set to the
  default", which is why `Kindness` is blanked before unmarshalling.
- Changing config keys touches `config.example.yaml` and the config block in
  `docs/configuration.md`; the settings window groups the same keys and must say when a change
  needs a restart (wallet, mode, node, sidechain) versus taking effect live
  (kindness, chart, pause conditions — via `Scheduler.UpdateRuntime`).
- **The hub's user guide is `docs/hub.md`**: setup, pairing codes, the
  `pair --name` pools block (also what a mining proxy uses), the onion,
  ports and trust. A change to `internal/hub`, `cmd/kind-minerd` setup/pair, or
  the hub config keys must keep it true.
- **p2pool listens on one stratum port.** Given two (3333 and the hub's
  18087) 4.18 panics, so a hub moves its own miner onto the hub port over
  loopback; TLS is detected per connection. `Supervisor.stratumPort` owns this.
- **Two config homes for the service.** `/etc/kind-miner/config.yaml` (root's,
  over SSH, loaded as a credential — the unit loads the *directory*, since a
  missing credential file stops the unit) wins over
  `/var/lib/kind-miner/config.yaml` (written by a desktop's setup). Only the
  second may be changed through the hub API; `configFor` and `pushable` in
  `cmd/kind-minerd` own this.
- **Packaged builds never download engines.** The AppImage and Flatpak carry
  them in `<prefix>/lib/kind-miner/engines`, the .deb in
  `/opt/kind-miner/engines`, each with an `engines.json`; `core/engines.go`
  finds them beside the executable and then refuses to download. Both desktop
  scripts refuse to build without a staged bundle
  (`go run ./tools/stage-engines`, which takes p2pool and Tor from the same
  pins autoinstall verifies). Resolved engine paths stay out of the config:
  an AppImage's mount point changes every launch. The Flathub manifest
  cannot use the podman xmrig build, so `flatpak/flathub/engines.yml` builds
  the engines from source as modules (xmrig with the same two patches, p2pool
  and its libuv/libzmq from p2pool's source release, Tor) into the same
  `/app/lib/kind-miner/engines`; its pins must move with the others.
- **Bundling makes us a GPLv3 distributor** of xmrig and p2pool, so every
  release publishes their source (`scripts/source-tarballs.sh`, the `sources`
  job): the xmrig tarball rebuilds offline from itself, and p2pool's own
  source release is pinned in `engines/p2pool/sources.lock`, whose version
  must move with `deps.json`.
- **The .deb** (`scripts/build-deb.sh`, `packaging/deb/`) ships the engines in
  `/opt/kind-miner/engines`; its maintainer scripts keep the replaced pair in
  `engines.previous`, and `cmd/kind-minerd/engines.go` + `internal/rollout`
  decide which to run. A rollback only goes to a pair recorded as healthy.
  The repository publishes from `pages.yml` on *release published*, never
  on tag, because releases are drafts until reviewed; its key's public half is
  `packaging/deb/kind-miner.asc`, the private half the `APT_SIGNING_KEY`
  secret (`scripts/make-apt-key.sh`, run once). The desktop app has its own
  .deb, `kind-miner` (`scripts/build-deb-desktop.sh`, `packaging/deb-desktop/`,
  amd64, in `/opt/kind-miner-desktop`): it shares that repository, key and pin
  file, and conflicts with `kind-minerd`, so a machine never runs two miners.
- **The advisory** (`internal/advisory`, `core/advisory.go`) is signed
  offline with minisign's legacy mode (`-l`, plain Ed25519 — the default
  needs BLAKE2b, which would be our first x/crypto dependency); the public key
  is `internal/advisory/minisign.pub`, empty until `scripts/make-advisory-key.sh`
  runs, and empty means no advisory is trusted. `scripts/sign-advisory.sh`
  signs `advisory/manifest.json`; `pages.yml` verifies and publishes it with
  the apt repository, since a Pages deploy replaces the whole site. It holds
  the miner only through `Supervisor.setHold`, which shares the scheduler's
  one hold with the island and connection checks. A manifest lives at most 60 days, so it
  must be re-signed within that even when nothing changes. Its `latest` is
  the newest release tag, which drives the GUI's "Update available" and
  `kind-minerd status`: set it and re-sign at every release, or every copy
  goes on thinking it is current. It is a tag only — `internal/update` builds
  the link from a fixed prefix, so the key can never name a download — and
  the release asset names in `update.Offer.Asset` must move with the
  release recipes.
- `p2poolapi.go` parses p2pool's JSON stat files; field names are tied to the
  pinned p2pool version and need re-checking when that pin moves.
- **p2pool keeps serving jobs after it loses its node**, so xmrig's hashrate
  says nothing about the connection. `core/connection.go` judges it by
  `zmq_last_active`, which p2pool also resets on every successful reconnect;
  behind the Tor relay that is every attempt, so there `Relay.LastHeard` is
  the figure that counts. A connection fault must never fail an engine
  probation (`observe` in `cmd/kind-minerd/engines.go`).

## Conventions

Comments in this codebase explain *why*, often at paragraph length, and
frequently record the failure that motivated the design. That density is
deliberate — match it when touching policy code, and skip it for plumbing.

Commits are sentence-case and imperative ("Wait for the user to go idle before
mining at full speed"), no conventional-commits prefixes. Work lands on
`feat/*` branches via PR to `main`.

## Project skills

`.claude/skills/` carries four workflows specific to this repo:
`monero-miner-dependency-updater` (XMRig/P2Pool version bumps — it knows the
three pin sites), `reproducible-builds-review`, `codeberg-cicd`, and
`codeberg-release`. Prefer them over ad-hoc edits for those tasks. Note the
project migrated hosting from Codeberg to GitHub, so the Codeberg skills
describe a platform this repo no longer primarily uses.
