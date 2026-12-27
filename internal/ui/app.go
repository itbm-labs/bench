//go:build darwin || server

// Package ui is Bench's app shell, built on Wails v3: the windows (the main
// window, popped-out terminals' windows, and Acknowledgements), the bound
// Service the frontend calls, the events Go sends it, global shortcuts, the
// app menu, the menu bar item, and Open at login.
//
// The same code runs in two builds. In the macOS app (darwin without the
// server tag), Run opens a native window. In the browser preview (the server
// tag), Wails serves the UI over HTTP instead, and Run leaves out everything
// native: windows, menus, the menu bar item, global shortcuts (the frontend
// handles keys itself), and Open at login.
package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/itbm/bench/frontend"
	"github.com/itbm/bench/internal/control"
	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/platform"
	"github.com/itbm/bench/internal/term"
	"github.com/itbm/bench/internal/update"
	"github.com/itbm/bench/internal/workspace"
)

// UniqueID identifies Bench to Wails' single-instance lock, which on macOS
// is an flock(2) lock on <UniqueID>.lock in NSTemporaryDirectory().
const UniqueID = "com.github.itbm.bench"

// shutdownWait is how long quitting waits for the engine to put windows back
// before letting the app exit. If it runs out, the watchdog puts them back.
const shutdownWait = 10 * time.Second

// Options configure Run.
type Options struct {
	// Platform is the macOS platform (mac.Platform) in the app, or the demo
	// platform (platform.NewDemo) in the browser preview. If it has a
	// Close method, Run calls it when Bench quits.
	Platform platform.Platform
	// Attach is given the main window's NSWindow once the window exists
	// (mac.Platform.AttachWindow). Nil in the preview.
	Attach func(nsWindow unsafe.Pointer)
	// Fill is given the main window's NSWindow on the main thread, before
	// the window is first shown, when the fill_screen setting is on, to
	// zoom it to fill its screen at once (mac.Platform.FillWindow). Nil in
	// the preview.
	Fill func(nsWindow unsafe.Pointer)
	// Place is given the main window's NSWindow, to move it to another
	// display in one step, without animation, as Bench does when the
	// display that the user chose comes back: its top-left corner to x and
	// y, from the primary screen's top left, as Wails' SetPosition has
	// them, at width by height, then, with fill, filling that display's
	// visible area at once, as Fill does (mac.Platform.PlaceWindow). Nil in
	// the preview.
	Place func(nsWindow unsafe.Pointer, x, y, width, height int, fill bool)
	// TagPopOut is given a popped-out terminal's NSWindow, with its item's
	// ID, once the window exists, for the platform to report when it has
	// the keyboard and when the user drags it, as it does for popped-out
	// web pages' windows (mac.Platform.TagPopOutWindow). Nil in the
	// preview.
	TagPopOut func(nsWindow unsafe.Pointer, itemID string)
	// AttachScreen is given each display's window's NSWindow, with its key
	// and the display's visible area in global coordinates, once the
	// window exists and whenever the display's area changes, for it to fill
	// that area at Bench's level, below the docked windows, and to hold
	// the web views of its pages; DetachScreen is given its key as it
	// closes (mac.Platform.AttachScreenWindow and DetachScreenWindow,
	// decision 79). Nil in the preview.
	AttachScreen func(nsWindow unsafe.Pointer, key string, frame layout.Rect)
	DetachScreen func(key string)
	// SlideDown is given the drop-down terminal's NSWindow as it's to
	// show, with its height as a fraction of its screen's height, to slide
	// it down from the top of the screen and give it the keyboard without
	// making Bench active; SlideUp is given it as it's to hide, to slide
	// it up out of sight (mac.Platform.ShowDropdown and HideDropdown,
	// decision 72). Nil in the preview.
	SlideDown func(nsWindow unsafe.Pointer, fraction float64)
	SlideUp   func(nsWindow unsafe.Pointer)
	// Appearance is given each of Bench's windows' NSWindow, once the
	// window exists and whenever the appearance setting changes, with the
	// setting (system, light, or dark), for the window to look that way
	// and keep a background that matches
	// (mac.Platform.SetWindowAppearance). Nil in the preview.
	Appearance func(nsWindow unsafe.Pointer, appearance string)
	// SystemDark reports whether macOS is dark now, for Bench's windows to
	// open with the system appearance's background: Wails can't say until
	// the app runs, and the main window is made before
	// (mac.Platform.SystemDark). Nil in the preview.
	SystemDark func() bool
	// NewTerms makes the terminal host: term.NewManager in the app, or
	// term.NewEcho in the preview. Nil means term.NewManager.
	NewTerms func(cb term.Callbacks) term.Host
	// StartVSCode starts `code serve-web` for VS Code for the Web items.
	// Nil means VS Code items show an explanation.
	StartVSCode func(ctx context.Context) (workspace.VSCodeServer, error)
	// Dir is the support folder, holding config.toml, state.json, and
	// parked.json.
	Dir string
	// Demo is true for the browser preview.
	Demo bool
	// Port is the preview's HTTP port; 0 means 8080. The app ignores it.
	Port int
	// Watchdog starts `bench watchdog --dir <Dir>` (this executable), which
	// puts parked windows back if Bench crashes. For the macOS app only.
	Watchdog bool
	// Recover, if not nil, puts right what a Bench that crashed left
	// behind, other than parked windows, which the engine puts back
	// itself: cmd/bench stops the VS Code for the Web server it left
	// running. Run calls it once it knows that no other Bench is running,
	// before it starts the engine.
	Recover func()
	// Version is Bench's version, with the commit it was built from if
	// that's known, for the log, Help ▸ Report a Problem…, the
	// check_for_updates setting, and the version that last had
	// Accessibility permission.
	Version string
	// LogFile, if not "", is where Bench keeps its log, as well as
	// standard error: ~/Library/Logs/Bench/bench.log in the app (see
	// openLogFile).
	LogFile string
	// Updater, if not nil, installs new versions of Bench: Sparkle, in a
	// Bench.app that has it (mac.Updater). Run starts it once the app has
	// started. Nil in the preview, and in a Bench.app without Sparkle,
	// which only says when there's a new version.
	Updater Updater
	// Lock, if not nil, takes the support folder's lock, which every
	// process that acts on parked.json holds while it does (see cmd/bench),
	// waiting for a watchdog or bench restore that holds it to finish. It
	// returns the function that lets it go. Run calls it once it knows that
	// no other Bench is running, before Recover, and lets the lock go as it
	// quits, once the engine has put every window back and before it lets
	// the watchdog go, which takes the lock next.
	Lock func() (unlock func(), err error)
}

