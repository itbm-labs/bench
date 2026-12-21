package platform

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/itbm/bench/internal/layout"
)

// This file has the Fake's Platform methods. Each logs a Call, then returns
// any error set with SetErr or SetWindowErr before doing anything.

// Screens returns every display.
func (f *Fake) Screens() []Screen {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Screens"})
	return slices.Clone(f.screens)
}

// ScreenOfWindow returns the screen set with SetBenchScreen, or the one
// holding most of the content frame, or the primary screen.
func (f *Fake) ScreenOfWindow() Screen {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ScreenOfWindow"})
	return f.benchScreenLocked()
}

// ContentFrame returns the frame set with SetContentFrame, or else the
// visible area of the screen Bench is on.
func (f *Fake) ContentFrame() layout.Rect {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ContentFrame"})
	if f.contentSet {
		return f.content
	}
	return f.benchScreenLocked().Visible
}

// RunningApps returns the running apps, in the order they started, apart
// from Bench itself (see SetOwnApp).
func (f *Fake) RunningApps() []App {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "RunningApps"})
	var running []*fakeApp
	for _, a := range f.apps {
		if a.running && (f.own == "" || a.bundleID != f.own) {
			running = append(running, a)
		}
	}
	slices.SortFunc(running, func(a, b *fakeApp) int { return a.seq - b.seq })
	apps := make([]App, len(running))
	for i, a := range running {
		apps[i] = f.appLocked(a)
	}
	return apps
}

// OwnAppHidden reports whether Bench's own app (see SetOwnApp) is running
// and hidden.
func (f *Fake) OwnAppHidden() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "OwnAppHidden"})
	a := f.apps[f.own]
	return f.own != "" && a != nil && a.running && a.hidden
}

// InstalledApps returns the installed apps, sorted by name, ignoring case.
func (f *Fake) InstalledApps() []AppInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "InstalledApps"})
	var infos []AppInfo
	for _, a := range f.apps {
		if a.installed {
			infos = append(infos, a.info)
		}
	}
	slices.SortFunc(infos, func(a, b AppInfo) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.BundleID, b.BundleID)
	})
	return infos
}

// OpenApp activates a running app (unhiding it, and sending AppActivated if
// it wasn't frontmost). If the app has no windows on the current desktop and
// url is empty, it opens one with WindowCreated, titled as NewWindow would
// title it, as most apps do when they're opened again.
//
// An installed app that isn't running launches after its launch delay, by
// the Fake's clock: it sends AppLaunched, opens its launch windows, each with
// WindowCreated, and then becomes frontmost with AppActivated, as the mac
// implementation opens apps with activation on. Its frontmost window becomes
// its focused window, without a WindowFocused event (the real platform
// starts watching a new app too late to see that reliably).
//
// A non-empty url is recorded (see OpenedURLs), and if the app has a window
// for it (AppURLWindow), the app opens it once it's running. A browser set
// up with AppMakesWebApps makes a web app of its site. OpenApp returns an
// error for an app that's neither installed nor running.
func (f *Fake) OpenApp(bundleID, url string) error {
	f.mu.Lock()
	f.logLocked(Call{Method: "OpenApp", BundleID: bundleID, Arg: url})
	if err := f.errLocked("OpenApp", 0); err != nil {
		f.mu.Unlock()
		return err
	}
	a := f.apps[bundleID]
	if a == nil || (!a.installed && !a.running) {
		f.mu.Unlock()
		return fmt.Errorf("opening %s: %w", bundleID, ErrNotInstalled)
	}
	if url != "" {
		f.openedURLs = appendKeeping(f.openedURLs, OpenedURL{BundleID: bundleID, URL: url}, f.history)
		if a.makesWebApps {
			f.makeWebAppLater(a, url)
		}
	}
	if a.running {
		f.activateLocked(a)
		switch {
		case url != "":
			f.openURLLocked(a, url)
		case !f.hasWindowsLocked(a):
			f.emitWindowLocked(WindowCreated, f.newWindowLocked(a, a.newTitle(), nil))
		}
		f.mu.Unlock()
		return nil
	}
	if url != "" {
		a.pendingURLs = append(a.pendingURLs, url)
	}
	if a.launching {
		f.mu.Unlock()
		return nil
	}
	a.launching = true
	delay := a.launchDelay
	f.mu.Unlock()

	if delay <= 0 {
		f.finishLaunch(bundleID)
		return nil
	}
	f.clk.AfterFunc(delay, func() { f.finishLaunch(bundleID) })
	return nil
}

