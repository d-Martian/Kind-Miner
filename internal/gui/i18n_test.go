package gui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/lang"
	"fyne.io/fyne/v2/test"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/core"
	"github.com/d-Martian/Kind-Miner/internal/kindness"
	"github.com/d-Martian/Kind-Miner/internal/scheduler"
	"github.com/d-Martian/Kind-Miner/internal/update"
)

// languages are the translations kind-miner ships, by file name, with the
// LANGUAGE value that picks each.
var languages = map[string]string{
	"fr.json":      "fr",
	"es.json":      "es",
	"zh-Hans.json": "zh_CN",
	"eo.json":      "eo",
}

// sourceKeys collects every key the GUI asks lang.L for: the literal or
// package-level constant passed to it in this package's source, and the
// reasons, steps and preset blurbs the translating helpers look up at run time.
func sourceKeys(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	consts := map[string]string{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
				for _, sp := range g.Specs {
					vs := sp.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if i < len(vs.Values) {
							if bl, ok := vs.Values[i].(*ast.BasicLit); ok && bl.Kind == token.STRING {
								consts[n.Name], _ = strconv.Unquote(bl.Value)
							}
						}
					}
				}
			}
		}
	}

	// These look keys up from values only known at run time; what they can be
	// asked for is listed below.
	dynamic := map[string]bool{"reasonText": true, "stepText": true, "blurbText": true}
	keys := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, _ := d.(*ast.FuncDecl)
			ast.Inspect(d, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "L" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "lang" {
					return true
				}
				switch a := call.Args[0].(type) {
				case *ast.BasicLit:
					s, _ := strconv.Unquote(a.Value)
					keys[s] = true
					return true
				case *ast.Ident:
					if s, ok := consts[a.Name]; ok {
						keys[s] = true
						return true
					}
				}
				if fn == nil || !dynamic[fn.Name.Name] {
					t.Errorf("%s: lang.L is given something that is neither a literal nor a constant, so its translations cannot be checked", fset.Position(call.Pos()))
				}
				return true
			})
		}
	}
	for _, r := range staticReasons {
		keys[r] = true
	}
	for _, r := range reasonFormats {
		keys[r] = true
	}
	for _, s := range allSteps {
		keys[s.String()] = true
	}
	for _, p := range kindness.All() {
		keys[p.Blurb] = true
	}
	for _, k := range fyneKeys {
		keys[k] = true
	}
	return keys
}