// Updater installs new versions of Bench (Options.Updater).
type Updater interface {
	workspace.Updater
	// Start starts the updater, once the app has started. found hears of
	// each newer version that its scheduled look finds, finished that it's
	// done with that version, and failed of what went wrong. They're
	// called on a goroutine of the updater's, without blocking it for long.
	Start(found func(version string), finished func(), failed func(err error))
}

// newEngine makes the engine. Tests replace it.
var newEngine = func(opts workspace.Options) (engine, error) {
	e, err := workspace.New(opts)
	if err != nil {
		return nil, err
	}
	return e, nil
}

// Run builds the engine and the Wails app, and runs the app until Bench
// quits. In the macOS app it doesn't return: the process exits when the app
// quits, once Bench has put every window back. A second Bench just brings
// the first forward and exits.
func Run(opts Options) error {
	if opts.Platform == nil {
		return errors.New("running Bench: there's no platform")
	}
	if opts.Dir == "" {
		return errors.New("running Bench: there's no support folder")
	}
	r := &runner{opts: opts}
	if !nativeShell {
		ignoreServerEnv()
	}
	r.keepLog()
	if os.Getenv(debugEnv) != "" {
		r.debug = slog.New(slog.NewTextHandler(logOutput, &slog.HandlerOptions{Level: slog.LevelDebug}))
		r.opts.Platform = platform.Logged(r.opts.Platform, r.debug)
	}
	app := application.New(r.appOptions())
	return r.run(app)
}

// debugEnv turns on debug logging: every platform call and event, and the
// engine's decisions, go to the log, and the latest view is written to
// view.json in the support folder (see scripts/macos-demo).
const debugEnv = "BENCH_DEBUG"

// ServerEnv are the environment variables with which Wails' server mode
// would serve somewhere other than Options says: another host (even every
// interface) or another port. The browser preview ignores them, so that it
// serves on localhost, on the port that cmd/bench checks and announces and
// that previewGuard expects.
var ServerEnv = []string{"WAILS_SERVER_HOST", "WAILS_SERVER_PORT"}

// ignoreServerEnv unsets ServerEnv.
func ignoreServerEnv() {
	for _, name := range ServerEnv {
		_ = os.Unsetenv(name)
	}
}