// finishLaunch starts a launching app and opens its windows.
func (f *Fake) finishLaunch(bundleID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.apps[bundleID]
	if a == nil || !a.launching {
		return
	}
	f.launchLocked(a)
}

// launchLocked starts an app, sending AppLaunched and opening its launch
// windows and any URLs it was asked to open, then makes it frontmost.
func (f *Fake) launchLocked(a *fakeApp) {
	badges := f.dockBadgesLocked()
	f.startLocked(a)
	f.emitLocked(Event{Kind: AppLaunched, App: f.appLocked(a)})
	f.badgesChangedSinceLocked(badges)
	for _, title := range a.launchWindows {
		f.emitWindowLocked(WindowCreated, f.newWindowLocked(a, title, nil))
	}
	urls := a.pendingURLs
	a.pendingURLs = nil
	for _, url := range urls {
		f.openURLLocked(a, url)
	}
	f.activateLocked(a)
	a.focused = f.frontWindowLocked(a)
}

// frontWindowLocked returns an app's frontmost window on the current
// desktop, or 0 if it has none.
func (f *Fake) frontWindowLocked(a *fakeApp) WindowID {
	for _, id := range f.zorder {
		if fw := f.windows[id]; fw.w.BundleID == a.bundleID && !fw.otherDesktop {
			return id
		}
	}
	return 0
}

// openURLLocked opens the window an app has for url, if any.
func (f *Fake) openURLLocked(a *fakeApp, url string) {
	if title, ok := a.urlWindows[url]; ok {
		f.emitWindowLocked(WindowCreated, f.newWindowLocked(a, title, nil))
	}
}

// activateLocked makes a running app frontmost and unhides it, sending
// AppActivated if it wasn't frontmost.
func (f *Fake) activateLocked(a *fakeApp) {
	a.hidden = false
	if f.active == a.bundleID {
		return
	}
	f.active = a.bundleID
	f.emitLocked(Event{Kind: AppActivated, App: f.appLocked(a)})
}

// ScrollBarsShown reports what SetScrollBarsShown set: false by default.
func (f *Fake) ScrollBarsShown() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ScrollBarsShown"})
	return f.scrollBars
}

// SystemKeys reports what SetSystemKeys set: none by default.
func (f *Fake) SystemKeys() SystemKeys {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "SystemKeys"})
	k := f.systemKeys
	k.InputSources = append([]string(nil), k.InputSources...)
	return k
}

// HeldModifiers reports what SetHeldModifiers set: none by default.
func (f *Fake) HeldModifiers() Modifiers {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "HeldModifiers"})
	return f.held
}

// MouseHeld reports what SetMouseHeld set, or DragWindow and DropWindow:
// false by default.
func (f *Fake) MouseHeld() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "MouseHeld"})
	return f.mouseHeld
}

// StageManager reports what SetStageManager set: false by default.
func (f *Fake) StageManager() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "StageManager"})
	return f.stageManager
}

// ToolPreferences reports what SetToolPreferences set for the tool: none
// by default.
func (f *Fake) ToolPreferences(bundleID string) ToolPreferences {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ToolPreferences", BundleID: bundleID})
	p := f.toolPrefs[strings.ToLower(bundleID)]
	return ToolPreferences{Shortcuts: maps.Clone(p.Shortcuts), Numbers: maps.Clone(p.Numbers), Texts: maps.Clone(p.Texts)}
}

// LoggingOut reports what SetLoggingOut set: false by default.
func (f *Fake) LoggingOut() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "LoggingOut"})
	return f.loggingOut
}

// DefaultBrowser returns the bundle ID set with SetDefaultBrowser, or "".
func (f *Fake) DefaultBrowser() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "DefaultBrowser"})
	return f.defaultBrowser
}

// makeWebAppLater has a browser set up with AppMakesWebApps make a web app
// of the site at address, after its delay, if it's an http or https site.
func (f *Fake) makeWebAppLater(browser *fakeApp, address string) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return
	}
	id := browser.bundleID
	f.clk.AfterFunc(browser.makeDelay, func() { f.makeWebApp(id, address) })
}

