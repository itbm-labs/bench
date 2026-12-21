package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/itbm/bench/internal/config"
	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/platform"
	"github.com/itbm/bench/internal/shortcuts"
)

// The tests of the windows that Bench opens on other displays, for the
// tabs that belong to them (decision 79). Bench's main window fills the
// built-in display, and the monitor is to its right (see
// engine_return_test.go).

// dellKey is the key of the monitor's window.
const dellKey = winPrefix + "7"

// dellArea is the pane area of the monitor's window, in its content
// coordinates, as its page reports it.
var dellArea = layout.Rect{Y: 40, W: 2560, H: 1340}

// displaysConfig returns the example config with Research on the monitor.
func displaysConfig(t *testing.T) string {
	t.Helper()
	c := exampleConfig(t)
	from := "name = \"Research\"\n"
	if !strings.Contains(c, from) {
		t.Fatal("the example config has no Research tab")
	}
	return strings.Replace(c, from, from+"screen = \"DELL U2723QE\"\n", 1)
}

// displaysHarness returns a harness with Bench filling the built-in
// display, the monitor plugged in, and the monitor's window's pane area
// reported.
func displaysHarness(t *testing.T, s setup) *harness {
	t.Helper()
	s.screen = builtIn
	if s.config == "" {
		s.config = displaysConfig(t)
	}
	h := newHarness(t, s)
	h.p.PlugScreen(dell)
	h.settle()
	if wins, _ := h.em.screenWindows(); len(wins) == 1 {
		mustOK(t, h.e.SetWindowPaneArea(wins[0].Key, dellArea))
		h.settle()
	}
	return h
}

// tabIndex returns the index of the tab with a name.
func (h *harness) tabIndex(name string) int {
	h.t.Helper()
	i := slices.IndexFunc(h.view().Tabs, func(t TabView) bool { return t.Name == name })
	if i < 0 {
		h.t.Fatalf("there's no tab named %s", name)
	}
	return i
}

// frameOf returns a window's frame, as the platform has it.
func (h *harness) frameOf(id platform.WindowID) layout.Rect {
	h.t.Helper()
	w, err := h.p.Window(id)
	if err != nil {
		h.t.Fatalf("window %d: %v", id, err)
	}
	return w.Frame
}

// within reports whether r is inside area.
func within(r, area layout.Rect) bool {
	return r.X >= area.X && r.Y >= area.Y && r.X+r.W <= area.X+area.W && r.Y+r.H <= area.Y+area.H
}

func TestTabShowsInItsDisplaysWindow(t *testing.T) {
	h := displaysHarness(t, setup{})
	wins, _ := h.em.screenWindows()
	want := []ScreenWindow{{Key: dellKey, Screen: dell.Name, Frame: dell.Visible}}
	if !slices.Equal(wins, want) {
		t.Fatalf("windows %+v, want %+v", wins, want)
	}
	research, code := h.tabIndex("Research"), h.tabIndex("Code")
	mustOK(t, h.e.SwitchTab(code))
	h.settle()

	v := h.view()
	if v.Current != code || v.Active != "" {
		t.Errorf("the main window shows tab %d, active %q, want Code in the main window", v.Current, v.Active)
	}
	if got := v.Tabs[research]; got.Window != dellKey || got.Screen != dell.Name || got.ScreenAway {
		t.Errorf("Research's window %q, display %q, away %v", got.Window, got.Screen, got.ScreenAway)
	}
	if len(v.Windows) != 1 || v.Windows[0].Current != research || v.Windows[0].Display.Area != dellArea {
		t.Fatalf("the View's windows: %+v", v.Windows)
	}
	if v.Windows[0].SizeClass != "wide" || v.SizeClass != "compact" {
		t.Errorf("size classes: monitor %s, built-in %s; want wide and compact", v.Windows[0].SizeClass, v.SizeClass)
	}
	wantScreens := []ScreenView{{Name: builtIn.Name, Main: true}, {Name: dell.Name, Window: dellKey}}
	if !slices.Equal(v.Screens, wantScreens) {
		t.Errorf("screens %+v, want %+v", v.Screens, wantScreens)
	}

	// Both tabs show at once: Zed on the built-in display, and Brave and
	// Obsidian on the monitor.
	zed := h.windowID(zedID, "bench — switch.go")
	brave := h.windowID(braveID, "Wails v3 docs")
	obsidian := h.windowID(obsidianID, "Daily note")
	if f := h.frameOf(zed); !within(f, builtIn.Visible) || h.isParked(zed) {
		t.Errorf("Zed at %+v, want it docked on the built-in display", f)
	}
	for _, id := range []platform.WindowID{brave, obsidian} {
		if f := h.frameOf(id); !within(f, dell.Visible) || h.isParked(id) {
			t.Errorf("window %d at %+v, want it docked on the monitor", id, f)
		}
	}
}