// keepLog sends the log to the log file too, if Options name one, from now
// on: Wails' warnings and errors, Bench's own, the engine's, and, with
// BENCH_DEBUG, its debug messages. If it can't be opened, the log goes to
// standard error alone, as it always does. It starts before
// application.New, so as to keep what Wails says there, but the file is
// only added to until holdLog: a second Bench ends in application.New, once
// it has brought the first forward, and mustn't say that it started, or
// move the file aside from under the first.
func (r *runner) keepLog() {
	if r.opts.LogFile == "" {
		return
	}
	f, err := openLogFile(r.opts.LogFile)
	if err != nil {
		warn(fmt.Errorf("keeping a log: %w", err))
		return
	}
	r.logFile = f
	logOutput = io.MultiWriter(logOutput, f)
}

// holdLog makes the log file this Bench's, once it's the only Bench
// running (see logFile.hold), and starts the launch in it with Bench's
// version.
func (r *runner) holdLog() {
	if r.logFile == nil {
		return
	}
	r.logFile.hold()
	slog.New(slog.NewTextHandler(r.logFile, nil)).Info("Bench started", "version", r.opts.Version)
}

// runner holds what Run builds.
type runner struct {
	opts     Options
	logFile  *logFile     // Nil without one (see keepLog).
	debug    *slog.Logger // Nil unless BENCH_DEBUG is set.
	app      *application.App
	native   *appShell // Nil in the preview.
	emitter  *emitter
	engine   engine
	watchdog io.Closer
	unlock   func() // Lets the support folder's lock go; nil without one.

	// forward brings Bench forward, once the shell exists, for another
	// Bench that starts. Wails can ask for that as soon as the app exists.
	forward atomic.Pointer[func()]
	// scripts carries out the links and script subcommands that macOS and
	// other Benches hand this one, once the engine exists.
	scripts atomic.Pointer[scriptTarget]
	// stamps takes each script subcommand that Forward sends once, while
	// it's fresh.
	stamps stampGuard

	shutdownOnce sync.Once
}

// appOptions returns the Wails options. In the app, Bench is a single
// instance: a second one brings the first forward and exits, before it
// builds an engine that could move windows. What a second one sends is
// encrypted with the key in the support folder (forwardKey).
func (r *runner) appOptions() application.Options {
	opts := application.Options{
		Name:        appName,
		Description: "Gathers any set of apps into one window with tabs.",
		Assets: application.AssetOptions{
			Handler:        iconHandler(r.opts.Platform, application.AssetFileServerFS(frontend.FS)),
			DisableLogging: true,
		},
		Logger:     newLogger(logOutput),
		OnShutdown: r.shutdownOnQuit,
	}
	if nativeShell {
		// What other Benches send is encrypted with the support folder's
		// key, so that other apps can't send anything new
		// (ForwardKeyFile), and Forward stamps each script subcommand,
		// so that they can't send one again (stampGuard).
		key, err := forwardKey(r.opts.Dir)
		if err != nil {
			warn(fmt.Errorf("making the key that the bench command uses: %w", err))
			key = someKey()
		}
		opts.SingleInstance = &application.SingleInstanceOptions{
			UniqueID:               UniqueID,
			OnSecondInstanceLaunch: r.secondInstance,
			EncryptionKey:          key,
		}
		opts.ShouldQuit = r.shouldQuit
		// Wails would quit on SIGINT and SIGTERM as the Quit menu item
		// does, which asks about terminals that are running something;
		// quitOnSignals quits without asking instead.
		opts.DisableDefaultSignalHandler = true
	} else {
		port := r.opts.Port
		if port == 0 {
			port = previewPort
		}
		opts.Server = application.ServerOptions{Host: "localhost", Port: port}
		opts.Assets.Middleware = previewGuard(port)
	}
	return opts
}

// shouldQuit is Wails' ShouldQuit, which the shell answers
// (appShell.shouldQuit). Wails asks it only once the app runs, by when the
// shell exists.
func (r *runner) shouldQuit() bool {
	if r.native == nil {
		return true
	}
	return r.native.shouldQuit()
}

// scriptTarget carries out links and script subcommands: the engine's
// FollowLink and RunScript.
type scriptTarget struct {
	followLink func(link string) error
	runScript  func(args []string) error
}