// makeWebApp installs a web app of the site at address that a browser has
// made (see AppMakesWebApps), unless the browser has made one for the
// site's host already.
func (f *Fake) makeWebApp(browserID, address string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.apps[browserID]
	if b == nil {
		return
	}
	host := fakeHost(address)
	for _, a := range f.apps {
		if a.installed && a.info.WebApp == b.info.Name && fakeHost(a.info.WebURL) == host {
			return
		}
	}
	f.webApps++
	id := browserID + ".WebApp." + strconv.Itoa(f.webApps)
	name := fakeSiteName(host)
	a := f.appForSetupLocked(id, name)
	a.installed = true
	a.info = AppInfo{BundleID: id, Name: name, Path: "~/Applications/" + name + ".app", WebApp: b.info.Name, WebURL: address}
	a.launchDelay = b.launchDelay
	a.launchWindows = []string{name}
}

// fakeHost returns an address's host in lower case, without "www.", or "".
func fakeHost(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

// fakeSiteName names a web app after its site's host, as a browser names
// it after the site: "squoosh.app" is "Squoosh".
func fakeSiteName(host string) string {
	name, _, _ := strings.Cut(host, ".")
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return "Web app"
	}
	return string(unicode.ToUpper(r)) + name[size:]
}

// NewWindow opens a standard window of a running app, titled
// DefaultNewWindowTitle (or the app's own, from AppNewWindowTitle), in
// front of the others, and sends WindowCreated.
func (f *Fake) NewWindow(app App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "NewWindow", BundleID: app.BundleID})
	if err := f.errLocked("NewWindow", 0); err != nil {
		return err
	}
	a, err := f.runningAppLocked(app)
	if err != nil {
		return fmt.Errorf("opening a new window: %w", err)
	}
	f.emitWindowLocked(WindowCreated, f.newWindowLocked(a, a.newTitle(), nil))
	return nil
}

// newTitle is the title of a window NewWindow opens.
func (a *fakeApp) newTitle() string {
	if a.newWindowTitle != "" {
		return a.newWindowTitle
	}
	return DefaultNewWindowTitle
}

// hasWindowsLocked reports whether an app has any windows on the current
// desktop.
func (f *Fake) hasWindowsLocked(a *fakeApp) bool {
	for _, fw := range f.windows {
		if fw.w.BundleID == a.bundleID && !fw.otherDesktop {
			return true
		}
	}
	return false
}

// Hide hides a running app. If it was frontmost, no app is frontmost
// afterwards.
func (f *Fake) Hide(app App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Hide", BundleID: app.BundleID})
	if err := f.errLocked("Hide", 0); err != nil {
		return err
	}
	a, err := f.runningAppLocked(app)
	if err != nil {
		return fmt.Errorf("hiding an app: %w", err)
	}
	a.hidden = true
	if f.active == a.bundleID {
		f.active = ""
	}
	return nil
}

// Unhide shows a hidden app, without activating it.
func (f *Fake) Unhide(app App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Unhide", BundleID: app.BundleID})
	if err := f.errLocked("Unhide", 0); err != nil {
		return err
	}
	a, err := f.runningAppLocked(app)
	if err != nil {
		return fmt.Errorf("showing an app: %w", err)
	}
	a.hidden = false
	return nil
}

// Windows returns a running app's windows on the current desktop, in the
// order they were created. Hidden apps' windows, minimised windows, and
// full-screen windows are included.
func (f *Fake) Windows(app App) ([]Window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Windows", BundleID: app.BundleID})
	if err := f.errLocked("Windows", 0); err != nil {
		return nil, err
	}
	a, err := f.runningAppLocked(app)
	if err != nil {
		return nil, fmt.Errorf("listing windows: %w", err)
	}
	var ws []Window
	for _, id := range f.windowIDsLocked(a.bundleID) {
		if fw := f.windows[id]; !fw.otherDesktop {
			ws = append(ws, f.snapshotLocked(fw))
		}
	}
	return ws, nil
}

// Window returns a window's current state, ErrNoWindow if it has closed, or
// ErrOtherDesktop if it's on another desktop.
func (f *Fake) Window(id WindowID) (Window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Window", Window: id})
	if err := f.errLocked("Window", id); err != nil {
		return Window{}, err
	}
	fw, err := f.liveWindowLocked(id)
	if err != nil {
		return Window{}, err
	}
	return f.snapshotLocked(fw), nil
}

