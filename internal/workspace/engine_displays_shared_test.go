package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/platform"
)

// These tests are for what two of Bench's windows do at the same time
// (decision 79): an item that both show, a zoom in one while the user is in
// the other, and what happens in a window that the user isn't in.

// sharedZed returns a harness with Code in the main window and Research on
// the monitor, and Code's Zed window in both, with its item, its window, and
// the tabs' indexes.
func sharedZed(t *testing.T) (h *harness, item string, zed platform.WindowID, code, research int) {
	t.Helper()
	h = displaysHarness(t, setup{})
	code, research = h.tabIndex("Code"), h.tabIndex("Research")
	mustOK(t, h.e.SwitchTab(code))
	h.settle()
	zed = h.windowID(zedID, "bench — switch.go")
	item = h.itemOf(zed)
	mustOK(t, h.e.AddItemToTab(item, research))
	h.settle()
	return h, item, zed, code, research
}

// showIn makes an item its pane's active item in a tab, and arranges.
func (h *harness) showIn(item string, tab int) {
	h.t.Helper()
	h.e.lock()
	h.e.model.ShowInPane(item, tab)
	h.e.arrangeLocked(arrangeOpts{})
	h.e.unlock()
	h.settle()
}

// placed returns how many times Bench has set a window's frame.
func (h *harness) placed(id platform.WindowID) int {
	n := 0
	for _, c := range h.p.Calls() {
		if c.Method == "SetFrame" && c.Window == id {
			n++
		}
	}
	return n
}

func TestSharedWindowStaysInTheActiveWindow(t *testing.T) {
	h, item, zed, code, research := sharedZed(t)
	h.showIn(item, research)
	h.showIn(item, code)

	// Both tabs show it. The user is in the main window, which has it, and
	// arranging again moves it nowhere.
	if f := h.frameOf(zed); !within(f, builtIn.Visible) || h.isParked(zed) {
		t.Fatalf("Zed at %+v, parked %v; want it docked in the main window", f, h.isParked(zed))
	}
	h.p.ResetCalls()
	mustOK(t, h.e.SetMode(string(layout.ModeAuto)))
	h.settle()
	if n := h.placed(zed); n != 0 {
		t.Errorf("Bench moved Zed's window %d times as it arranged again", n)
	}

	// In the monitor's window, Research has it.
	mustOK(t, h.e.SwitchTab(research))
	h.settle()
	if f := h.frameOf(zed); !within(f, dell.Visible) || h.isParked(zed) {
		t.Errorf("Zed at %+v, parked %v; want it docked on the monitor", f, h.isParked(zed))
	}
}

func TestSharedWindowGoesWhereAPaneShowsIt(t *testing.T) {
	h, item, zed, code, research := sharedZed(t)
	// Research, on the monitor, shows it, and Code, which the user is in,
	// has it behind another sub-tab.
	mustOK(t, h.e.MoveItem("w5", code, h.e.model.PaneIn(code, item).ID, string(layout.Center)))
	h.showIn(item, research)
	if p := h.e.model.PaneIn(code, item); p.Active == item {
		t.Fatal("Code's pane should show the terminal")
	}
	if f := h.frameOf(zed); !within(f, dell.Visible) || h.isParked(zed) {
		t.Errorf("Zed at %+v, parked %v; want it on the monitor, where a pane shows it", f, h.isParked(zed))
	}
	// Its focus is followed there: the user is in the monitor's window.
	mustOK(t, h.p.FocusWindow(zed))
	h.settle()
	v := h.view()
	if v.Active != dellKey || v.Current != code {
		t.Errorf("active %q, the main window's tab %d; want the monitor's window, and Code still in the main window", v.Active, v.Current)
	}
	if p := h.e.model.PaneIn(code, item); p.Active == item {
		t.Error("Code's pane shows Zed now, though the user clicked it on the monitor")
	}
}

func TestZoomLastsWhileItsTabShows(t *testing.T) {
	h := displaysHarness(t, setup{})
	code, research, comms := h.tabIndex("Code"), h.tabIndex("Research"), h.tabIndex("Comms")
	mustOK(t, h.e.SwitchTab(research))
	h.settle()
	mustOK(t, h.e.ZoomPane(""))
	h.settle()
	zoomed := h.view().Windows[0].Display.Zoomed
	if zoomed == "" {
		t.Fatal("Research has no zoomed pane")
	}
	// Going to the main window, and another tab there, leaves the zoom.
	mustOK(t, h.e.UseWindow(""))
	mustOK(t, h.e.SwitchTab(code))
	mustOK(t, h.e.SwitchTab(comms))
	h.settle()
	if got := h.view().Windows[0].Display.Zoomed; got != zoomed {
		t.Errorf("in the main window, the monitor's zoomed pane is %q, want %q", got, zoomed)
	}
	if h.em.menuBars()[len(h.em.menuBars())-1].Zoomed {
		t.Error("the Pane menu says that the main window's pane is zoomed")
	}
	mustOK(t, h.e.UseWindow(dellKey))
	mustErr(t, h.e.GrowPane(), errResizeZoomed.Error())
	mustOK(t, h.e.ShowAllPanes())
	h.settle()
	if got := h.view().Windows[0].Display.Zoomed; got != "" {
		t.Errorf("after Show All Panes, %q is zoomed", got)
	}
}

