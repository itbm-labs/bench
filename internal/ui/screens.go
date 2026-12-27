//go:build darwin || server

package ui

import (
	"net/url"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/itbm/bench/internal/layout"
	"github.com/itbm/bench/internal/workspace"
)

// This file has the windows that Bench opens on other displays, for the
// tabs that belong to them (decision 79). The engine says which there are
// (Emitter.ScreenWindows); the shell opens each, moves it as its display
// changes, and closes it once it isn't listed. Each loads the frontend for
// its own key (/?window=key), which draws the tab it shows, and fills its
// display's visible area, at Bench's level, with no title bar, as the
// platform makes it (Options.AttachScreen).

// screenWindowPrefix starts a display's window's Wails name, before its key.
const screenWindowPrefix = "screen:"

// screenWindow is a display's window, as the shell keeps it: w, its key,
// the frame it's to fill, in global coordinates, and its NSWindow, once it
// has one. Its fields are guarded by appShell.screenMu.
type screenWindow struct {
	w     *application.WebviewWindow
	key   string
	frame layout.Rect
	ns    unsafe.Pointer
}

// screenWindowOptions returns the options for a display's window, with a
// look: no frame, filling the display's visible area, where the platform
// puts it once it has an NSWindow, and not resizable. Files dropped on it
// go to the engine, as they do on the main window.
func screenWindowOptions(sw workspace.ScreenWindow, look windowLook) application.WebviewWindowOptions {
	x, y, width, height := mainPlace(sw.Frame)
	return application.WebviewWindowOptions{
		Name:             screenWindowPrefix + sw.Key,
		Title:            appName + " – " + sw.Screen,
		InitialPosition:  application.WindowXY,
		X:                x,
		Y:                y,
		Width:            width,
		Height:           height,
		URL:              screenURL(sw.Key),
		Frameless:        true,
		DisableResize:    true,
		BackgroundColour: look.background(),
		EnableFileDrop:   true,
		Mac: application.MacWindow{
			Appearance:         look.macAppearance(),
			CollectionBehavior: application.MacWindowCollectionBehaviorFullScreenNone,
			CornerType:         application.MacWindowCornerTypeSquare,
		},
	}
}

// screenURL is the page a display's window loads.
func screenURL(key string) string {
	return "/?" + url.Values{"window": {key}}.Encode()
}

// screenWindows opens a window for each display's window listed that isn't
// open, moves those whose display's area has changed, and closes those
// that aren't listed. Wails' window calls hop to the main thread
// themselves, without waiting.
func (s *appShell) screenWindows(wins []workspace.ScreenWindow) {
	if s.quitting.Load() {
		return
	}
	want := make(map[string]bool, len(wins))
	var closing []*screenWindow
	var opening []workspace.ScreenWindow
	type move struct {
		ns    unsafe.Pointer
		key   string
		frame layout.Rect
	}
	var moving []move
	s.screenMu.Lock()
	for _, sw := range wins {
		want[sw.Key] = true
		had, ok := s.screens[sw.Key]
		switch {
		case !ok:
			opening = append(opening, sw)
		case had.frame != sw.Frame:
			had.frame = sw.Frame
			if had.ns != nil {
				moving = append(moving, move{had.ns, had.key, had.frame})
			}
		}
	}
	for key, had := range s.screens {
		if !want[key] {
			closing = append(closing, had)
			delete(s.screens, key)
		}
	}
	if !want[s.active] {
		s.active = ""
	}
	s.screenMu.Unlock()

	for _, had := range closing {
		if s.detachScreen != nil {
			s.detachScreen(had.key)
		}
		had.w.Close()
	}
	for _, m := range moving {
		if s.attachScreen != nil {
			s.attachScreen(m.ns, m.key, m.frame)
		}
	}
	for _, sw := range opening {
		s.openScreenWindow(sw)
	}
}

// openScreenWindow opens a display's window. Closing it, as with ⌘W,
// leaves it open: it closes once its display has no tabs, or goes away,
// or Bench quits.
func (s *appShell) openScreenWindow(sw workspace.ScreenWindow) {
	w := s.app.Window.NewWithOptions(screenWindowOptions(sw, s.look()))
	kept := &screenWindow{w: w, key: sw.Key, frame: sw.Frame}
	// Its events look for it here, so it's kept before they're watched.
	s.screenMu.Lock()
	s.screens[sw.Key] = kept
	s.screenMu.Unlock()
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if s.quitting.Load() {
			return
		}
		s.screenMu.Lock()
		mine := s.screens[sw.Key] == kept
		s.screenMu.Unlock()
		if mine {
			e.Cancel()
		}
	})
	s.watchDrops(w, "", sw.Key)
	onceNative(w, func(ns unsafe.Pointer) {
		s.screenMu.Lock()
		kept.ns = ns
		frame, open := kept.frame, s.screens[sw.Key] == kept
		s.screenMu.Unlock()
		if open && s.attachScreen != nil {
			s.attachScreen(ns, sw.Key, frame)
		}
		s.keepLook(ns)
	})
}

// screenWindow returns the display's window with a key, or nil.
func (s *appShell) screenWindow(key string) *application.WebviewWindow {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if sw, ok := s.screens[key]; ok {
		return sw.w
	}
	return nil
}

// setActiveWindow notes the window that the user is in, for bringForward.
func (s *appShell) setActiveWindow(key string) {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if _, ok := s.screens[key]; ok || key == "" {
		s.active = key
	}
}

// activeScreenWindow returns the display's window that the user is in, or
// nil while they're in the main window.
func (s *appShell) activeScreenWindow() *application.WebviewWindow {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	if sw, ok := s.screens[s.active]; ok && s.active != "" {
		return sw.w
	}
	return nil
}