func readTranslations(t *testing.T, name string) map[string]string {
	t.Helper()
	data, err := translations.ReadFile("translations/" + name)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// TestTranslationKeys checks en.json against the source. Regenerate it after
// changing any user-facing text:
//
//	KM_UPDATE_TRANSLATIONS=1 go test ./internal/gui -run TestTranslationKeys
func TestTranslationKeys(t *testing.T) {
	keys := sourceKeys(t)
	if os.Getenv("KM_UPDATE_TRANSLATIONS") != "" {
		en := map[string]string{}
		for k := range keys {
			en[k] = k
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(en); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("translations/en.json", buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	en := readTranslations(t, "en.json")
	for k := range keys {
		if _, ok := en[k]; !ok {
			t.Errorf("en.json is missing %q; regenerate it (see this test's comment)", k)
		}
	}
	for k := range en {
		if !keys[k] {
			t.Errorf("en.json has %q, which nothing asks for any more; regenerate it", k)
		}
	}
}

var verb = regexp.MustCompile(`%[-+# 0]*[0-9]*(\.[0-9]+)?[a-zA-Z%×]`)

// Every translation must carry exactly the English keys, with the same
// formatting verbs in the same order and the same space at either end, since
// some of them are pieces joined to others.
func TestTranslationsMatchEnglish(t *testing.T) {
	en := readTranslations(t, "en.json")
	entries, err := translations.ReadDir("translations")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != "en.json" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) != len(languages) {
		t.Errorf("translations %v, want one for each of %v", names, languages)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			if _, ok := languages[name]; !ok {
				t.Errorf("%s is not in languages, so no test picks it", name)
			}
			tr := readTranslations(t, name)
			for k := range en {
				v, ok := tr[k]
				switch {
				case !ok:
					t.Errorf("missing %q", k)
					continue
				case strings.TrimSpace(v) == "" && strings.TrimSpace(k) != "":
					t.Errorf("empty translation of %q", k)
				}
				if got, want := verb.FindAllString(v, -1), verb.FindAllString(k, -1); strings.Join(got, " ") != strings.Join(want, " ") {
					t.Errorf("%q has verbs %v, want %v as in %q", v, got, want, k)
				}
				lead := func(s string) string { return s[:len(s)-len(strings.TrimLeft(s, " "))] }
				trail := func(s string) string { return s[len(strings.TrimRight(s, " ")):] }
				if lead(v) != lead(k) || trail(v) != trail(k) {
					t.Errorf("%q does not keep the spaces around %q", v, k)
				}
				if strings.Contains(v, "{{") {
					t.Errorf("%q would be read as a template", v)
				}
			}
			for k := range tr {
				if _, ok := en[k]; !ok {
					t.Errorf("%q is not a key any more", k)
				}
			}
		})
	}
}

// useLanguage switches the GUI's language for the rest of the test. Fyne
// chooses when translations are added, from the environment.
func useLanguage(t *testing.T, tag string) {
	t.Helper()
	t.Cleanup(func() { _ = lang.AddTranslationsFS(translations, "translations") })
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANGUAGE", tag)
	if err := lang.AddTranslationsFS(translations, "translations"); err != nil {
		t.Fatal(err)
	}
}

func TestEveryLanguageIsPicked(t *testing.T) {
	for name, tag := range languages {
		t.Run(name, func(t *testing.T) {
			useLanguage(t, tag)
			want := readTranslations(t, name)[OnboardStart]
			if got := lang.L(OnboardStart); got != want {
				t.Errorf("LANGUAGE=%s: %q, want %q", tag, got, want)
			}
		})
	}
}

// Translations run longer than English, and canvas.Text does not wrap, so a
// long one widens its screen; Fyne then grows the window to fit and never
// shrinks it back. Every screen must fit its window in every language,
// English included, with the longest things the dashboard's header says.
func TestScreensFitInEveryLanguage(t *testing.T) {
	a := test.NewApp()
	a.Settings().SetTheme(kindTheme{})
	all := map[string]string{"en": "en_US"}
	for name, tag := range languages {
		all[name] = tag
	}
	for name, tag := range all {
		t.Run(name, func(t *testing.T) {
			useLanguage(t, tag)
			cfg := config.Defaults()
			cfg.Wallet = sampleAddress
			u := &uiApp{app: a, sup: core.New(cfg)}

			check := func(what string, o fyne.CanvasObject, size fyne.Size) {
				t.Helper()
				if w := o.MinSize().Width; w > size.Width {
					t.Errorf("%s is %.0f wide, in a window %.0f wide", what, w, size.Width)
				}
			}

			dash := u.dashboardScreen()
			u.dash.offerUpdate(true)
			u.dash.hash.SetLabel(hashTileCaption(true, scheduler.ReasonP2PoolSyncing))
			balanced := kindness.Get(kindness.Balanced)
			for _, h := range []string{
				fmt.Sprintf(lang.L(statusGentleCoresCountdown), 8, 16, 16, balanced.Label, formatCountdown(299)),
				fmt.Sprintf(lang.L(statusGentleCores), 8, 16, balanced.Label),
				fmt.Sprintf(lang.L("Standing by · %s · resumes on its own"), reasonText(fmt.Sprintf(scheduler.ReasonBusyFormat, 100))),
				fmt.Sprintf(lang.L("Standing by · %s · resumes on its own"), reasonText(scheduler.ReasonP2PoolSyncing)),
				lang.L("Paused — nothing runs until you resume"),
			} {
				u.dash.pill.Set(h, colorAccent)
				check(fmt.Sprintf("the dashboard saying %q", h), dash, windowSize)
			}
			for _, r := range []string{
				core.ReasonNodeSilent, core.ReasonNetworkDown, core.ReasonP2PoolStopped,
				core.ReasonHubNodeSilent, core.ReasonHubNetworkDown, core.ReasonHubP2PoolStopped,
			} {
				h := fmt.Sprintf(lang.L("Standing by · %s · resumes when it clears"), reasonText(r))
				u.dash.pill.Set(h, colorWarn)
				check(fmt.Sprintf("the dashboard saying %q", h), dash, windowSize)
			}
			// The four tiles are as wide as the widest, so a word too long for
			// this one would widen the window by four times the difference.
			for _, words := range []string{
				lang.L(linkConnected), lang.L(linkSyncing), lang.L(linkNoPeers), faultLabel(core.NodeSilent),
				faultLabel(core.NetworkDown), faultLabel(core.P2PoolStopped),
				lang.L("Your p2pool"), lang.L(hubUnreachable), lang.L(hubWrongCert), lang.L(hubConnected),
			} {
				u.dash.link.SetWords(words)
				check(fmt.Sprintf("the dashboard with its tile saying %q", words), dash, windowSize)
			}
			check("onboarding", onboardingPane(cfg)(), onboardingSize)
			check("the progress screen", u.progressScreen(core.StepStartP2Pool), setupSize)
			check("the error screen", u.errorScreen(errRender), setupSize)

			for _, how := range []update.Install{update.AppImage, update.Flatpak, update.DebDesktop, update.Archive} {
				o := offerFor(how)
				steps := upgradeSteps(o, "linux", "amd64", "/home/u/km/kind-miner", "/home/u/km.AppImage")
				check(fmt.Sprintf("the update steps for install %d", how), u.updateContent(o, steps), updateDialogSize)
			}
			win := offerFor(update.Archive)
			check("the update steps on Windows", u.updateContent(win, upgradeSteps(win, "windows", "amd64", `C:\\Users\\u\\km\\kind-miner.exe`, "")), updateDialogSize)

			u.showSettings()
			check("settings", u.settingsWin.Content(), u.settingsWin.Canvas().Size())
			u.settingsWin.Close()
		})
	}
}

func TestReasonText(t *testing.T) {
	useLanguage(t, "fr")
	fr := readTranslations(t, "fr.json")
	tests := []struct {
		name   string
		reason string
		want   string
	}{
		{
			name:   "a fixed reason is translated",
			reason: scheduler.ReasonOnBattery,
			want:   fr[scheduler.ReasonOnBattery],
		},
		{
			name:   "a reason with a figure keeps the figure",
			reason: fmt.Sprintf(scheduler.ReasonBusyFormat, 95),
			want:   fmt.Sprintf(fr[scheduler.ReasonBusyFormat], 95),
		},
		{
			name:   "an island hold keeps its height",
			reason: fmt.Sprintf(core.IslandOwnChainFormat, 20),
			want:   fmt.Sprintf(fr[core.IslandOwnChainFormat], 20),
		},
		{
			name:   "a lost connection is translated",
			reason: core.ReasonNodeSilent,
			want:   fr[core.ReasonNodeSilent],
		},
		{
			name:   "an advisory's own words are shown as they came",
			reason: "release 1.4.2 has a known fault; update to 1.4.3",
			want:   "release 1.4.2 has a known fault; update to 1.4.3",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reasonText(tt.reason); got != tt.want {
				t.Errorf("reasonText(%q) = %q, want %q", tt.reason, got, tt.want)
			}
		})
	}
}