// SetFrame moves and sizes a window, clamping the size up to the window's
// minimum size (and down to whole steps, for a window set up with
// WithSizeStep). It leaves a full-screen window alone. Unless turned off with
// SetEmitOwnMoves, it sends WindowResized if the size changed and
// WindowMoved if the position changed (not for a minimised window).
func (f *Fake) SetFrame(w Window, r layout.Rect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "SetFrame", Window: w.ID, BundleID: w.BundleID, Rect: r})
	if err := f.errLocked("SetFrame", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	if f.fixedLocked(fw) {
		return f.hiddenErr
	}
	if fw.w.FullScreen {
		return nil
	}
	f.moveLocked(fw, r, f.emitOwnMoves)
	return nil
}

// moveLocked sets a window's frame, as the window accepts it (see
// WithSizeStep and WithMinSize), and sends events for what changed if emit
// is set.
func (f *Fake) moveLocked(fw *fakeWindow, r layout.Rect, emit bool) {
	f.moveByLocked(fw, r, emit, false)
}

// moveByLocked is moveLocked, saying whether the mouse moved the window (a
// person dragging it) in the events it sends.
func (f *Fake) moveByLocked(fw *fakeWindow, r layout.Rect, emit, mouse bool) {
	r = fw.constrain(r)
	old := fw.w.Frame
	fw.w.Frame = r
	if !emit || fw.w.Minimised {
		return
	}
	send := func(kind EventKind) {
		ev := Event{Kind: kind, Window: f.snapshotLocked(fw), MouseDown: mouse}
		if a := f.apps[fw.w.BundleID]; a != nil {
			ev.App = f.appLocked(a)
		}
		f.emitLocked(ev)
	}
	if old.W != r.W || old.H != r.H {
		send(WindowResized)
	}
	if old.X != r.X || old.Y != r.Y {
		send(WindowMoved)
	}
}

// Raise brings a window to the front, without activating its app.
func (f *Fake) Raise(w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Raise", Window: w.ID, BundleID: w.BundleID})
	if err := f.errLocked("Raise", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	f.raiseLocked(fw.w.ID)
	return nil
}

func (f *Fake) raiseLocked(id WindowID) {
	f.zorder = slices.DeleteFunc(f.zorder, func(z WindowID) bool { return z == id })
	f.zorder = append([]WindowID{id}, f.zorder...)
}

// Park moves a window, keeping its current size, to the frame ParkFrame
// gives for s, as SetFrame would. A screen with no frame means
// ScreenOfWindow, as in the mac implementation. It leaves a full-screen
// window alone. The logged call's Rect is the frame it chose, and its Arg is
// the screen's ID.
func (f *Fake) Park(w Window, s Screen) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.Frame.W <= 0 || s.Frame.H <= 0 {
		s = f.benchScreenLocked()
	}
	call := Call{Method: "Park", Window: w.ID, BundleID: w.BundleID, Arg: s.ID}
	fw, err := f.liveWindowLocked(w.ID)
	if err == nil {
		call.Rect = ParkFrame(f.screens, s, fw.w.Frame)
	}
	f.logLocked(call)
	if injected := f.errLocked("Park", w.ID); injected != nil {
		return injected
	}
	if err != nil {
		return err
	}
	if f.fixedLocked(fw) {
		return f.hiddenErr
	}
	if fw.w.FullScreen {
		return nil
	}
	f.moveLocked(fw, call.Rect, f.emitOwnMoves)
	return nil
}