func TestSwitchingGoesToTheTabsWindow(t *testing.T) {
	h := displaysHarness(t, setup{})
	research, code, comms := h.tabIndex("Research"), h.tabIndex("Code"), h.tabIndex("Comms")
	mustOK(t, h.e.SwitchTab(code))
	h.settle()

	mustOK(t, h.e.SwitchTab(research))
	h.settle()
	v := h.view()
	if v.Active != dellKey || v.Current != code {
		t.Fatalf("after switching to Research: active %q, main window's tab %d; want the monitor's window, and Code in the main window", v.Active, v.Current)
	}
	// The step stays in the monitor's window, which has one tab.
	mustOK(t, h.e.StepTab(1))
	h.settle()
	if got := h.view().Active; got != dellKey {
		t.Errorf("after a step, active %q", got)
	}

	// The main window's tab changes, and the monitor's stays.
	mustOK(t, h.e.UseWindow(""))
	mustOK(t, h.e.SwitchTab(comms))
	h.settle()
	v = h.view()
	if v.Current != comms || v.Active != "" || v.Windows[0].Current != research {
		t.Errorf("after switching to Comms: main %d, active %q, monitor %d", v.Current, v.Active, v.Windows[0].Current)
	}
	// Brave stays docked on the monitor.
	if brave := h.windowID(braveID, "Wails v3 docs"); h.isParked(brave) || !within(h.frameOf(brave), dell.Visible) {
		t.Errorf("Brave at %+v, parked %v", h.frameOf(brave), h.isParked(brave))
	}
	// Comms' pages show in the main window, and none in the monitor's.
	for id, wv := range h.p.WebViews() {
		if wv.Visible && wv.View.Window != "" {
			t.Errorf("page %s shows in window %q", id, wv.View.Window)
		}
	}
}

func TestPagesShowInTheirDisplaysWindow(t *testing.T) {
	c := displaysConfig(t)
	c = strings.Replace(c, "name = \"Comms\"\n", "name = \"Comms\"\nscreen = \"DELL U2723QE\"\n", 1)
	h := displaysHarness(t, setup{config: c})
	slack := h.pageID("Slack")
	wv, ok := h.p.WebViews()[slack]
	if !ok || !wv.Visible || wv.View.Window != dellKey {
		t.Fatalf("Slack's page: %+v, want it shown in the monitor's window", wv)
	}
	if !within(wv.Frame, layout.Rect{W: dellArea.W, H: dellArea.Y + dellArea.H}) {
		t.Errorf("Slack's page at %+v, want it in the monitor's window's pane area", wv.Frame)
	}
	// The monitor's window raised for a dialog hides its pages, and the
	// user is in it now.
	mustOK(t, h.e.SetWindowOverlay(dellKey, true))
	if wv := h.p.WebViews()[slack]; wv.Visible {
		t.Error("Slack's page shows while the monitor's window is raised")
	}
	if !h.p.WindowRaised(dellKey) || h.view().Active != dellKey {
		t.Errorf("raised %v, active %q", h.p.WindowRaised(dellKey), h.view().Active)
	}
	mustOK(t, h.e.SetWindowOverlay(dellKey, false))
	h.settle()
	if wv := h.p.WebViews()[slack]; !wv.Visible {
		t.Error("Slack's page doesn't show again")
	}
}