func TestShowInTabGoesToTheTabsWindow(t *testing.T) {
	h := displaysHarness(t, setup{})
	code, research := h.tabIndex("Code"), h.tabIndex("Research")
	mustOK(t, h.e.SwitchTab(code))
	h.settle()
	obsidian := h.windowID(obsidianID, "Daily note")
	item := h.itemOf(obsidian)
	mustOK(t, h.e.ShowInTab(research, item))
	h.settle()
	v := h.view()
	if v.Active != dellKey || v.Current != code {
		t.Errorf("active %q, main window's tab %d; want the monitor's window, and Code in the main window", v.Active, v.Current)
	}
	if p := h.e.model.PaneIn(research, item); h.e.model.Tab(research).Focus != p.ID || p.Active != item {
		t.Error("Obsidian's pane should be focused, and show it")
	}
	mustErr(t, h.e.ShowInTab(code, item), errNotInPane.Error())
	mustErr(t, h.e.ShowInTab(9, item), errNoTab(9).Error())
	mustErr(t, h.e.ShowInTab(code, "w999"), errGone.Error())

	mustOK(t, h.e.RearrangeTab(code))
	h.settle()
	if v := h.view(); v.Active != "" || h.em.lastToast() != "Rearranged Code" {
		t.Errorf("active %q, toast %q; want Code rearranged in the main window", v.Active, h.em.lastToast())
	}
	mustErr(t, h.e.RearrangeTab(9), errNoTab(9).Error())
}

func TestShellHearsTheActiveWindowAtOnce(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Research")))
	mustOK(t, h.e.UseWindow(""))
	mustOK(t, h.e.UseWindow(""))
	// No time has passed, so the View waits still.
	got := h.em.activeWindows()
	if want := []string{dellKey, ""}; !slices.Equal(got[max(0, len(got)-2):], want) {
		t.Errorf("active windows %q, want them to end with %q", got, want)
	}
}

func TestMenusAreForTheActiveWindow(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Code")))
	h.settle()
	mustOK(t, h.e.SwitchTab(h.tabIndex("Research")))
	h.settle()
	v, mb := h.view(), h.em.menuBars()[len(h.em.menuBars())-1]
	d := v.Windows[0].Display
	if mb.Pane.ID != d.Focus || mb.Arrange != d.Arrange {
		t.Errorf("the Pane menu is for pane %q, arranging %+v; want the monitor's %q and %+v", mb.Pane.ID, mb.Arrange, d.Focus, d.Arrange)
	}
	if mb.Pane.Item == "" || h.e.model.PaneIn(h.tabIndex("Research"), mb.Pane.Item) == nil {
		t.Errorf("the Pane menu is for item %q, want one of Research's", mb.Pane.Item)
	}
}

func TestPreviewPlacesInTheDisplaysWindow(t *testing.T) {
	h := displaysHarness(t, setup{})
	h.p.SetScreenRecordingAllowed(true)
	h.e.lock()
	h.e.cfg.Settings.LivePreviews = true
	h.e.unlock()
	brave := h.itemOf(h.windowID(braveID, "Wails v3 docs"))
	anchor := layout.Rect{X: 2300, Y: 50, W: 100, H: 30}
	mustOK(t, h.e.ShowWindowPreview(dellKey, brave, anchor))
	p, ok := h.p.PreviewShown()
	if !ok || p.Anchor != anchor || p.Target.Content != dell.Visible {
		t.Errorf("preview %+v, want it at %+v in the monitor's window, %+v", p, anchor, dell.Visible)
	}
	mustOK(t, h.e.ShowPreview(brave, anchor))
	if p, _ := h.p.PreviewShown(); p.Target.Content != (layout.Rect{}) {
		t.Errorf("the main window's preview has content %+v", p.Target.Content)
	}
}

func TestDropOnTheMonitorMakesATabThere(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Code")))
	h.settle()
	// The shell makes the window that got the drop the active one first.
	mustOK(t, h.e.UseWindow(dellKey))
	dir := filepath.Join(t.TempDir(), "notes")
	mustOK(t, os.Mkdir(dir, 0o755))
	mustOK(t, h.e.DropFiles(DropTarget{Kind: DropNewTab}, []string{dir}))
	h.settle()
	made := h.tabIndex("notes")
	if v := h.view(); v.Tabs[made].Window != dellKey || v.Active != dellKey {
		t.Errorf("the new tab is in window %q, active %q; want the monitor's", v.Tabs[made].Window, v.Active)
	}
	if got := h.savedConfig().Tabs[made].Screen; got != dell.Name {
		t.Errorf("config.toml's screen for the new tab: %q", got)
	}
}