// Unminimise restores a minimised window and sends WindowRestored. It does
// nothing for a window that isn't minimised.
func (f *Fake) Unminimise(w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Unminimise", Window: w.ID, BundleID: w.BundleID})
	if err := f.errLocked("Unminimise", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	f.unminimiseLocked(fw)
	return nil
}

func (f *Fake) unminimiseLocked(fw *fakeWindow) {
	if !fw.w.Minimised {
		return
	}
	fw.w.Minimised = false
	f.emitWindowLocked(WindowRestored, fw)
}

// Focus activates a window's app (unhiding it, and sending AppActivated if
// it wasn't frontmost), restores the window if it's minimised, brings it to
// the front, makes it the app's focused window, and sends WindowFocused.
func (f *Fake) Focus(w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Focus", Window: w.ID, BundleID: w.BundleID})
	if err := f.errLocked("Focus", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	f.focusLocked(fw)
	return nil
}

func (f *Fake) focusLocked(fw *fakeWindow) {
	a := f.apps[fw.w.BundleID]
	if a == nil {
		return
	}
	f.activateLocked(a)
	f.unminimiseLocked(fw)
	f.raiseLocked(fw.w.ID)
	a.focused = fw.w.ID
	f.emitWindowLocked(WindowFocused, fw)
}

// PressClose asks a window to close, as its close button would. By default
// it closes, as CloseWindow closes it, sending WindowDestroyed; or, for the
// last window of an app set up with AppQuitsWithLastWindow, the app quits,
// sending AppTerminated alone. A window set up with WithCloseAsks stays
// open, as one showing a sheet about unsaved changes would, and one set up
// with WithCloseHides goes off screen (see WithCloseHides), each sending
// nothing. It returns ErrNoWindow for a window that has gone, and
// ErrOtherDesktop for one on another desktop.
func (f *Fake) PressClose(w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "PressClose", Window: w.ID, BundleID: w.BundleID})
	if err := f.errLocked("PressClose", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	switch a := f.apps[fw.w.BundleID]; {
	case fw.closeAsks:
	case fw.closeHides:
		fw.otherDesktop = true
	case a != nil && a.quitsWithLastWindow && len(f.windowIDsLocked(a.bundleID)) == 1:
		app := f.appLocked(a)
		badges := f.dockBadgesLocked()
		f.stopLocked(a)
		app.Active, app.Hidden = false, false
		f.emitLocked(Event{Kind: AppTerminated, App: app})
		f.badgesChangedSinceLocked(badges)
	default:
		f.removeWindowLocked(w.ID)
		f.emitWindowLocked(WindowDestroyed, fw)
	}
	return nil
}

// Trusted reports whether Bench has Accessibility permission. A call with
// prompt while it isn't granted counts as a prompt (see TrustPrompts); it
// doesn't grant it.
func (f *Fake) Trusted(prompt bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Trusted", Arg: strconv.FormatBool(prompt)})
	if prompt && !f.trusted {
		f.trustPrompts++
	}
	return f.trusted
}

// ScreenRecordingAllowed reports whether Bench has Screen Recording
// permission. A call with request while it isn't granted counts as a request
// (see ScreenRecordingRequests); it doesn't grant it.
func (f *Fake) ScreenRecordingAllowed(request bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ScreenRecordingAllowed", Arg: strconv.FormatBool(request)})
	if request && !f.screenRecording {
		f.recordingAsks++
	}
	return f.screenRecording
}

// OpenSettings records that Bench opened System Settings at a pane (see
// SettingsOpened).
func (f *Fake) OpenSettings(pane SettingsPane) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "OpenSettings", Arg: string(pane)})
	return f.errLocked("OpenSettings", 0)
}

// LoginItemNeedsApproval reports what SetLoginItemNeedsApproval set: false
// by default.
func (f *Fake) LoginItemNeedsApproval() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "LoginItemNeedsApproval"})
	return f.loginApproval
}

// SetRaised records whether Bench's window is raised (see Raised).
func (f *Fake) SetRaised(raised bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "SetRaised", Arg: strconv.FormatBool(raised)})
	f.raised = raised
}

// SetWindowRaised records whether a display's window is raised (see
// WindowRaised).
func (f *Fake) SetWindowRaised(window string, raised bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "SetWindowRaised", Arg: window + " " + strconv.FormatBool(raised)})
	if f.winRaised == nil {
		f.winRaised = map[string]bool{}
	}
	f.winRaised[window] = raised
}

// ShowWebView records a web view as shown at frame, creating it on first
// use. A later call with a different view updates the recorded view. With
// SetWebPages, it sends a WebURL event for a new web view's address, or a
// new address, and with SetWebTitles, a WebTitle event.
func (f *Fake) ShowWebView(id string, view WebView, frame layout.Rect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ShowWebView", Rect: frame, Arg: id})
	if err := f.errLocked("ShowWebView", 0); err != nil {
		return err
	}
	wv := f.webViews[id]
	if wv == nil {
		wv = f.makeWebViewLocked(id)
	}
	f.loadPageLocked(wv, view)
	wv.View = view
	wv.Frame = frame
	wv.Visible = true
	wv.Shows++
	wv.Zoom = view.Zoom
	return nil
}