func TestDisplaysTabsCollapseAndComeBack(t *testing.T) {
	h := displaysHarness(t, setup{})
	research := h.tabIndex("Research")
	mustOK(t, h.e.SwitchTab(research))
	h.settle()

	mustOK(t, h.p.UnplugScreen(dell.ID))
	h.settle()
	if wins, _ := h.em.screenWindows(); len(wins) != 0 {
		t.Fatalf("after the monitor went, windows %+v", wins)
	}
	want := "DELL U2723QE isn't connected, so Research is in Bench's main window until it's back."
	if got := h.em.lastToast(); got != want {
		t.Errorf("toast %q, want %q", got, want)
	}
	v := h.view()
	if tv := v.Tabs[research]; tv.Window != "" || !tv.ScreenAway {
		t.Errorf("Research's window %q, away %v", tv.Window, tv.ScreenAway)
	}
	if v.Current != research || v.Active != "" {
		t.Errorf("the main window shows tab %d, active %q; want Research", v.Current, v.Active)
	}
	brave := h.windowID(braveID, "Wails v3 docs")
	if f := h.frameOf(brave); !within(f, builtIn.Visible) || h.isParked(brave) {
		t.Errorf("Brave at %+v, want it docked on the built-in display", f)
	}

	h.p.PlugScreen(dell)
	h.settle()
	wins, _ := h.em.screenWindows()
	if len(wins) != 1 || wins[0].Key != dellKey {
		t.Fatalf("after the monitor came back, windows %+v", wins)
	}
	if got, want := h.em.lastToast(), "Research is back on DELL U2723QE."; got != want {
		t.Errorf("toast %q, want %q", got, want)
	}
	v = h.view()
	if v.Active != dellKey || v.Current == research {
		t.Errorf("active %q, main window's tab %d; want Research back on the monitor", v.Active, v.Current)
	}
	// It saved nothing: config.toml still has Research on the monitor.
	if got := h.savedConfig().Tabs[research].Screen; got != dell.Name {
		t.Errorf("config.toml's screen for Research: %q", got)
	}
}

func TestMoveTabToScreen(t *testing.T) {
	h := displaysHarness(t, setup{})
	code := h.tabIndex("Code")
	mustOK(t, h.e.SwitchTab(code))
	h.settle()

	mustOK(t, h.e.MoveTabToScreen(code, "dell u2723qe"))
	h.settle()
	if got, want := h.em.lastToast(), "Moved Code to DELL U2723QE."; got != want {
		t.Errorf("toast %q, want %q", got, want)
	}
	v := h.view()
	if v.Tabs[code].Window != dellKey || v.Active != dellKey {
		t.Errorf("Code's window %q, active %q; want Code on the monitor, still current", v.Tabs[code].Window, v.Active)
	}
	if got := h.savedConfig().Tabs[code].Screen; got != dell.Name {
		t.Errorf("config.toml's screen for Code: %q", got)
	}
	zed := h.windowID(zedID, "bench — switch.go")
	if f := h.frameOf(zed); !within(f, dell.Visible) {
		t.Errorf("Zed at %+v, want it on the monitor", f)
	}

	mustOK(t, h.e.Undo(h.em.lastUndo(t)))
	h.settle()
	if got := h.view().Tabs[code].Window; got != "" {
		t.Errorf("after Undo, Code's window %q", got)
	}
	if got := h.savedConfig().Tabs[code].Screen; got != "" {
		t.Errorf("after Undo, config.toml's screen for Code: %q", got)
	}

	// The main window's display is no display: the tab goes where the main
	// window goes.
	research := h.tabIndex("Research")
	mustOK(t, h.e.MoveTabToScreen(research, builtIn.Name))
	h.settle()
	if got := h.savedConfig().Tabs[research].Screen; got != "" {
		t.Errorf("config.toml's screen for Research: %q, want none", got)
	}
	if wins, _ := h.em.screenWindows(); len(wins) != 0 {
		t.Errorf("windows %+v, want none", wins)
	}
	mustErr(t, h.e.MoveTabToScreen(research, "Studio Display"), "Studio Display isn't connected.")
}

