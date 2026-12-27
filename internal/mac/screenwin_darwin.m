//go:build darwin && cgo && !server

// screenwin_darwin.m: the windows that Bench opens on other displays, for
// the tabs that belong to them (decision 79). Each fills its display's
// visible area, at Bench's level, just below normal windows, as the main
// window is, so that the windows docked in it stay above it; it can't be
// moved; and it has its own container for the web views of the pages that
// it shows. While its page has a menu, dialog, or drag open, it's raised
// above the docked windows, and its web views are hidden, as the main
// window is (benchSetRaised).
//
// Main thread only, apart from the entry points, which hop there.

#import "internal_darwin.h"

// BenchScreenWindow is a display's window, as Bench keeps it.
@interface BenchScreenWindow : NSObject
@property (nonatomic, copy) NSString *key;
@property (nonatomic, weak) NSWindow *window;
@property (nonatomic, strong) NSView *container;
@property (nonatomic) BOOL raised;
@property (nonatomic, strong) id closeToken;
// The keyboard focus around raised mode, as the main window keeps it (see
// gRestoreFocus): the web view that had the focus when the window was
// raised, and then, if it's still hidden when the window is lowered, the
// web view that gets the focus as it's shown, and since when. Go asks again
// itself for a web view that it wanted focused while the window was raised.
@property (nonatomic, weak) NSView *restoreFocus;
@property (nonatomic, weak) NSView *shownFocus;
@property (nonatomic) CFAbsoluteTime shownFocusSince;
@end

@implementation BenchScreenWindow
@end

// gScreenWindows holds the displays' windows, by key. Main thread only.
static NSMutableDictionary<NSString *, BenchScreenWindow *> *gScreenWindows = nil;

static NSMutableDictionary<NSString *, BenchScreenWindow *> *benchScreenWindows(void) {
	if (gScreenWindows == nil) {
		gScreenWindows = [NSMutableDictionary dictionary];
	}
	return gScreenWindows;
}

NSView *benchContainerForWindow(NSString *key) {
	if (key.length == 0) {
		return benchWebContainerView();
	}
	BenchScreenWindow *sw = benchScreenWindows()[key];
	if (sw == nil || sw.window == nil) {
		return nil;
	}
	return sw.container;
}

NSString *benchScreenWindowKey(NSWindow *window) {
	if (window == nil) {
		return nil;
	}
	for (BenchScreenWindow *sw in [benchScreenWindows() allValues]) {
		if (sw.window == window) {
			return sw.key;
		}
	}
	return nil;
}

// benchScreenWindowOf returns the display's window that a view is in, or nil.
static BenchScreenWindow *benchScreenWindowOf(NSView *view) {
	NSString *key = benchScreenWindowKey(view.window);
	return key != nil ? benchScreenWindows()[key] : nil;
}

BOOL benchScreenWindowHere(void) {
	for (BenchScreenWindow *sw in [benchScreenWindows() allValues]) {
		NSWindow *window = sw.window;
		if (window != nil && window.isVisible && window.isOnActiveSpace) {
			return YES;
		}
	}
	return NO;
}

// benchScreenLevel is the level for a display's window: above the docked
// windows while it's raised, Bench is the active app, and it has the
// keyboard, and otherwise just below normal windows.
static NSWindowLevel benchScreenLevel(BenchScreenWindow *sw) {
	return sw.raised && [NSApp isActive] && NSApp.keyWindow == sw.window ? NSFloatingWindowLevel : BenchLevel;
}

void benchUpdateScreenLevels(void) {
	for (BenchScreenWindow *sw in [benchScreenWindows() allValues]) {
		NSWindow *window = sw.window;
		if (window != nil) {
			window.level = benchScreenLevel(sw);
		}
	}
}

#pragma mark - Keyboard focus

// benchScreenFocusedIn reports whether the keyboard focus in a display's
// window is in view (view itself or a view inside it).
static BOOL benchScreenFocusedIn(BenchScreenWindow *sw, NSView *view) {
	NSResponder *responder = sw.window.firstResponder;
	return view != nil && [responder isKindOfClass:[NSView class]] && [(NSView *)responder isDescendantOf:view];
}