// LoadWebView records a web view as made, hidden, at frame, loaded, and
// kept running (see FakeWebView.Loaded and KeepRunning), and WebViewsMade
// lists it. It does nothing for a web view that exists. With SetWebPages
// and SetWebTitles, it sends the events that ShowWebView sends for a new
// web view.
func (f *Fake) LoadWebView(id string, view WebView, frame layout.Rect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "LoadWebView", Rect: frame, Arg: id})
	if err := f.errLocked("LoadWebView", 0); err != nil {
		return err
	}
	if f.webViews[id] != nil {
		return nil
	}
	wv := f.makeWebViewLocked(id)
	f.loadPageLocked(wv, view)
	wv.View = view
	wv.Frame = frame
	wv.Zoom = view.Zoom
	wv.Loaded = true
	wv.KeepRunning = true
	return nil
}

// KeepWebViewRunning records whether a web view keeps running while it's
// hidden (see FakeWebView.KeepRunning). It does nothing for a web view
// that doesn't exist.
func (f *Fake) KeepWebViewRunning(id string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "KeepWebViewRunning", Arg: id + " " + strconv.FormatBool(on)})
	if wv := f.webViews[id]; wv != nil {
		wv.KeepRunning = on
	}
}

// makeWebViewLocked makes a web view, which WebViewsMade lists.
func (f *Fake) makeWebViewLocked(id string) *FakeWebView {
	wv := &FakeWebView{ID: id}
	f.webViews[id] = wv
	f.webMade = append(f.webMade, id)
	return wv
}

// loadPageLocked sends the events for a web view's page, as it comes into
// view, if its address is new: WebURL with SetWebPages, and WebTitle with
// SetWebTitles.
func (f *Fake) loadPageLocked(wv *FakeWebView, view WebView) {
	if view.URL == "" || view.URL == wv.View.URL {
		return
	}
	if f.webPages != nil {
		f.emitLocked(Event{Kind: WebURL, ItemID: wv.ID, Body: view.URL, Page: f.webPages(view.URL)})
	}
	if f.webTitles != nil {
		if title := f.webTitles(view.URL); title != "" {
			f.emitLocked(Event{Kind: WebTitle, ItemID: wv.ID, Title: title})
		}
	}
}

// WebViewsMade returns the web views that ShowWebView and LoadWebView have
// made, in the order they made them, each time one was made: a web view
// closed and made again is listed again.
func (f *Fake) WebViewsMade() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.webMade)
}

// webViewLocked returns a web view for a page control, logging the call,
// or the error set for the method, or an error naming what was being done
// (doing) for a web view that doesn't exist.
func (f *Fake) webViewLocked(method, id, doing string) (*FakeWebView, error) {
	f.logLocked(Call{Method: method, Arg: id})
	if err := f.errLocked(method, 0); err != nil {
		return nil, err
	}
	wv := f.webViews[id]
	if wv == nil {
		return nil, fmt.Errorf("%s web view %q: there's no such web view", doing, id)
	}
	return wv, nil
}

// ReloadWebView counts a reload of a web view (see FakeWebView.Reloads).
func (f *Fake) ReloadWebView(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("ReloadWebView", id, "reloading")
	if err != nil {
		return err
	}
	wv.Reloads++
	return nil
}

// NavigateWebView counts a step back (step -1) or forward (1) in a web
// view's history, where its state says it can go, as WebKit does nothing
// otherwise.
func (f *Fake) NavigateWebView(id string, step int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("NavigateWebView", id, "navigating")
	if err != nil {
		return err
	}
	switch {
	case step < 0 && wv.State.CanGoBack:
		wv.Back++
	case step > 0 && wv.State.CanGoForward:
		wv.Forward++
	}
	return nil
}

// ZoomWebView records a web view's page zoom (see FakeWebView.Zoom).
func (f *Fake) ZoomWebView(id string, zoom float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("ZoomWebView", id, "zooming")
	if err != nil {
		return err
	}
	wv.Zoom = zoom
	return nil
}

// FindInWebView reports whether a web view's page text (see SetPageText),
// or else its address, has text in it, ignoring case, at once.
func (f *Fake) FindInWebView(id, text string, backwards bool) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("FindInWebView", id, "finding in")
	if err != nil {
		return false, err
	}
	wv.Found, wv.Backwards = text, backwards
	page := wv.Text
	if page == "" {
		page = wv.View.URL
	}
	return text != "" && strings.Contains(strings.ToLower(page), strings.ToLower(text)), nil
}