// secondInstance is Wails' OnSecondInstanceLaunch. Another Bench that starts
// sends its arguments here. A bench:// link, which Wails adds for a Bench
// that macOS started to open one, goes to the engine's FollowLink, and a
// script subcommand that the bench command forwards (Forward), such as
// `tab Code`, to its RunScript, which checks the allow_scripts setting: any app
// of the user's could send these. A subcommand goes only if its stamp is
// fresh and new (stampGuard), as any app can post again what it recorded.
// Anything else, as from opening Bench again, brings Bench forward. Wails
// calls it from the one goroutine that reads a one-slot channel, which the
// main thread fills each time another Bench starts. So it must return
// without waiting for the main thread, as bringing Bench forward does:
// otherwise, once two more Benches start meanwhile, the main thread would
// block on the channel, and nothing could ever run on it again.
func (r *runner) secondInstance(data application.SecondInstanceData) {
	args := forwardedArgs(data.Args)
	link := len(args) == 1 && control.IsLink(args[0])
	if link || control.IsCommand(args) {
		if !link {
			if err := r.stamps.take(data.AdditionalData, time.Now()); err != nil {
				warn(fmt.Errorf("dropped a script command, as %w", err))
				return
			}
		}
		if s := r.scripts.Load(); s != nil {
			if link {
				go func() { _ = s.followLink(args[0]) }()
			} else {
				go func() { _ = s.runScript(args) }()
			}
		}
		return
	}
	if forward := r.forward.Load(); forward != nil {
		go (*forward)()
	}
}

// forwardedArgs returns another Bench's arguments without its program's
// name, and without the -psn_ argument that macOS may add.
func forwardedArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	var out []string
	for _, a := range args[1:] {
		if !strings.HasPrefix(a, "-psn_") {
			out = append(out, a)
		}
	}
	return out
}

// followLink follows a bench:// link that macOS hands Bench, once the
// engine exists.
func (r *runner) followLink(link string) {
	if s := r.scripts.Load(); s != nil {
		_ = s.followLink(link)
	}
}

// run builds the engine and the shell around it, and runs the app. Only
// the one Bench that runs gets here: Wails ends a second Bench in
// application.New.
func (r *runner) run(app *application.App) error {
	r.holdLog()
	r.app = app
	preview := &previewShell{}
	var sh shell = preview
	if nativeShell {
		r.native = newAppShell(app, r.opts.SystemDark)
		sh = r.native
		forward := r.native.bringForward
		r.forward.Store(&forward)
	}
	r.emitter = newEmitter(app.Event, sh)
	if r.debug != nil {
		r.emitter.viewFile = filepath.Join(r.opts.Dir, "view.json")
	}
	// The engine's warnings, and the notices, always go to the log: its
	// decisions too with BENCH_DEBUG.
	log := r.debug
	if log == nil {
		log = slog.New(slog.NewTextHandler(logOutput, &slog.HandlerOptions{Level: slog.LevelWarn}))
	}
	r.emitter.log = log

	if r.opts.Lock != nil {
		unlock, err := r.opts.Lock()
		if err != nil {
			return fmt.Errorf("starting Bench: %w", err)
		}
		r.unlock = unlock
	}
	if r.opts.Recover != nil {
		r.opts.Recover()
	}
	mainWindow := func() *application.WebviewWindow {
		if r.native == nil {
			return nil
		}
		return r.native.main
	}
	// activeWindow is the one of Bench's windows that the user is in.
	activeWindow := func() *application.WebviewWindow {
		if r.native != nil {
			if w := r.native.activeScreenWindow(); w != nil {
				return w
			}
		}
		return mainWindow()
	}
	// benchWindow is one of Bench's windows: the main window, for "", or a
	// display's window, by its key (decision 79).
	benchWindow := func(key string) *application.WebviewWindow {
		if key == "" {
			return mainWindow()
		}
		if r.native == nil {
			return nil
		}
		return r.native.screenWindow(key)
	}
	e, err := newEngine(workspace.Options{
		Platform:      r.opts.Platform,
		NewTerms:      r.opts.NewTerms,
		Emitter:       r.emitter,
		Dir:           r.opts.Dir,
		StartVSCode:   r.opts.StartVSCode,
		LoginItem:     loginItem(app),
		Demo:          r.opts.Demo,
		Log:           log,
		OpenLink:      linkOpener(app),
		Version:       r.opts.Version,
		LatestRelease: latestRelease(r.opts.Version),
		Updater:       r.opts.Updater,
		ChooseFolder:  folderChooser(app, activeWindow),
		ShowMenu:      menuShower(app, benchWindow),
	})
	if err != nil {
		r.letLockGo()
		return fmt.Errorf("starting Bench: %w", err)
	}
	r.engine = e
	r.scripts.Store(&scriptTarget{followLink: e.FollowLink, runScript: e.RunScript})
	// The global shortcuts. The preview's run nothing (previewRegistrar).
	var reg registrar = previewRegistrar{}
	if nativeShell {
		reg = app.GlobalShortcut
	}
	keys := &shortcutSet{reg: reg, e: e, system: r.opts.Platform.SystemKeys}
	r.emitter.keys = keys
	preview.registerShortcuts = keys.register
	app.RegisterService(application.NewService(newService(e)))

	if r.opts.Watchdog {
		if r.watchdog, err = StartWatchdog(r.opts.Dir); err != nil {
			warn(err)
		}
	}
	if r.native != nil {
		r.setUpNative(keys)
	}

	e.Start()
	if r.native == nil {
		// The app registers them once it has started (setUpNative).
		keys.register()
	}
	quit := app.Quit // It waits for the main thread itself.
	if r.native != nil {
		quit = r.native.quit
	}
	stopSignals := quitOnSignals(quit, quitSignals()...)
	err = app.Run()
	stopSignals()
	r.shutdown()
	if err != nil {
		return fmt.Errorf("running Bench: %w", err)
	}
	return nil
}