func TestClosedWindowsTerminalViewIsForgotten(t *testing.T) {
	h := displaysHarness(t, setup{})
	h.terms.mu.Lock()
	h.terms.views["w5"] = map[string]bool{dellKey: true}
	h.terms.mu.Unlock()
	mustOK(t, h.p.UnplugScreen(dell.ID))
	h.settle()
	h.terms.mu.Lock()
	defer h.terms.mu.Unlock()
	if h.terms.views["w5"][dellKey] {
		t.Error("the monitor's window still counts as a view of the terminal")
	}
}

func TestTabPropertiesKeepTheMainWindowsLastTab(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.MoveTabToScreen(h.tabIndex("Code"), dell.Name))
	h.settle()
	comms := h.tabIndex("Comms")
	screen := dell.Name
	draft := TabDraft{Name: "Comms", Preset: layout.PresetCustom, Screen: &screen}
	mustErr(t, h.e.SaveTab(comms, draft), errMainKeepsTab.Error())
	// Its other properties can change.
	screen = ""
	draft.Name = "Chat"
	mustOK(t, h.e.SaveTab(comms, draft))
}

func TestCoveringADisplaysWindow(t *testing.T) {
	c := strings.Replace(displaysConfig(t), "new_windows = \"app-pane\"", "new_windows = \"float\"", 1)
	h := displaysHarness(t, setup{config: c})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Code")))
	h.settle()
	open := func(app, title string) platform.WindowID {
		w, err := h.p.OpenWindow(app, title, platform.WithFrame(layout.Rect{X: dell.Visible.X + 100, Y: dell.Visible.Y + 100, W: 400, H: 300}))
		mustOK(t, err)
		h.settle()
		if _, free := h.e.unmanaged[w.ID]; !free {
			t.Fatalf("%s should be in no tab", title)
		}
		return w.ID
	}
	// Obsidian has a window docked on the monitor, though the user is in the
	// main window. Another app over the monitor's window has none.
	open(obsidianID, "scratch")
	h.p.AddApp("com.apple.Preview", "Preview")
	open("com.apple.Preview", "shot.png")
	h.comeForward()
	if h.p.IsHidden(obsidianID) {
		t.Error("Bench hid Obsidian, whose window is docked on the monitor")
	}
	if !h.p.IsHidden("com.apple.Preview") {
		t.Error("Preview's window still covers the monitor's window")
	}
}

func TestClosingInAnotherWindowClosesUpItsPane(t *testing.T) {
	c := displaysConfig(t)
	c = strings.Replace(c, "name = \"Comms\"\n", "name = \"Comms\"\nscreen = \"DELL U2723QE\"\n", 1)
	h := displaysHarness(t, setup{config: c})
	comms := h.tabIndex("Comms")
	mustOK(t, h.e.SwitchTab(comms))
	mustOK(t, h.e.UseWindow(""))
	h.settle()
	slack := h.pageID("Slack")
	_, err := h.e.CloseItem(slack, true, false)
	mustOK(t, err)
	h.settle()
	v := h.view()
	if v.Windows[0].Current != comms {
		t.Fatalf("the monitor shows tab %d, want Comms", v.Windows[0].Current)
	}
	checked := 0
	for _, p := range v.Windows[0].Display.Panes {
		it := h.e.model.Items[p.Active]
		switch {
		case it == nil:
		case it.Kind == KindWeb:
			checked++
			if wv := h.p.WebViews()[it.ID]; !wv.Visible || wv.Frame != p.Body {
				t.Errorf("%s's page is at %+v, want it to fill its pane, %+v", it.App, wv.Frame, p.Body)
			}
		case it.WindowID != 0:
			checked++
			want := p.Body
			want.X, want.Y = want.X+dell.Visible.X, want.Y+dell.Visible.Y
			if f := h.frameOf(it.WindowID); f != want {
				t.Errorf("%s's window is at %+v, want it to fill its pane, %+v", it.App, f, want)
			}
		}
	}
	if checked == 0 {
		t.Error("no pane on the monitor shows anything")
	}
	if got := h.view().Active; got != "" {
		t.Errorf("closing a page on the monitor took the user to window %q", got)
	}
}

func TestDragRestsOnOneWindowsPane(t *testing.T) {
	win := &benchWin{key: dellKey}
	a, b := dropTarget{pane: layout.CompactPaneID}, dropTarget{pane: layout.CompactPaneID, win: win}
	if a.place() == b.place() {
		t.Error("the \"tabs\" views of two windows are the same drop target")
	}
}

func TestReloadedCompactBelowChoosesAfresh(t *testing.T) {
	h := displaysHarness(t, setup{})
	h.e.lock()
	defer h.e.unlock()
	w := h.e.wins[0]
	for _, c := range []struct {
		below float64
		want  layout.SizeClass
	}{
		{h.e.winWidthLocked(w) + 1, layout.Compact},
		// A class kept from before would stay compact, this close to it.
		{h.e.winWidthLocked(w) - 1, layout.Wide},
	} {
		h.e.cfg = h.e.cfg.Clone()
		h.e.cfg.Settings.CompactBelow = c.below
		h.e.chooseSizeClassLocked()
		if w.autoClass != c.want {
			t.Errorf("compact below %v: size class %s, want %s", c.below, w.autoClass, c.want)
		}
	}
}