// SetCaptureState changes how a web view's page uses the camera or
// microphone, as WebKit does, and sends WebStateChanged: a device the page
// isn't using stays unused.
func (f *Fake) SetCaptureState(id string, device CaptureDevice, state CaptureState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("SetCaptureState", id, "muting")
	if err != nil {
		return err
	}
	s := wv.State
	switch device {
	case Camera:
		if s.Camera != CaptureNone {
			s.Camera = state
		}
	case Microphone:
		if s.Microphone != CaptureNone {
			s.Microphone = state
		}
	}
	f.setWebStateLocked(wv, s)
	return nil
}

// PauseWebViewMedia counts a pause of a web view's sound and video (see
// FakeWebView.Paused).
func (f *Fake) PauseWebViewMedia(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	wv, err := f.webViewLocked("PauseWebViewMedia", id, "pausing")
	if err != nil {
		return err
	}
	wv.Paused++
	return nil
}

// PageIcon returns what SetPageIcon set for a Web item, or ErrNoIcon.
func (f *Fake) PageIcon(id string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "PageIcon", Arg: id})
	if png, ok := f.pageIcons[id]; ok {
		return png, nil
	}
	return nil, ErrNoIcon
}

// AppIcon returns what SetAppIcon set for an app, or ErrNoIcon.
func (f *Fake) AppIcon(bundleID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "AppIcon", Arg: bundleID})
	if png, ok := f.appIcons[strings.ToLower(bundleID)]; ok {
		return png, nil
	}
	return nil, ErrNoIcon
}

// HideWebView records a web view as hidden. It does nothing for a web view
// that doesn't exist.
func (f *Fake) HideWebView(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "HideWebView", Arg: id})
	if wv := f.webViews[id]; wv != nil {
		wv.Visible = false
	}
}

// CloseWebView destroys a web view, so WebViews no longer lists it, and
// forgets its page's icon.
func (f *Fake) CloseWebView(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "CloseWebView", Arg: id})
	delete(f.webViews, id)
	delete(f.pageIcons, id)
}

// PopOutWebView records a web view as in a window of its own, with title.
// It returns an error for a web view that doesn't exist.
func (f *Fake) PopOutWebView(id, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "PopOutWebView", Arg: id})
	if err := f.errLocked("PopOutWebView", 0); err != nil {
		return err
	}
	wv := f.webViews[id]
	if wv == nil {
		return fmt.Errorf("popping out web view %q: there's no such web view", id)
	}
	wv.PoppedOut = true
	wv.Title = title
	wv.Visible = true
	return nil
}

// DockWebView records a popped-out web view as back in Bench's window, and
// hidden. It returns an error for a web view that doesn't exist.
func (f *Fake) DockWebView(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "DockWebView", Arg: id})
	if err := f.errLocked("DockWebView", 0); err != nil {
		return err
	}
	wv := f.webViews[id]
	if wv == nil {
		return fmt.Errorf("docking web view %q: there's no such web view", id)
	}
	wv.PoppedOut = false
	wv.Visible = false
	return nil
}

// FocusWebView records that Bench gave a web view the keyboard focus (see
// FocusedWebView). Bench comes forward, so no other app is frontmost. It
// returns an error for a web view that doesn't exist.
func (f *Fake) FocusWebView(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "FocusWebView", Arg: id})
	if err := f.errLocked("FocusWebView", 0); err != nil {
		return err
	}
	if f.webViews[id] == nil {
		return fmt.Errorf("focusing web view %q: there's no such web view", id)
	}
	f.focusedWebView = id
	f.active = ""
	return nil
}

// FocusedWebView returns the web view last given the keyboard focus, or "".
func (f *Fake) FocusedWebView() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.focusedWebView
}

// ShowPreview records a preview as shown (see Previews and PreviewShown).
// It returns ErrNoWindow for a window that doesn't exist, and an error for a
// web view that doesn't exist. It doesn't check Screen Recording
// permission.
func (f *Fake) ShowPreview(target PreviewTarget, anchor layout.Rect) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ShowPreview", Window: target.Window, Rect: anchor, Arg: target.WebViewID})
	if err := f.errLocked("ShowPreview", target.Window); err != nil {
		return err
	}
	if target.Window != 0 {
		if _, err := f.liveWindowLocked(target.Window); err != nil {
			return err
		}
	}
	if target.WebViewID != "" && f.webViews[target.WebViewID] == nil {
		return fmt.Errorf("previewing web view %q: there's no such web view", target.WebViewID)
	}
	p := FakePreview{Target: target, Anchor: anchor}
	f.previews = appendKeeping(f.previews, p, f.history)
	f.preview = &p
	return nil
}

