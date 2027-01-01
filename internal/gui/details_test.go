package gui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/d-Martian/Kind-Miner/internal/config"
	"github.com/d-Martian/Kind-Miner/internal/core"
)

func TestDetailsRoom(t *testing.T) {
	const needs = 700 // what the content needs with the details open
	tests := []struct {
		name  string
		steps func(r *detailsRoom) (give float32)
		want  float32
	}{
		{"closing gives back what opening took", func(r *detailsRoom) float32 {
			r.opened(540, needs)
			give, _ := r.closed()
			return give
		}, 160},
		// Fyne rounds the grown window up, so the exact 159.5 would leave it a
		// unit taller after every open and close.
		{"a part of a unit is given back whole", func(r *detailsRoom) float32 {
			r.opened(540, needs-0.5)
			give, _ := r.closed()
			return give
		}, 160},
		{"a window already tall enough keeps its size", func(r *detailsRoom) float32 {
			r.opened(900, needs)
			give, _ := r.closed()
			return give
		}, 0},
		{"a shrink that finished is not asked for twice", func(r *detailsRoom) float32 {
			r.opened(540, needs)
			_, toggle := r.closed()
			r.settle(toggle)
			r.opened(900, needs)
			give, _ := r.closed()
			return give
		}, 0},
		// The window is still at its open height, so measuring again would say
		// it never grew, and it would stay tall for good.
		{"reopened before it shrank, it still owes the first growth", func(r *detailsRoom) float32 {
			r.opened(540, needs)
			r.closed()
			r.opened(needs, needs)
			give, _ := r.closed()
			return give
		}, 160},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if give := tt.steps(&detailsRoom{}); give != tt.want {
				t.Errorf("gives back %.0f, want %.0f", give, tt.want)
			}
		})
	}
}

func TestReopeningCallsOffTheShrink(t *testing.T) {
	var r detailsRoom
	r.opened(540, 700)
	_, toggle := r.closed()
	if !r.stillOwed(toggle) {
		t.Fatal("the shrink was called off with the details still closed")
	}
	r.opened(700, 700)
	if r.stillOwed(toggle) {
		t.Error("the window would shrink under details that are open again")
	}
}

// Refreshes happen for many reasons; only opening and closing may be reported.
func TestDisclosureReportsOnlyToggles(t *testing.T) {
	test.NewApp()
	var got []bool
	d := newDisclosure("Details", widget.NewLabel("x"), func(open bool) { got = append(got, open) })
	w := test.NewWindow(container.NewVBox(d))
	defer w.Close()

	d.Refresh()
	d.Open(0)
	d.Refresh()
	d.Close(0)
	d.Refresh()
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("reported %v, want [true false]", got)
	}
}

func TestClosingDetailsShrinksTheWindow(t *testing.T) {
	a := test.NewApp()
	a.Settings().SetTheme(kindTheme{})
	cfg := config.Defaults()
	cfg.Wallet = sampleAddress
	w := test.NewWindow(nil)
	defer w.Close()
	u := &uiApp{app: a, win: w, sup: core.New(cfg)}
	u.setScreen(u.dashboardScreen(), windowSize)
	before := w.Canvas().Size()

	d := findDisclosure(t, u.dash.object)
	d.Open(0)
	// The test window does not grow by itself, as a real one does.
	open := u.dash.object.MinSize().Height + before.Height - u.dash.object.Size().Height
	if open <= before.Height {
		t.Fatalf("the open details need %.0f and the window is %.0f: nothing to give back", open, before.Height)
	}
	w.Resize(fyne.NewSize(before.Width, open))

	d.Close(0)
	deadline := time.Now().Add(2 * time.Second)
	for w.Canvas().Size().Height > before.Height+1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.Canvas().Size(); got.Height > before.Height+1 || got.Height < before.Height-1 || got.Width != before.Width {
		t.Errorf("the window is %v once the details are closed, was %v before", got, before)
	}
}

// stubbornWindow ignores its first resizes, as a real window does until Fyne
// has drawn the frame that lowers its minimum size.
type stubbornWindow struct {
	fyne.Window
	ignore, asked int
	onIgnored     func()
}

func (w *stubbornWindow) Resize(size fyne.Size) {
	w.asked++
	if w.asked > w.ignore {
		w.Window.Resize(size)
	} else if w.onIgnored != nil {
		w.onIgnored()
	}
}

func TestGiveBackAsksUntilTheShrinkHolds(t *testing.T) {
	test.NewApp()
	w := test.NewWindow(widget.NewLabel("x"))
	defer w.Close()
	w.Resize(fyne.NewSize(760, 885))

	d := &dashboard{}
	d.room.opened(540, 865)
	give, toggle := d.room.closed()
	d.giveBack(&stubbornWindow{Window: w, ignore: 8}, give, toggle)
	if got := w.Canvas().Size().Height; got != 560 {
		t.Errorf("the window is %.0f tall, want 560", got)
	}
}

func TestGiveBackLeavesAResizeByHandAlone(t *testing.T) {
	test.NewApp()
	w := test.NewWindow(widget.NewLabel("x"))
	defer w.Close()
	w.Resize(fyne.NewSize(760, 885))

	d := &dashboard{}
	d.room.opened(540, 865)
	give, toggle := d.room.closed()
	byHand := func() { w.Resize(fyne.NewSize(760, 950)) }
	d.giveBack(&stubbornWindow{Window: w, ignore: 1, onIgnored: byHand}, give, toggle)
	if got := w.Canvas().Size().Height; got != 950 {
		t.Errorf("the window is %.0f tall, want the 950 the user dragged it to", got)
	}
}

func findDisclosure(t *testing.T, o fyne.CanvasObject) *disclosure {
	t.Helper()
	var find func(o fyne.CanvasObject) *disclosure
	find = func(o fyne.CanvasObject) *disclosure {
		switch o := o.(type) {
		case *disclosure:
			return o
		case *fyne.Container:
			for _, c := range o.Objects {
				if d := find(c); d != nil {
					return d
				}
			}
		}
		return nil
	}
	d := find(o)
	if d == nil {
		t.Fatal("the dashboard has no details")
	}
	return d
}