// setUpNative opens the main window and sets up the app menu, the menu bar
// item, and global shortcuts (keys).
func (r *runner) setUpNative(keys *shortcutSet) {
	n := r.native
	n.switchTab = r.engine.SwitchTab
	n.toast = r.emitter.Toast
	n.openPalette = func() { r.emitter.Command(paletteCommand) }
	n.openSettings = func() { r.emitter.Command(settingsCommand) }
	n.terminalClosed = r.engine.TerminalWindowClosed
	n.askToCloseTerminal = r.engine.AskToCloseTerminal
	n.dropFiles = r.engine.DropFiles
	n.useWindow = r.engine.UseWindow
	n.command = r.emitter.Command
	n.tagPopOut = r.opts.TagPopOut
	n.attachScreen = r.opts.AttachScreen
	n.detachScreen = r.opts.DetachScreen
	n.slideDown = r.opts.SlideDown
	n.slideUp = r.opts.SlideUp
	n.toggleDropdown = r.engine.ToggleDropdown
	n.applyAppearance = r.opts.Appearance
	n.place = r.opts.Place
	n.askToQuit = r.engine.AskToQuit
	n.askToQuitNow = r.engine.AskToQuitNow
	n.loggingOut = r.opts.Platform.LoggingOut
	n.registerShortcuts = keys.register

	n.openMain(r.engine.WindowStart(), nativeWindow(r.opts.Attach), nativeWindow(r.opts.Fill))

	n.menu = newAppMenu(menuActions{
		acknowledgements: n.openAcknowledgements,
		settings:         n.openSettings,
		command:          r.emitter.Command,
		act: func(f func(e engine) error) {
			if err := f(r.engine); err != nil {
				r.emitter.Toast(err.Error())
			}
		},
		fillScreen:    n.fillScreen,
		openLink:      r.openLink,
		reportProblem: r.reportProblem,
	})
	r.app.Menu.Set(n.menu.root)

	// Wails calls application event listeners on their own goroutines, so
	// these can wait for the main thread.
	r.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		n.menu.start()
		n.startTray()
		keys.register()
		r.startUpdater()
	})
	r.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		n.reopen()
	})
	// A bench:// link, from Safari, Shortcuts, or open(1): Info.plist's
	// CFBundleURLTypes has macOS send it to Bench, starting Bench if it
	// isn't running.
	r.app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(ev *application.ApplicationEvent) {
		r.followLink(ev.Context().URL())
	})
}

// startUpdater starts the updater, if there's one, telling the engine what
// it finds, and logging what goes wrong.
func (r *runner) startUpdater() {
	u := r.opts.Updater
	if u == nil {
		return
	}
	log := r.emitter.log
	u.Start(r.engine.FoundUpdate, r.engine.UpdateFinished, func(err error) {
		log.Warn("couldn't update Bench", "error", err)
	})
}