// HidePreview records the preview as hidden.
func (f *Fake) HidePreview() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "HidePreview"})
	f.preview = nil
}

// Notify records a notification (see Notifications).
func (f *Fake) Notify(n Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Notify", Arg: n.ItemID})
	if err := f.errLocked("Notify", 0); err != nil {
		return err
	}
	f.notifications = appendKeeping(f.notifications, n, f.history)
	return nil
}

// SetBadge records the count on the Dock icon (see Badge).
func (f *Fake) SetBadge(count int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "SetBadge", Arg: strconv.Itoa(count)})
	f.badge = count
}

// Events returns the Fake's event channel, which holds up to
// FakeEventBuffer events and is never closed.
func (f *Fake) Events() <-chan Event { return f.events }

// Minimise minimises a window and sends WindowMinimised. It does nothing for
// a window that's already minimised.
func (f *Fake) Minimise(w Window) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "Minimise", Window: w.ID, BundleID: w.BundleID})
	if err := f.errLocked("Minimise", w.ID); err != nil {
		return err
	}
	fw, err := f.liveWindowLocked(w.ID)
	if err != nil {
		return err
	}
	f.minimiseLocked(fw)
	return nil
}

// OpenTextFile records that Bench asked for a file to be opened in the
// default text editor.
func (f *Fake) OpenTextFile(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "OpenTextFile", Arg: path})
	return f.errLocked("OpenTextFile", 0)
}

// ShowInFinder records that Bench asked for a file to be shown in Finder.
func (f *Fake) ShowInFinder(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ShowInFinder", Arg: path})
	return f.errLocked("ShowInFinder", 0)
}

// ChooseToAdd records that Bench showed the open panel, starting in the
// folder start, and returns what the user chose there at once (see
// SetChosen). An app chosen isn't registered: InstallApp makes one known.
func (f *Fake) ChooseToAdd(start string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ChooseToAdd", Arg: start})
	if err := f.errLocked("ChooseToAdd", 0); err != nil {
		return "", err
	}
	return f.chosen, nil
}

// FocusUI records that Bench gave its own UI the keyboard focus: no web view
// has it, and no other app is frontmost.
func (f *Fake) FocusUI() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "FocusUI"})
	f.focusedWebView = ""
	f.active = ""
}

// FocusWindowUI records that Bench gave a display's window's own UI the
// keyboard focus, as FocusUI does.
func (f *Fake) FocusWindowUI(window string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "FocusWindowUI", Arg: window})
	f.focusedWebView = ""
	f.active = ""
}

// TrackDrags records whether Bench watches the user drag windows (see
// TrackingDrags). While it's off, DragWindow and DragPopOut send no
// WindowDragged events, and their drops no WindowDropped.
func (f *Fake) TrackDrags(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "TrackDrags", Arg: strconv.FormatBool(on)})
	f.tracking = on
}

// WatchDockBadges records whether Bench reads the apps' Dock badges (see
// WatchingDockBadges). Turning it on or off sends DockBadgesChanged if that
// changes what DockBadges reports.
func (f *Fake) WatchDockBadges(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "WatchDockBadges", Arg: strconv.FormatBool(on)})
	f.badgesChangeLocked(func() { f.watchingBadges = on })
}

// DockBadges reports the badges that SetDockBadge gave the running apps,
// while WatchDockBadges is on and Bench has Accessibility permission.
func (f *Fake) DockBadges() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "DockBadges"})
	return f.dockBadgesLocked()
}

// ShowDropGuide records the drop guide as showing (see DropGuideShown).
func (f *Fake) ShowDropGuide(g DropGuide) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "ShowDropGuide", Rect: g.Target, Arg: g.Zone})
	f.dropGuide = &g
}

// HideDropGuide records the drop guide as hidden.
func (f *Fake) HideDropGuide() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logLocked(Call{Method: "HideDropGuide"})
	f.dropGuide = nil
}
