package workspace

import (
	"cmp"
	"slices"
	"strings"

	"github.com/itbm/bench/internal/config"
	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/platform"
)

// This file has the windows that Bench opens on other displays (decision
// 79). A tab can belong to a display, by the display's name, as macOS
// gives it (Tab.Screen, config.toml's screen). While that display is
// connected, and Bench's main window is on another one, the tab shows in a
// window of Bench's own on it: a display's window, which fills the
// display's visible area and shows the tabs that belong to the display,
// one at a time, as the main window shows the rest. So each display shows
// a tab at the same time. A tab that belongs to no display, or to one that
// isn't connected, or to the main window's, shows in the main window: when
// a display goes away, as when the user unplugs a Mac from a dock, its
// tabs join the main window's, and when it comes back, they go back to it.
//
// The model's current tab is the active tab, the one that the user is in,
// wherever it shows, so that what acts on the current tab, such as the
// keys that arrange its panes, acts on the window that the user is in.
// Each window shows a tab of its own: the active window shows the current
// tab, and the others the tab they showed last. Switching to a tab shows
// it in its own window, which becomes the active window, and leaves the
// other windows as they are.

// winPrefix starts a display's window's key, before the display's ID.
const winPrefix = "display-"

// benchWin is a display's window: one of Bench's windows, on a display
// other than the main window's, that shows the tabs that belong to it.
type benchWin struct {
	// key names the window, as the address of its page has it
	// (?window=key), from the display's ID.
	key string
	// screen is the display that the window fills, as connected now.
	screen platform.Screen
	// tab is the tab that the window shows.
	tab *Tab
	// area is the window's pane area, in its content coordinates, as its
	// page last reported it (SetWindowPaneArea), or zero until then.
	area layout.Rect
	// raised is set while the window's page has a dialog or a drag open
	// (SetWindowOverlay), as the main window's raised mode is.
	raised bool
	// autoClass is the size class that Auto chose last for the window's
	// width (see chooseSizeClassLocked).
	autoClass layout.SizeClass
}

// content returns the window's content area, in global coordinates: the
// display's visible area, which the window fills.
func (w *benchWin) content() layout.Rect { return w.screen.Visible }

// ScreenWindow is a display's window, as the shell makes it (decision 79).
type ScreenWindow struct {
	// Key names the window: its page's address is /?window=Key.
	Key string `json:"key"`
	// Screen is the display's name, for the window's title.
	Screen string `json:"screen"`
	// Frame is the display's visible area, in global coordinates, which
	// the window fills.
	Frame layout.Rect `json:"frame"`
}

// winKey returns the key of a display's window.
func winKey(s platform.Screen) string { return winPrefix + s.ID }

// screenNamed returns the connected display with a name: the one with
// that name exactly, or else the one with that name in another case, as a
// name typed into config.toml may have. Two displays of the same model can
// have the same name, as macOS gives it: the one further left, then
// further up, is taken.
func screenNamed(screens []platform.Screen, name string) (platform.Screen, bool) {
	if name == "" {
		return platform.Screen{}, false
	}
	var found []platform.Screen
	for _, s := range screens {
		if s.Name == name {
			found = append(found, s)
		}
	}
	if len(found) == 0 {
		for _, s := range screens {
			if strings.EqualFold(s.Name, name) {
				found = append(found, s)
			}
		}
	}
	if len(found) == 0 {
		return platform.Screen{}, false
	}
	return slices.MinFunc(found, func(a, b platform.Screen) int {
		return cmp.Or(cmp.Compare(a.Frame.X, b.Frame.X), cmp.Compare(a.Frame.Y, b.Frame.Y))
	}), true
}

// windowsAllowedLocked reports whether Bench opens windows on other
// displays: not without a window of its own (bench arrange), nor before it
// starts.
func (e *Engine) windowsAllowedLocked() bool {
	return !e.opts.Headless && e.started && !e.closed
}

// mainScreenLocked returns the display of Bench's main window, as the
// screens last settled.
func (e *Engine) mainScreenLocked() platform.Screen { return e.screen }

// tabScreenLocked returns the connected display that a tab shows on in a
// window of its own, if it does: the display that it belongs to, if it's
// connected and isn't the main window's.
func (e *Engine) tabScreenLocked(t *Tab, screens []platform.Screen) (platform.Screen, bool) {
	if t == nil || t.Screen == "" {
		return platform.Screen{}, false
	}
	s, ok := screenNamed(screens, t.Screen)
	if !ok || s.ID == "" || s.ID == e.mainScreenLocked().ID {
		return platform.Screen{}, false
	}
	return s, true
}

