package core

import (
	"strings"
	"testing"
	"time"

	"github.com/d-Martian/Kind-Miner/internal/advisory"
	"github.com/d-Martian/Kind-Miner/internal/config"
)

func TestHoldsFromTwoSources(t *testing.T) {
	cases := []struct {
		name  string
		holds map[string]string
		want  string
	}{
		{"nothing holds", map[string]string{}, ""},
		{"the island alone", map[string]string{"island": "p2pool has not synced the sidechain yet"}, "p2pool has not synced the sidechain yet"},
		{"the update first, since the user can act on it",
			map[string]string{"island": "no peers", "advisory": "Update needed: p2pool 4.17 is below the safe minimum, 4.18"},
			"Update needed: p2pool 4.17 is below the safe minimum, 4.18; no peers"},
		{"a lost network is one fault, not also an island",
			map[string]string{"island": "p2pool has no peers", "connection": "no network connection"}, "no network connection"},
	}
	for _, c := range cases {
		if got := combineHolds(c.holds); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReleasingOneHoldKeepsTheOther(t *testing.T) {
	s := New(config.Defaults())
	s.setHold("advisory", "Update needed")
	s.setHold("island", "no peers")
	s.setHold("island", "") // the island check sees a healthy chain
	if got := combineHolds(s.holds); got != "Update needed" {
		t.Errorf("after the island released: %q — its release cleared the advisory's hold", got)
	}
}

func TestEngineVersionsForTheAdvisory(t *testing.T) {
	t.Setenv("STATE_DIRECTORY", t.TempDir())
	exe, _ := bundle(t, false)
	cfg := config.Defaults()
	cfg.P2PoolBinPath = "/opt/my-p2pool/p2pool"
	s := New(cfg)
	if err := s.resolveEngines(exe, true, func(Step) {}); err != nil {
		t.Fatal(err)
	}
	if s.bin.versions["xmrig"] != "6.26.0" {
		t.Errorf("the bundled xmrig's version = %q", s.bin.versions["xmrig"])
	}
	if v, ok := s.bin.versions["p2pool"]; ok {
		t.Errorf("the user's own p2pool has a version, %q; the advisory could stop it", v)
	}
}

// The offer follows the manifest as it is re-applied: a newer release named
// is offered, and the offer goes once the manifest stops counting.
func TestUpdateOfferFollowsTheAdvisory(t *testing.T) {
	old := appVersion
	t.Cleanup(func() { appVersion = old })
	SetVersion("v0.2.0-rc11")

	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	m := advisory.Manifest{Serial: 2, Issued: now.Add(-time.Hour), Expires: now.Add(30 * 24 * time.Hour), Latest: "v0.2.0-rc12"}
	s := New(config.Defaults())

	s.applyAdvisory(m, true, now, now)
	o, ok := s.Update()
	if !ok || o.Latest != "v0.2.0-rc12" || o.Running != "v0.2.0-rc11" {
		t.Errorf("a newer release named: offer %+v, %v", o, ok)
	}
	if !strings.HasSuffix(o.URL(), "/releases/tag/v0.2.0-rc12") {
		t.Errorf("the offer's link %q is not the release's page", o.URL())
	}

	s.applyAdvisory(m, true, now, m.Expires)
	if _, ok := s.Update(); ok {
		t.Error("an expired advisory still offers its release")
	}

	m.Latest = "v0.2.0-rc11"
	s.applyAdvisory(m, true, now, now)
	if _, ok := s.Update(); ok {
		t.Error("the running release was offered as an update to itself")
	}

	SetVersion("dev")
	m.Latest = "v9.0.0"
	s.applyAdvisory(m, true, now, now)
	if _, ok := s.Update(); ok {
		t.Error("a development build was told to update")
	}
}