func TestMainWindowKeepsATab(t *testing.T) {
	c := exampleConfig(t)
	c = strings.ReplaceAll(c, "[[tab]]\n", "[[tab]]\nscreen = \"DELL U2723QE\"\n")
	h := displaysHarness(t, setup{config: c})
	v := h.view()
	if v.Tabs[0].Window != "" {
		t.Errorf("the first tab is in window %q, want the main window", v.Tabs[0].Window)
	}
	for _, tv := range v.Tabs[1:] {
		if tv.Window != dellKey {
			t.Errorf("%s is in window %q", tv.Name, tv.Window)
		}
	}

	h2 := displaysHarness(t, setup{})
	mustOK(t, h2.e.MoveTabToScreen(h2.tabIndex("Code"), dell.Name))
	h2.settle()
	mustErr(t, h2.e.MoveTabToScreen(h2.tabIndex("Comms"), dell.Name),
		"Bench's main window needs a tab of its own. Move another tab to its display first.")
}

func TestMainWindowOnTheDisplayShowsItsTabs(t *testing.T) {
	h := displaysHarness(t, setup{})
	toasts := h.em.toastCount()
	h.moveBench(dell.Visible)
	h.settle()
	if wins, _ := h.em.screenWindows(); len(wins) != 0 {
		t.Errorf("with the main window on the monitor, windows %+v", wins)
	}
	if got := h.em.toastCount(); got != toasts {
		t.Errorf("Bench said %q", h.em.lastToast())
	}
	if tv := h.view().Tabs[h.tabIndex("Research")]; tv.Window != "" || tv.ScreenAway {
		t.Errorf("Research's window %q, away %v", tv.Window, tv.ScreenAway)
	}
}

func TestDisplaysWindowRemembersItsTab(t *testing.T) {
	c := displaysConfig(t)
	c = strings.Replace(c, "name = \"Code\"\n", "name = \"Code\"\nscreen = \"DELL U2723QE\"\n", 1)
	h := displaysHarness(t, setup{config: c})
	research, code := h.tabIndex("Research"), h.tabIndex("Code")
	if got := h.view().Windows[0].Current; got != code {
		t.Fatalf("the monitor's window shows tab %d, want its first, Code", got)
	}
	mustOK(t, h.e.SwitchTab(research))
	h.settle()
	mustOK(t, h.p.UnplugScreen(dell.ID))
	h.settle()
	h.p.PlugScreen(dell)
	h.settle()
	if got := h.view().Windows[0].Current; got != research {
		t.Errorf("after the monitor came back, its window shows tab %d, want Research", got)
	}
	h.e.lock()
	saved := h.e.screenTabs[dell.Name]
	h.e.unlock()
	if saved != "Research" {
		t.Errorf("the tab remembered for the monitor: %q", saved)
	}
}

func TestOneDisplayHasNoWindows(t *testing.T) {
	h := newHarness(t, setup{screen: builtIn, config: displaysConfig(t)})
	if wins, n := h.em.screenWindows(); len(wins) != 0 || n != 1 {
		t.Errorf("windows %+v after %d calls, want one call with none", wins, n)
	}
	v := h.view()
	if tv := v.Tabs[h.tabIndex("Research")]; !tv.ScreenAway || tv.Window != "" {
		t.Errorf("Research: away %v, window %q", tv.ScreenAway, tv.Window)
	}
	if len(v.Screens) != 1 || !v.Screens[0].Main {
		t.Errorf("screens %+v", v.Screens)
	}
	// A config.toml without screens has no displays in the View.
	plain := newHarness(t, setup{screen: builtIn})
	if got := plain.view().Screens; got != nil {
		t.Errorf("screens %+v, want none", got)
	}
}