// benchScreenUIHasFocus reports whether the UI's web view, or nothing, has
// the keyboard focus in a display's window.
static BOOL benchScreenUIHasFocus(BenchScreenWindow *sw) {
	NSWindow *window = sw.window;
	NSResponder *responder = window.firstResponder;
	return responder == nil || responder == window || benchScreenFocusedIn(sw, benchFindUIWebView(window));
}

// benchScreenRaiseFocus gives the UI the keyboard focus as a display's
// window is raised, for the menu or dialog that's opening. A web view that
// had it gets it back when the window is lowered (benchScreenLowerFocus).
static void benchScreenRaiseFocus(BenchScreenWindow *sw) {
	NSWindow *window = sw.window;
	sw.restoreFocus = nil;
	sw.shownFocus = nil;
	if (benchScreenFocusedIn(sw, sw.container)) {
		NSView *view = (NSView *)window.firstResponder;
		while (view.superview != nil && view.superview != sw.container) {
			view = view.superview;
		}
		sw.restoreFocus = view;
	}
	WKWebView *ui = benchFindUIWebView(window);
	if (ui != nil) {
		[window makeFirstResponder:ui];
	}
}

// benchScreenLowerFocus gives the keyboard focus, as a display's window is
// lowered, back to the web view that had it before, if the UI still has it.
// A web view that's still hidden gets it when it's shown.
static void benchScreenLowerFocus(BenchScreenWindow *sw) {
	NSView *target = sw.restoreFocus;
	sw.restoreFocus = nil;
	if (target == nil || target.window != sw.window || !benchScreenUIHasFocus(sw)) {
		return;
	}
	if (target.hiddenOrHasHiddenAncestor) {
		sw.shownFocus = target;
		sw.shownFocusSince = CFAbsoluteTimeGetCurrent();
		return;
	}
	[sw.window makeFirstResponder:target];
}

void benchScreenFocusShownView(NSView *view) {
	BenchScreenWindow *sw = benchScreenWindowOf(view);
	if (sw == nil || sw.shownFocus != view || sw.raised) {
		return;
	}
	sw.shownFocus = nil;
	if (benchShownFocusStands(sw.shownFocusSince) && benchScreenUIHasFocus(sw)) {
		[sw.window makeFirstResponder:view];
	}
}

void benchScreenYieldFocusFrom(NSView *view) {
	BenchScreenWindow *sw = benchScreenWindowOf(view);
	if (sw == nil) {
		return;
	}
	if (sw.shownFocus == view) {
		sw.shownFocus = nil; // It isn't to be shown after all.
	}
	WKWebView *ui = benchFindUIWebView(sw.window);
	if (ui != nil && benchScreenFocusedIn(sw, view)) {
		[sw.window makeFirstResponder:ui];
	}
}

void benchScreenForgetFocus(void) {
	for (BenchScreenWindow *sw in [benchScreenWindows() allValues]) {
		sw.shownFocus = nil;
	}
}

void benchScreenForgetFocusIn(NSWindow *window) {
	NSString *key = benchScreenWindowKey(window);
	if (key != nil) {
		benchScreenWindows()[key].shownFocus = nil;
	}
}

#pragma mark - Attaching and raising

// benchScreenFrame returns a frame in global coordinates (top-left origin,
// y down, from the primary screen's top left) in AppKit's screen
// coordinates, up from the primary screen's bottom left. Main thread only.
static NSRect benchScreenFrame(double x, double y, double w, double h) {
	NSScreen *primary = [NSScreen screens].firstObject;
	double primaryHeight = primary != nil ? primary.frame.size.height : 0;
	return NSMakeRect(x, primaryHeight - y - h, w, h);
}

// benchForgetScreenWindow forgets a display's window, and moves its web
// views back to the main window.
static void benchForgetScreenWindow(NSString *key) {
	BenchScreenWindow *sw = benchScreenWindows()[key];
	if (sw == nil) {
		return;
	}
	if (sw.closeToken != nil) {
		[[NSNotificationCenter defaultCenter] removeObserver:sw.closeToken];
		sw.closeToken = nil;
	}
	benchWebDetachScreenContainer(key);
	[sw.container removeFromSuperview];
	[benchScreenWindows() removeObjectForKey:key];
}