// winOfTabLocked returns the display's window that shows a tab, or nil for
// the main window.
func (e *Engine) winOfTabLocked(t *Tab) *benchWin {
	if t == nil {
		return nil
	}
	for _, w := range e.wins {
		if w.owns(e, t) {
			return w
		}
	}
	return nil
}

// owns reports whether a tab belongs to a display's window, as placed.
func (w *benchWin) owns(e *Engine, t *Tab) bool {
	return e.placed[t] == w
}

// tabsOfLocked returns the tabs that a window shows, in order: a display's
// window's, or the main window's, for nil.
func (e *Engine) tabsOfLocked(w *benchWin) []*Tab {
	var out []*Tab
	for _, t := range e.model.Tabs {
		if e.placed[t] == w {
			out = append(out, t)
		}
	}
	return out
}

// winByKeyLocked returns the display's window with a key, or nil.
func (e *Engine) winByKeyLocked(key string) *benchWin {
	if key == "" {
		return nil
	}
	for _, w := range e.wins {
		if w.key == key {
			return w
		}
	}
	return nil
}

// tabInLocked returns the tab that a window shows: the current tab in the
// active window, or else the tab it showed last.
func (e *Engine) tabInLocked(w *benchWin) *Tab {
	if w == e.active {
		return e.model.CurrentTab()
	}
	if w == nil {
		return e.mainTab
	}
	return w.tab
}