// latestRelease returns what asks GitHub for Bench's latest release, for
// the check_for_updates setting, saying which version asks: nil in the
// preview, which looks for none. The engine gives each look a deadline.
func latestRelease(version string) func(ctx context.Context) (update.Release, error) {
	if !nativeShell {
		return nil
	}
	return func(ctx context.Context) (update.Release, error) {
		return update.Latest(ctx, http.DefaultClient, update.LatestAPI, version)
	}
}

// nativeWindow returns a function that gives f a window's NSWindow, if it
// has one, or nil if f is nil.
func nativeWindow(f func(nsWindow unsafe.Pointer)) func(*application.WebviewWindow) {
	if f == nil {
		return nil
	}
	return func(w *application.WebviewWindow) {
		if ns := w.NativeWindow(); ns != nil {
			f(ns)
		}
	}
}

// quitSignals are the signals that quit Bench without asking about its
// terminals: SIGHUP, which comes as the terminal Bench runs in closes, and,
// in the macOS app, SIGINT and SIGTERM, which Wails would otherwise handle
// by quitting as the Quit menu item does, asking first. In the preview,
// Wails handles SIGINT and SIGTERM itself, and never asks.
func quitSignals() []os.Signal {
	if nativeShell {
		return []os.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM}
	}
	return []os.Signal{syscall.SIGHUP}
}

// quitOnSignals calls quit, which quits the app cleanly, putting every
// window back, when the first of signals comes; without it, SIGHUP would
// end Bench at once. Later signals are dropped, so that a second one
// doesn't end Bench before it has put every window back. A signal that
// Bench started with ignored, as nohup starts it ignoring SIGHUP, stays
// ignored, so that Bench keeps running when its terminal closes: listening
// for it would stop it being ignored. It returns a function that stops
// listening.
func quitOnSignals(quit func(), signals ...os.Signal) (stop func()) {
	var listen []os.Signal
	for _, sig := range signals {
		if !signal.Ignored(sig) {
			listen = append(listen, sig)
		}
	}
	if len(listen) == 0 {
		return func() {}
	}
	// Go drops a signal that would block the channel, so once the first
	// has been taken, every later one fills the channel or is dropped.
	c := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(c, listen...)
	go func() {
		select {
		case <-c:
			quit()
		case <-done:
		}
	}()
	return func() {
		signal.Stop(c)
		close(done)
	}
}

// shutdownOnQuit is Wails' shutdown hook. On macOS it runs on the main
// thread, which mustn't wait for anything that needs the main thread, so it
// puts windows back on another goroutine and waits for that, but only up to
// shutdownWait.
func (r *runner) shutdownOnQuit() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.shutdown()
	}()
	select {
	case <-done:
	case <-time.After(shutdownWait):
		warn(errors.New("quitting before every window was put back; the watchdog will finish"))
	}
}

// shutdown stops events reaching the frontend, closes the engine (which puts
// every parked window back and empties parked.json), then lets the support
// folder's lock go and the watchdog after it, and closes the platform. It
// runs once; later calls wait for the first.
func (r *runner) shutdown() {
	r.shutdownOnce.Do(func() {
		if r.native != nil {
			r.native.quitting.Store(true)
		}
		if r.emitter != nil {
			r.emitter.close()
		}
		if r.engine != nil {
			if err := r.engine.Close(); err != nil {
				warn(fmt.Errorf("quitting: %w", err))
			}
		}
		// The watchdog takes the lock before it looks at parked.json, so
		// holding it while closing the watchdog would only keep it waiting.
		r.letLockGo()
		if r.watchdog != nil {
			if err := r.watchdog.Close(); err != nil {
				warn(fmt.Errorf("quitting: letting the watchdog go: %w", err))
			}
		}
		if c, ok := r.opts.Platform.(interface{ Close() }); ok {
			c.Close()
		}
	})
}

// letLockGo lets the support folder's lock go, if Run took it.
func (r *runner) letLockGo() {
	if r.unlock != nil {
		r.unlock()
		r.unlock = nil
	}
}

// loginItem returns Wails' Autostart manager as Open at login, or nil where
// it isn't supported (the preview).
func loginItem(app *application.App) workspace.LoginItem {
	if !nativeShell {
		return nil
	}
	if _, err := app.Autostart.IsEnabled(); errors.Is(err, application.ErrAutostartNotSupported) {
		return nil
	}
	return app.Autostart
}

// warn reports a problem that doesn't stop Bench, in the log.
func warn(err error) {
	slog.New(slog.NewTextHandler(logOutput, nil)).Warn(err.Error())
}