void benchAttachScreenWindow(void *nsWindow, const char *key, double x, double y, double w, double h) {
	if (nsWindow == NULL) {
		return;
	}
	void *pointer = nsWindow;
	NSString *name = benchString(key);
	benchOnMain(^{
		if (benchStopped() || name.length == 0) {
			return;
		}
		NSWindow *window = benchLiveWindow(pointer);
		if (window == nil) {
			return;
		}
		BenchScreenWindow *sw = benchScreenWindows()[name];
		if (sw != nil && sw.window != window) {
			benchForgetScreenWindow(name);
			sw = nil;
		}
		if (sw == nil) {
			sw = [[BenchScreenWindow alloc] init];
			sw.key = name;
			sw.window = window;
			benchScreenWindows()[name] = sw;

			// As the main window: managed, so that it stays on its desktop
			// with the windows docked in it although it isn't at the normal
			// level, and never in full screen. The user can't move it: it
			// fills its display.
			NSWindowCollectionBehavior behaviour = window.collectionBehavior;
			behaviour &= ~(NSWindowCollectionBehaviorFullScreenPrimary | NSWindowCollectionBehaviorFullScreenAuxiliary |
			               NSWindowCollectionBehaviorTransient | NSWindowCollectionBehaviorStationary |
			               NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorMoveToActiveSpace);
			behaviour |= NSWindowCollectionBehaviorManaged | NSWindowCollectionBehaviorFullScreenNone;
			window.collectionBehavior = behaviour;
			window.movable = NO;
			window.allowsToolTipsWhenApplicationIsInactive = YES;

			sw.container = benchMakeWebContainer(window, benchFindUIWebView(window));
			if (sw.container != nil) {
				benchWebAttachScreenContainer(name, sw.container);
			}
			sw.closeToken = [[NSNotificationCenter defaultCenter] addObserverForName:NSWindowWillCloseNotification object:window queue:nil usingBlock:^(NSNotification *note) {
				(void)note;
				benchForgetScreenWindow(name);
			}];
		}
		window.level = benchScreenLevel(sw);
		NSRect frame = benchScreenFrame(x, y, w, h);
		if (!NSEqualRects(window.frame, frame)) {
			[window setFrame:frame display:YES];
		}
		// The UI's web view, and so the container over it, fills the
		// window, which has no title bar.
		WKWebView *ui = benchFindUIWebView(window);
		if (ui != nil && window.contentView != nil && !NSEqualRects(ui.frame, window.contentView.bounds)) {
			ui.frame = window.contentView.bounds;
			ui.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
		}
		if (sw.container != nil && ui != nil) {
			sw.container.frame = [window.contentView convertRect:ui.bounds fromView:ui];
		}
	});
}

void benchDetachScreenWindow(const char *key) {
	NSString *name = benchString(key);
	benchOnMain(^{
		benchForgetScreenWindow(name);
	});
}

void benchSetScreenWindowRaised(const char *key, int raised) {
	NSString *name = benchString(key);
	BOOL up = raised != 0;
	benchOnMain(^{
		BenchScreenWindow *sw = benchScreenWindows()[name];
		if (sw == nil || sw.window == nil) {
			return;
		}
		BOOL was = sw.raised;
		sw.raised = up;
		if (up && !was) {
			benchScreenRaiseFocus(sw);
		}
		// Hiding the container hides every web view and keeps each one's
		// own hidden state, so lowering again shows just the ones that
		// showed.
		sw.container.hidden = up;
		sw.window.level = benchScreenLevel(sw);
		if (!up && was) {
			benchScreenLowerFocus(sw);
			benchWebShowWaitingDialogs();
		}
	});
}

void benchFocusScreenWindowUI(const char *key) {
	NSString *name = benchString(key);
	benchOnMain(^{
		if (benchStopped()) {
			return;
		}
		BenchScreenWindow *sw = benchScreenWindows()[name];
		NSWindow *window = sw.window;
		if (window == nil) {
			return;
		}
		// The UI is to have the focus, so no web view takes it as the window
		// is lowered, or as it's shown after that.
		sw.restoreFocus = nil;
		sw.shownFocus = nil;
		benchActivateBench();
		[window makeKeyAndOrderFront:nil];
		WKWebView *ui = benchFindUIWebView(window);
		if (ui != nil) {
			[window makeFirstResponder:ui];
		}
		window.level = benchScreenLevel(sw);
	});
}