// shownTabsLocked returns the tabs that Bench's windows show: the main
// window's first, then the displays' windows', each once.
func (e *Engine) shownTabsLocked() []*Tab {
	var out []*Tab
	if t := e.tabInLocked(nil); t != nil {
		out = append(out, t)
	}
	for _, w := range e.wins {
		if t := e.tabInLocked(w); t != nil && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// isShownLocked reports whether the tab at index ti shows in one of
// Bench's windows.
func (e *Engine) isShownLocked(ti int) bool {
	t := e.model.Tab(ti)
	return t != nil && slices.Contains(e.shownTabsLocked(), t)
}

// placeTabsLocked works out which window each tab shows in, as the tabs,
// their displays, the connected displays, and the main window's display
// are now: it opens a window on each display other than the main window's
// that tabs belong to, closes those that no tab belongs to any more, and
// chooses the tab that each window shows. The window that shows the
// current tab is the active window. The main window always keeps a tab:
// if every tab would go to another display, the first stays.
//
// A display's window shows the tab it showed before, if that's still
// its, or else the one it showed when it last closed (screenTabs), or
// else its first tab. The main window does the same, from the tab it
// showed before. When a display goes away, its tabs join the main
// window's, and a toast names them; when it comes back, they go back,
// and a toast says so.
func (e *Engine) placeTabsLocked() {
	m := e.model
	placed := map[*Tab]*benchWin{}
	var wins []*benchWin
	if e.windowsAllowedLocked() {
		screens := e.screens
		for _, t := range m.Tabs {
			s, ok := e.tabScreenLocked(t, screens)
			if !ok {
				continue
			}
			key := winKey(s)
			i := slices.IndexFunc(wins, func(w *benchWin) bool { return w.key == key })
			if i < 0 {
				w := e.winByKeyLocked(key)
				if w == nil {
					w = &benchWin{key: key}
				}
				w.screen = s
				wins = append(wins, w)
				i = len(wins) - 1
			}
			placed[t] = wins[i]
		}
		if len(placed) == len(m.Tabs) && len(m.Tabs) > 0 {
			// The main window keeps the first tab.
			first := m.Tabs[0]
			w := placed[first]
			delete(placed, first)
			if !slices.ContainsFunc(m.Tabs, func(t *Tab) bool { return placed[t] == w }) {
				wins = slices.DeleteFunc(wins, func(o *benchWin) bool { return o == w })
			}
		}
	}
	gone := slices.DeleteFunc(slices.Clone(e.wins), func(w *benchWin) bool { return slices.Contains(wins, w) })
	opened := slices.DeleteFunc(slices.Clone(wins), func(w *benchWin) bool { return slices.Contains(e.wins, w) })
	e.placed = placed
	e.wins = wins

	// The tab that each window shows.
	cur := m.CurrentTab()
	e.active = placed[cur]
	if cur == nil {
		e.active = nil
	}
	for _, w := range wins {
		switch {
		case w == e.active:
			w.tab = cur
		case w.tab != nil && placed[w.tab] == w && m.IndexOf(w.tab) >= 0:
		default:
			w.tab = e.rememberedTabLocked(w)
		}
		e.noteScreenTabLocked(w)
	}
	switch {
	case e.active == nil:
		e.mainTab = cur
	case e.mainTab == nil || placed[e.mainTab] != nil || m.IndexOf(e.mainTab) < 0:
		e.mainTab = nil
		for _, t := range m.Tabs {
			if placed[t] == nil {
				e.mainTab = t
				break
			}
		}
	}
	if slices.ContainsFunc(gone, func(w *benchWin) bool { return w.raised }) {
		// Its page can't lower it any more. Tabs are placed as Bench
		// arranges them, and what follows lowering a window arranges
		// them again, so that waits.
		e.noteOverlayLocked()
		e.after(0, func() {
			if !e.overlay {
				e.overlayChangedLocked(false)
			}
		})
	}
	for _, w := range gone {
		// Its page can't acknowledge a terminal's output any more, which
		// would hold the output back from the other windows.
		e.terms.DetachView(w.key)
	}
	if len(gone) > 0 || len(opened) > 0 {
		e.windowsChangedLocked(gone, opened)
	}
	for t := range e.zooms {
		if !slices.Contains(e.shownTabsLocked(), t) {
			delete(e.zooms, t) // A zoom ends as its tab goes out of sight.
		}
	}
	e.sendWindowsLocked()
	e.sendActiveLocked()
}

// rememberedTabLocked returns the tab that a display's window shows as it
// opens, or once the tab it showed has left it: the one it showed when it
// last closed, if that's still its, or else its first.
func (e *Engine) rememberedTabLocked(w *benchWin) *Tab {
	tabs := e.tabsOfLocked(w)
	if name, ok := e.screenTabs[w.screen.Name]; ok {
		for _, t := range tabs {
			if t.Name == name {
				return t
			}
		}
	}
	if len(tabs) == 0 {
		return nil
	}
	return tabs[0]
}

// noteScreenTabLocked records the tab that a display's window shows, by
// the display's name, for state.json, so that the window shows it again
// when it next opens.
func (e *Engine) noteScreenTabLocked(w *benchWin) {
	if w.tab == nil || w.screen.Name == "" {
		return
	}
	if e.screenTabs[w.screen.Name] == w.tab.Name {
		return
	}
	if e.screenTabs == nil {
		e.screenTabs = map[string]string{}
	}
	e.screenTabs[w.screen.Name] = w.tab.Name
	e.scheduleLazySaveLocked()
}

// windowsChangedLocked says, as displays' windows close and open, which
// tabs have joined the main window because their display went away, and
// which have gone back to their display as it came back. A window that
// closes or opens for another reason, as when the user moves a tab, or
// Bench's main window goes to the display, says nothing.
func (e *Engine) windowsChangedLocked(gone, opened []*benchWin) {
	screens := e.screens
	for _, w := range gone {
		if _, ok := screenNamed(screens, w.screen.Name); ok || w.screen.Name == "" {
			continue
		}
		var names []string
		for _, t := range e.model.Tabs {
			if t.Screen != "" && strings.EqualFold(t.Screen, w.screen.Name) {
				names = append(names, t.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		if e.away == nil {
			e.away = map[string]bool{}
		}
		e.away[w.screen.Name] = true
		e.toastLocked(awayText(w.screen.Name, names))
	}
	for _, w := range opened {
		if !e.away[w.screen.Name] {
			continue
		}
		delete(e.away, w.screen.Name)
		var names []string
		for _, t := range e.tabsOfLocked(w) {
			names = append(names, t.Name)
		}
		if len(names) > 0 {
			e.toastLocked(backText(w.screen.Name, names))
		}
	}
}

// awayText says that a display's tabs have joined the main window, as the
// display has gone away.
func awayText(screen string, tabs []string) string {
	return displayName(screen) + " isn't connected, so " + joinNames(tabs) + " " + isAre(len(tabs)) + " in Bench's main window until it's back."
}

// backText says that a display's tabs have gone back to it.
func backText(screen string, tabs []string) string {
	return joinNames(tabs) + " " + isAre(len(tabs)) + " back on " + displayName(screen) + "."
}

// isAre returns the verb for n things.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// sendWindowsLocked tells the shell which displays' windows there are,
// when that has changed (Emitter.ScreenWindows).
func (e *Engine) sendWindowsLocked() {
	want := make([]ScreenWindow, 0, len(e.wins))
	for _, w := range e.wins {
		want = append(want, ScreenWindow{Key: w.key, Screen: w.screen.Name, Frame: w.content()})
	}
	if e.winsSent && slices.Equal(want, e.lastWins) {
		return
	}
	e.winsSent, e.lastWins = true, want
	em := e.em
	e.later(func() { em.ScreenWindows(want) })
	e.changed()
}

// useWindowLocked makes a window the active one, as the user goes to it:
// its tab becomes the current tab. The main window is nil.
func (e *Engine) useWindowLocked(w *benchWin) {
	if w == e.active {
		return
	}
	t := e.tabInLocked(w)
	i := e.model.IndexOf(t)
	if i < 0 {
		return
	}
	if was := e.model.CurrentTab(); was != nil && was != t {
		e.noteLeftTabLocked(was)
	}
	if e.active == nil {
		e.mainTab = e.model.CurrentTab()
	} else {
		e.active.tab = e.model.CurrentTab()
	}
	e.model.Current = i
	e.active = w
	e.sendActiveLocked()
	e.changed()
}

// sendActiveLocked tells the shell and the pages which window is active,
// when that has changed (Emitter.ActiveWindow).
func (e *Engine) sendActiveLocked() {
	key := ""
	if e.active != nil {
		key = e.active.key
	}
	if key == e.activeSent {
		return
	}
	e.activeSent = key
	em := e.em
	e.later(func() { em.ActiveWindow(key) })
}

// UseWindow makes a window the active one, as the user clicks in it or
// types there: a display's window, by its key, or the main window, for
// "". What acts on the current tab then acts on the tab it shows. It does
// nothing for a window that has closed.
func (e *Engine) UseWindow(key string) error {
	e.lock()
	defer e.unlock()
	w := e.winByKeyLocked(key)
	if key != "" && w == nil {
		return nil
	}
	e.useWindowLocked(w)
	return nil
}

// SetWindowPaneArea records a display's window's pane area, as
// SetPaneArea does the main window's, and arranges its tab in it. It does
// nothing for a window that has closed.
func (e *Engine) SetWindowPaneArea(key string, area layout.Rect) error {
	e.lockFor(reasonPaneArea)
	defer e.unlock()
	if key == "" {
		if e.area == area {
			return nil
		}
		e.area = area
		e.arrangeLocked(arrangeOpts{})
		return nil
	}
	w := e.winByKeyLocked(key)
	if w == nil || w.area == area {
		return nil
	}
	w.area = area
	e.arrangeLocked(arrangeOpts{})
	return nil
}

// SetWindowOverlay turns raised mode on or off for a display's window, as
// SetOverlay does for the main window, while its page has a dialog or a
// drag open: its web views are hidden, and it floats over the docked
// windows. It does nothing for a window that has closed.
func (e *Engine) SetWindowOverlay(key string, open bool) error {
	e.lock()
	defer e.unlock()
	if key == "" {
		e.setOverlayLocked(open)
		return nil
	}
	w := e.winByKeyLocked(key)
	if w == nil {
		return nil
	}
	if open {
		e.useWindowLocked(w)
	}
	w.raised = open
	e.p.SetWindowRaised(key, open)
	e.overlayChangedLocked(open)
	return nil
}

// lowerLocked lowers every window of Bench's that's raised, for a panel that
// shows in front of Bench only while it's lowered.
func (e *Engine) lowerLocked() {
	if e.mainRaised {
		e.setOverlayLocked(false)
	}
	for _, w := range e.wins {
		if w.raised {
			w.raised = false
			e.p.SetWindowRaised(w.key, false)
			e.overlayChangedLocked(false)
		}
	}
}

// noteOverlayLocked works out whether any of Bench's windows is raised
// (overlay), as the main window's raised mode or a display's window's
// changes: nothing that would focus another app's window happens then
// (menuOrDialogLocked).
func (e *Engine) noteOverlayLocked() {
	e.overlay = e.mainRaised || slices.ContainsFunc(e.wins, func(w *benchWin) bool { return w.raised })
}

// focusUILocked activates Bench and gives the active window's own UI the
// keyboard focus: the main window's (Platform.FocusUI), or a display's
// window's (Platform.FocusWindowUI).
func (e *Engine) focusUILocked() {
	if e.active != nil {
		e.p.FocusWindowUI(e.active.key)
		return
	}
	e.p.FocusUI()
}

// raisedInLocked reports whether a window is raised: the main window, for
// nil, or a display's window.
func (e *Engine) raisedInLocked(w *benchWin) bool {
	if w == nil {
		return e.mainRaised
	}
	return w.raised
}

// MoveTabToScreen moves the tab at index (counting from 0) to a display,
// by its name, as Tab ▸ Move to Display does: the tab shows in that
// display's window, or, for the main window's display, in the main
// window, and config.toml saves the display, as the tab's screen. Moving
// it to the main window's display makes it belong to no display, so that
// it goes wherever the main window goes. The tab stays current if it was.
// The main window keeps a tab, so moving its last tab away is refused.
// The toast's Undo moves it back, in config.toml too.
func (e *Engine) MoveTabToScreen(index int, screen string) error {
	e.cfgMu.Lock()
	defer e.cfgMu.Unlock()
	e.lock()
	m := e.model
	t := m.Tab(index)
	if t == nil {
		e.unlock()
		return errNoTab(index)
	}
	to, err := e.screenSettingLocked(t, screen)
	if err != nil {
		e.unlock()
		return err
	}
	if to == t.Screen {
		e.unlock()
		return nil
	}
	if e.emptiesMainLocked(t, to) {
		e.unlock()
		return errMainKeepsTab
	}
	step := e.beginUndoLocked()
	was := e.cfg.Clone()
	step.cfgTabs, step.cfgRules = was.Tabs, was.Rules
	from := displayName(e.screenNameLocked(t.Screen))
	cfg := e.cfg.Clone()
	cfg.Tabs[index].Screen = to
	t.Screen = to
	e.cfg = cfg
	shown := displayName(e.screenNameLocked(to))
	undo := e.keepUndoLocked(step, undoName{"Move to Display", "moved " + t.Name + " to " + shown},
		"Moved "+t.Name+" back to "+from+".")
	e.arrangeLocked(arrangeOpts{})
	if index == m.Current {
		e.focusShownLocked()
	}
	e.changed()
	writable := e.writable
	saved := cfg.Clone()
	e.holdStateLocked()
	e.unlock()

	notSaved, err := e.saveEdit(saved, writable)
	if err != nil {
		return err
	}
	msg := movedToScreenText(t.Name, shown)
	if notSaved != "" {
		msg = appliedText(notSaved)
	}
	e.em.ActionToast(undoToast(msg, undo))
	return nil
}

// emptiesMainLocked reports whether giving tab t the screen setting to
// would take the main window's last tab away, to another display that's
// connected.
func (e *Engine) emptiesMainLocked(t *Tab, to string) bool {
	if to == t.Screen || !e.windowsAllowedLocked() || e.winOfTabLocked(t) != nil || len(e.tabsOfLocked(nil)) != 1 {
		return false
	}
	_, ok := e.tabScreenLocked(&Tab{Screen: to}, e.screens)
	return ok
}

// screenSettingLocked returns the screen setting that a tab gets for a
// display chosen by its name: "" for the main window's display, or for
// "", or else the display's name as macOS gives it. A display that isn't
// connected is refused, unless it's the tab's own already.
func (e *Engine) screenSettingLocked(t *Tab, screen string) (string, error) {
	if screen == "" {
		return "", nil
	}
	s, ok := screenNamed(e.screens, screen)
	switch {
	case !ok && strings.EqualFold(screen, t.Screen):
		return t.Screen, nil
	case !ok:
		return "", errNoScreen(screen)
	case s.ID == e.mainScreenLocked().ID:
		return "", nil
	}
	return s.Name, nil
}

// screenNameLocked returns the name of the display that a tab with screen
// shows on: screen's, or the main window's, for "".
func (e *Engine) screenNameLocked(screen string) string {
	if screen == "" {
		return e.mainScreenLocked().Name
	}
	return screen
}

// movedToScreenText says that a tab has moved to a display.
func movedToScreenText(tab, screen string) string {
	return "Moved " + tab + " to " + screen + "."
}

// ScreenView is a connected display, for Tab ▸ Move to Display and Tab
// properties (decision 79).
type ScreenView struct {
	// Name is the display's name, as macOS gives it, and as a tab's
	// screen names it.
	Name string `json:"name"`
	// Main is set for the display of Bench's main window.
	Main bool `json:"main,omitempty"`
	// Window is the key of the display's own window, if it has one.
	Window string `json:"window,omitempty"`
}

// WindowView is a display's window, for its page to draw (decision 79):
// the tab it shows, as Current and Display do for the main window.
type WindowView struct {
	Key    string `json:"key"`
	Screen string `json:"screen"`
	// Current is the index of the tab that the window shows.
	Current int         `json:"current"`
	Display DisplayView `json:"display"`
	// SizeClass is the size class that the window's tab is drawn in, and
	// SizeReason says why, as View's do; WindowWidth is the window's
	// width, and Density the pane headers' density in it.
	SizeClass   string  `json:"sizeClass"`
	SizeReason  string  `json:"sizeReason,omitempty"`
	WindowWidth float64 `json:"windowWidth"`
	Density     string  `json:"density"`
}

// screensViewLocked returns the connected displays, for the View, while
// there are more than one, or while a tab belongs to a display.
func (e *Engine) screensViewLocked() []ScreenView {
	if e.opts.Headless {
		return nil
	}
	screens := e.screens
	assigned := slices.ContainsFunc(e.model.Tabs, func(t *Tab) bool { return t.Screen != "" })
	if len(screens) < 2 && !assigned {
		return nil
	}
	out := make([]ScreenView, 0, len(screens))
	main := e.mainScreenLocked().ID
	for _, s := range screens {
		sv := ScreenView{Name: s.Name, Main: s.ID == main}
		if w := e.winByKeyLocked(winKey(s)); w != nil {
			sv.Window = w.key
		}
		out = append(out, sv)
	}
	return out
}

// windowsViewLocked returns the displays' windows, for their pages.
func (e *Engine) windowsViewLocked() []WindowView {
	if len(e.wins) == 0 {
		return nil
	}
	out := make([]WindowView, 0, len(e.wins))
	for _, w := range e.wins {
		d := e.shownDisplayInLocked(w)
		wv := WindowView{
			Key: w.key, Screen: w.screen.Name, Current: e.model.IndexOf(d.tab),
			Display: e.displayViewLocked(d), SizeClass: string(d.class),
			WindowWidth: e.winWidthLocked(w), Density: e.shownDensityInLocked(w),
		}
		if d.tab != nil {
			wv.SizeReason = sizeReason(d.class, e.model.Mode, d.tab.SmallScreens, wv.WindowWidth)
		}
		out = append(out, wv)
	}
	return out
}

// mainIndexLocked returns the index of the tab that the main window shows,
// for View.Current.
func (e *Engine) mainIndexLocked() int {
	if i := e.model.IndexOf(e.tabInLocked(nil)); i >= 0 {
		return i
	}
	return e.model.Current
}

// activeKeyLocked returns the key of the active window, or "" for the main
// window.
func (e *Engine) activeKeyLocked() string {
	if e.active == nil {
		return ""
	}
	return e.active.key
}

// tabWindowLocked returns the key of the window that shows a tab, for its
// TabView, or "" for the main window.
func (e *Engine) tabWindowLocked(t *Tab) string {
	if w := e.winOfTabLocked(t); w != nil {
		return w.key
	}
	return ""
}

// screenAwayLocked reports whether a tab belongs to a display that isn't
// connected, so that it shows in the main window until it is.
func (e *Engine) screenAwayLocked(t *Tab) bool {
	if t.Screen == "" || e.opts.Headless {
		return false
	}
	_, ok := screenNamed(e.screens, t.Screen)
	return !ok
}

// winWidthLocked returns the width of a display's window, which Auto
// chooses the size class by: the display's visible width, which it fills.
func (e *Engine) winWidthLocked(w *benchWin) float64 {
	return w.content().W
}

// screenStateOf returns a display as state.json names it.
func screenStateOf(s platform.Screen) *config.ScreenState {
	return &config.ScreenState{ID: s.ID, Name: s.Name, Frame: s.Frame}
}