func TestTabPropertiesSetTheDisplay(t *testing.T) {
	h := displaysHarness(t, setup{})
	code := h.tabIndex("Code")
	tv := h.view().Tabs[code]
	screen := dell.Name
	mustOK(t, h.e.SaveTab(code, TabDraft{Name: tv.Name, Preset: layout.PresetCustom, SmallScreens: tv.SmallScreens, Colour: tv.Colour, Screen: &screen}))
	h.settle()
	if got := h.view().Tabs[code].Window; got != dellKey {
		t.Errorf("Code's window %q", got)
	}
	// A rename without a display keeps it.
	mustOK(t, h.e.SaveTab(code, TabDraft{Name: "Coding", Preset: layout.PresetCustom, SmallScreens: tv.SmallScreens, Colour: tv.Colour}))
	h.settle()
	if got := h.savedConfig().Tabs[code]; got.Name != "Coding" || got.Screen != dell.Name {
		t.Errorf("config.toml's tab: %q on %q", got.Name, got.Screen)
	}
	bad := "Studio Display"
	mustErr(t, h.e.SaveTab(code, TabDraft{Name: "Coding", Preset: layout.PresetCustom, Screen: &bad}), "Studio Display isn't connected.")
}

func TestScreenTabsSaved(t *testing.T) {
	h := displaysHarness(t, setup{})
	h.e.Close()
	data, err := os.ReadFile(filepath.Join(h.dir, config.StateFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"screenTabs"`) || !strings.Contains(string(data), `"DELL U2723QE": "Research"`) {
		t.Errorf("state.json has no tab for the monitor:\n%s", data)
	}
}

// TestDisplaysTabSplitsForItsOwnWindow checks that splitting a pane goes by
// the size of the window that shows the tab: on a wide monitor, a pane of
// the top-level row gets a neighbour in that row, though the main window is
// small enough for the stack view.
func TestDisplaysTabSplitsForItsOwnWindow(t *testing.T) {
	c := strings.Replace(displaysConfig(t), "sizes = [60, 40]\nsmall_screens = \"tabs\"\n", "sizes = [60, 40]\n", 1)
	h := displaysHarness(t, setup{config: c})
	research := h.tabIndex("Research")
	mustOK(t, h.e.SwitchTab(research))
	h.settle()
	tab := h.e.model.Tab(research)
	if tab.SmallScreens == layout.Tabs || h.view().SizeClass != "compact" {
		t.Fatalf("small screens %q, main window %s; want the stack view in a compact window", tab.SmallScreens, h.view().SizeClass)
	}
	_, err := h.e.SplitPane(layout.Leaves(tab.Root)[0].ID, string(layout.Right))
	mustOK(t, err)
	if n := len(tab.Root.Children); n != 3 {
		t.Errorf("the tab's row has %d panes, want 3 side by side", n)
	}
}

// TestCloseWaitsForDisplaysWindowToBeLowered checks that a window that Bench
// is to close while a display's window is raised is asked once that window is
// lowered, or has closed as its display went.
func TestCloseWaitsForDisplaysWindowToBeLowered(t *testing.T) {
	lowered := map[string]func(h *harness) error{
		"lowered":   func(h *harness) error { return h.e.SetWindowOverlay(dellKey, false) },
		"reloaded":  func(h *harness) error { _, err := h.e.ReadyWindow(dellKey); return err },
		"unplugged": func(h *harness) error { return h.p.UnplugScreen(dell.ID) },
	}
	for name, lower := range lowered {
		t.Run(name, func(t *testing.T) {
			h := displaysHarness(t, setup{})
			brave := h.windowID(braveID, "Wails v3 docs")
			mustOK(t, h.e.SetWindowOverlay(dellKey, true))
			_, err := h.e.CloseItem(h.itemOf(brave), false, false)
			mustOK(t, err)
			h.drain()
			if len(h.pressed()) != 0 {
				t.Fatalf("pressed %v while the monitor's window was raised", h.pressed())
			}
			// The main window has nothing open, so lowering it changes nothing.
			mustOK(t, h.e.SetOverlay(false))
			h.drain()
			if len(h.pressed()) != 0 {
				t.Fatalf("pressed %v as the main window was lowered", h.pressed())
			}
			mustOK(t, lower(h))
			h.settle()
			if got := h.pressed(); !slices.Equal(got, []platform.WindowID{brave}) {
				t.Errorf("pressed %v, want Brave's window", got)
			}
			if h.e.overlay {
				t.Error("Bench still counts as raised")
			}
		})
	}
}

// TestJumpPaletteInADisplaysWindowGivesTheKeyboardBack checks that closing
// the jump palette, opened in a display's window, gives the keyboard back to
// the App window that had it, as closing it in the main window does.
func TestJumpPaletteInADisplaysWindowGivesTheKeyboardBack(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Research")))
	h.settle()
	brave := h.windowID(braveID, "Wails v3 docs")
	if h.p.ActiveApp() != braveID {
		t.Fatalf("Brave should have the keyboard, not %q", h.p.ActiveApp())
	}
	h.e.Shortcut(shortcuts.ActionJump, "")
	mustOK(t, h.p.ActivateApp(benchID))
	h.drain()
	mustOK(t, h.e.SetWindowOverlay(dellKey, true))
	h.p.ResetCalls()
	mustOK(t, h.e.SetWindowOverlay(dellKey, false))
	h.advance(time.Second)
	if got := h.focusCalls(); !slices.Equal(got, []platform.WindowID{brave}) || h.p.ActiveApp() != braveID {
		t.Errorf("focus calls %v, active %q; want Brave's window to get the keyboard back", got, h.p.ActiveApp())
	}
}

// TestLoweringOneWindowKeepsAnothersSettings checks that Settings, open in
// the main window, keeps its preview as a display's window is lowered, as a
// window that has just opened is, and that it ends once Settings closes.
func TestLoweringOneWindowKeepsAnothersSettings(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SetOverlay(true))
	mustOK(t, h.e.PreviewSettings(SettingsPreview{Density: "compact", Gap: -1}))
	mustOK(t, h.e.SetWindowOverlay(dellKey, false))
	if h.e.preview == nil {
		t.Error("lowering the monitor's window ended the main window's preview")
	}
	mustOK(t, h.e.SetOverlay(false))
	if h.e.preview != nil {
		t.Error("the preview goes on after Settings closed")
	}
}

// TestComingForwardKeepsTheMainWindowsApps checks that Bench doesn't hide
// an app that's docked in the main window, for another window of the app's
// that covers it, while the user is in a display's window.
func TestComingForwardKeepsTheMainWindowsApps(t *testing.T) {
	c := strings.Replace(displaysConfig(t), "new_windows = \"app-pane\"", "new_windows = \"float\"", 1)
	h := displaysHarness(t, setup{config: c})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Code")))
	h.settle()
	mustOK(t, h.e.SwitchTab(h.tabIndex("Research")))
	h.settle()
	extra, err := h.p.OpenWindow(zedID, "scratch", platform.WithFrame(layout.Rect{X: 100, Y: 100, W: 400, H: 300}))
	mustOK(t, err)
	h.settle()
	if _, free := h.e.unmanaged[extra.ID]; !free {
		t.Fatal("Zed's new window should be in no tab")
	}
	h.comeForward()
	if h.p.IsHidden(zedID) {
		t.Error("Bench hid Zed, whose window is docked in the main window")
	}
}

// TestWindowsComeBackFromAnotherDesktopOnADisplay checks that a window of a
// tab that shows in a display's window docks again as the user comes back to
// its desktop, while they're in the main window.
func TestWindowsComeBackFromAnotherDesktopOnADisplay(t *testing.T) {
	h := displaysHarness(t, setup{})
	mustOK(t, h.e.SwitchTab(h.tabIndex("Code")))
	h.settle()
	brave := h.windowID(braveID, "Wails v3 docs")
	id := h.itemOf(brave)
	// macOS changes the desktop without an event for the window.
	h.p.SetWindowErr(brave, "Window", platform.ErrOtherDesktop)
	h.e.Rearrange()
	h.settle()
	if it := h.item(id); it.Status != StatusUnavailable {
		t.Fatalf("Brave's window is %s, want it on another desktop", it.Status)
	}
	h.p.SetWindowErr(brave, "Window", nil)
	h.p.EmitEvent(platform.Event{Kind: platform.DesktopChanged})
	h.settle()
	if it := h.item(id); it.Status != StatusReady {
		t.Errorf("Brave's window is %s after it came back, want ready", it.Status)
	}
}
