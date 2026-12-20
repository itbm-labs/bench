package workspace

import (
	"strings"
	"testing"
	"time"
)

// A focus that a busy app reports late, after the keyboard has gone to
// another window, isn't followed to the other tab.
func TestLateFocusIsNotFollowed(t *testing.T) {
	h := newHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(1))
	h.advance(2 * time.Second)
	pkgs := h.windowID(braveID, "Go packages")
	ev := h.focusEvent(pkgs)
	ev.App.Hidden, ev.App.Active = false, true // As when Brave reported it.
	// By the time Bench hears of it, the user is typing in Zed.
	mustOK(t, h.p.FocusWindow(h.windowID(zedID, "bench — switch.go")))
	h.p.DrainEvents()
	h.e.handle(ev)
	h.drain()
	if got := h.view().Current; got != 1 {
		t.Errorf("current: %d, want Code: the focus had moved on", got)
	}
}

// Showing a tab parks an app's windows in other tabs while it shows the
// app's window in this one, and the focus that this gives a parked window
// is Bench's own: it doesn't switch back.
func TestFocusOfAWindowThatASwitchParkedIsNotFollowed(t *testing.T) {
	h := newHarness(t, setup{})
	docs := h.windowID(braveID, "Wails v3 docs")
	mustOK(t, h.e.MoveItemToTab(h.itemOf(docs), 1))
	mustOK(t, h.e.SwitchTab(1))
	h.advance(2 * time.Second)
	mustOK(t, h.e.SwitchTab(2))
	// Brave gives the keyboard back to the window it had last, which the
	// switch has just parked.
	mustOK(t, h.p.FocusWindow(docs))
	h.drain()
	if got := h.view().Current; got != 2 {
		t.Fatalf("current: %d, want Research: the focus was Bench's doing", got)
	}
	// Later, the same focus is the user's, and is followed.
	h.advance(2 * time.Second)
	mustOK(t, h.p.FocusWindow(h.windowID(braveID, "Go packages")))
	h.drain()
	mustOK(t, h.p.FocusWindow(docs))
	h.drain()
	if got := h.view().Current; got != 1 {
		t.Errorf("current: %d, want Code, where the user went", got)
	}
}

// Focus that keeps moving between windows in different tabs stops being
// followed, so that the screen doesn't flash between the tabs, and a toast
// says so. Following starts again after a pause.
func TestFocusLoopBetweenTabsIsStopped(t *testing.T) {
	h := newHarness(t, setup{})
	zed := h.windowID(zedID, "bench — switch.go")
	pkgs := h.windowID(braveID, "Go packages")
	h.advance(2 * time.Second)
	want := []int{1, 2, 1, 2}
	for i, tab := range want {
		w := zed
		if tab == 2 {
			w = pkgs
		}
		mustOK(t, h.p.FocusWindow(w))
		h.drain()
		if got := h.view().Current; got != tab {
			t.Fatalf("follow %d: current %d, want %d", i+1, got, tab)
		}
		h.advance(1100 * time.Millisecond)
	}
	// The fifth in a few seconds is a loop.
	mustOK(t, h.p.FocusWindow(zed))
	h.drain()
	if got := h.view().Current; got != 2 {
		t.Fatalf("current: %d, want Research: following should stop", got)
	}
	if toast := h.em.lastToast(); !strings.HasPrefix(toast, "Stopped following Zed") {
		t.Errorf("toast: %q", toast)
	}
	// Still paused a moment later.
	h.advance(2 * time.Second)
	mustOK(t, h.p.FocusWindow(pkgs))
	h.drain()
	mustOK(t, h.p.FocusWindow(zed))
	h.drain()
	if got := h.view().Current; got != 2 {
		t.Fatalf("current: %d, want Research while following is paused", got)
	}
	// After the pause, focus is followed again.
	h.advance(followLoopPause)
	mustOK(t, h.p.FocusWindow(pkgs))
	h.drain()
	mustOK(t, h.p.FocusWindow(zed))
	h.drain()
	if got := h.view().Current; got != 1 {
		t.Errorf("current: %d, want Code after the pause", got)
	}
}
