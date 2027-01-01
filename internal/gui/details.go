package gui

import (
	"math"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"
)

// disclosure is a one-item accordion that says when it is opened or closed,
// which Fyne's own does not.
type disclosure struct {
	widget.Accordion
	onToggle func(open bool)
}

func newDisclosure(title string, detail fyne.CanvasObject, onToggle func(open bool)) *disclosure {
	d := &disclosure{onToggle: onToggle}
	d.Items = []*widget.AccordionItem{widget.NewAccordionItem(title, detail)}
	d.ExtendBaseWidget(d)
	return d
}

func (d *disclosure) CreateRenderer() fyne.WidgetRenderer {
	d.ExtendBaseWidget(d)
	return &disclosureRenderer{WidgetRenderer: d.Accordion.CreateRenderer(), d: d, open: d.Items[0].Open}
}

// disclosureRenderer notices the toggle in Refresh: every way of opening or
// closing an accordion ends there, and so do refreshes that change nothing.
type disclosureRenderer struct {
	fyne.WidgetRenderer
	d    *disclosure
	open bool
}

func (r *disclosureRenderer) Refresh() {
	r.WidgetRenderer.Refresh()
	// The accordion asks for a repaint of itself, which is not the object in
	// the window: that is the disclosure around it.
	canvas.Refresh(r.d)
	if open := r.d.Items[0].Open; open != r.open {
		r.open = open
		if r.d.onToggle != nil {
			r.d.onToggle(open)
		}
	}
}

// detailsRoom remembers how much taller opening the details made the window,
// so that closing them gives back exactly that. Going back to a set size, or
// to the smallest that fits, would undo a resize the user made by hand.
type detailsRoom struct {
	mu      sync.Mutex
	grew    float32
	toggles int // counts toggles, so a shrink overtaken by a reopening stops
	owed    bool
}

// opened notes that content height units tall now needs at least min.
//
// The growth is rounded up because Fyne rounds a window up to a whole unit.
// Giving back the exact figure left the window a unit taller every time.
func (r *detailsRoom) opened(height, min float32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toggles++
	if r.owed {
		// Reopened before the window had shrunk, so it never grew again: what
		// it grew the first time is still what closing has to give back.
		r.owed = false
		return
	}
	r.grew = max(0, float32(math.Ceil(float64(min-height))))
}

// closed returns how much height to give back, and the toggle it belongs to.
func (r *detailsRoom) closed() (give float32, toggle int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toggles++
	r.owed = r.grew > 0
	return r.grew, r.toggles
}

// stillOwed reports whether the shrink for toggle is still wanted.
func (r *detailsRoom) stillOwed(toggle int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.owed && r.toggles == toggle
}

// settle marks the shrink for toggle as done.
func (r *detailsRoom) settle(toggle int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.toggles == toggle {
		r.owed, r.grew = false, 0
	}
}

// The shrink is checked every shrinkDelay, a few frames, for shrinkTries.
// That is over two seconds because a window behind another is only drawn about
// once a second, and the frame giveBack waits for comes no sooner.
const (
	shrinkDelay = 60 * time.Millisecond
	shrinkTries = 40
)

// onDetails keeps the window in step with the details. Fyne grows a window
// whose content no longer fits but never shrinks it back, so closing them
// left a tall window with the spare height in the chart.
func (d *dashboard) onDetails(open bool) {
	if open {
		d.room.opened(d.object.Size().Height, d.object.MinSize().Height)
		return
	}
	give, toggle := d.room.closed()
	if give <= 0 || d.u.win == nil {
		return
	}
	go d.giveBack(d.u.win, give, toggle)
}

// giveBack makes the window give units shorter.
//
// It waits first. When the content's minimum drops, Fyne's next frame passes
// the new minimum to the window manager and then sets the window to the size
// it last had, so a shrink asked for at once is refused or undone. Nothing
// says when that frame has been, hence asking again until the shrink holds,
// and only while the window is still at its open height: any other height is
// the user resizing it, who must not be fought.
func (d *dashboard) giveBack(win fyne.Window, give float32, toggle int) {
	open := win.Canvas().Size().Height
	held := 0
	for i := 0; i < shrinkTries && held < 2; i++ {
		time.Sleep(shrinkDelay)
		if !d.room.stillOwed(toggle) {
			return
		}
		size := win.Canvas().Size()
		if size.Height != open {
			held++
			continue
		}
		held = 0
		win.Resize(fyne.NewSize(size.Width, open-give))
	}
	d.room.settle(toggle)
}
