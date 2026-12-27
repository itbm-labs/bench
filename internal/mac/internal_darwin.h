// internal_darwin.h shares declarations between the Objective-C files of
// internal/mac. Only .m files include it; cgo sees bridge_darwin.h alone.

#ifndef BENCH_INTERNAL_DARWIN_H
#define BENCH_INTERNAL_DARWIN_H

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <WebKit/WebKit.h>

#include "bridge_darwin.h"

NS_ASSUME_NONNULL_BEGIN

// ---------- Threads (observe_darwin.m) ----------

// benchAXQueue is the serial queue for Accessibility observer work: making
// observers, registering notifications, and handling them. It keeps that
// work, which talks to other processes and can wait up to the messaging
// timeout, off the main thread, and in order.
dispatch_queue_t benchAXQueue(void);

// benchOnMain runs block on the main thread: at once if this is the main
// thread, or else later, with dispatch_async. It never waits.
void benchOnMain(dispatch_block_t block);

// benchOnMainIfRunning runs block on the main thread if the main thread is
// running its run loop (as in the app), and otherwise on this thread at
// once. It's for the few AppKit calls that are safe off the main thread
// but should run there when they can, so that they work before
// `bench arrange` starts its run loop (RunMainLoop).
void benchOnMainIfRunning(dispatch_block_t block);

// benchStopped reports whether benchStop has run (and benchStart hasn't run
// again since).
BOOL benchStopped(void);

// benchMainRunning reports whether the main thread runs its run loop, so
// that a block sent to it will run.
BOOL benchMainRunning(void);

// ---------- Strings (observe_darwin.m) ----------

// benchString copies a C string into an NSString. It returns @"" for NULL
// or text that isn't valid UTF-8, never nil.
NSString *benchString(const char *_Nullable s);

// benchCopyCString returns a malloc'd copy of s in UTF-8, or NULL for nil.
char *_Nullable benchCopyCString(NSString *_Nullable s);

// benchUTF8 returns s in UTF-8, valid while s is, never NULL.
const char *benchUTF8(NSString *_Nullable s);

// ---------- Accessibility (ax_darwin.m) ----------

// benchHandleAXNotification handles an Accessibility notification on the
// Accessibility queue. refID is the window ID registered with per-window
// notifications, or 0.
void benchHandleAXNotification(AXUIElementRef element, NSString *notification, pid_t pid, uint32_t refID);

// benchObserveApp starts watching an app's windows, retrying with a
// growing delay while the app isn't ready, up to a few times. With
// announce, windows it finds once watching starts are reported as created,
// for apps that launched after Bench started; announce is remembered across
// retries, and if the app is already being watched its windows are announced
// at once. Accessibility queue only.
void benchObserveApp(pid_t pid, BOOL announce, int attempt);

// benchObserveAllApps starts watching every regular app that's running, if
// Bench has Accessibility permission, and otherwise checks again every few
// seconds until it does. Accessibility queue only.
void benchObserveAllApps(void);

// benchForgetApp stops watching an app that quit and forgets its windows.
// Accessibility queue only.
void benchForgetApp(pid_t pid);

// benchForgetEverything stops watching every app and empties the window
// registry. Accessibility queue only.
void benchForgetEverything(void);

// benchEmitFocusedWindow reports an app's focused window as focused, if the
// app is frontmost. Accessibility queue only.
void benchEmitFocusedWindow(pid_t pid);

// ---------- Apps (apps_darwin.m) ----------

// BenchAppSnapshot is what an app event reports, taken on the thread that
// saw the change. For BENCH_EV_APP_TERMINATED the app is neither active nor
// hidden; for BENCH_EV_APP_ACTIVATED it's active and not hidden, whatever
// NSRunningApplication says before its properties catch up.
@interface BenchAppSnapshot : NSObject
@property (nonatomic, readonly) pid_t pid;
@property (nonatomic, readonly, copy) NSString *bundleID;
@property (nonatomic, readonly, copy) NSString *name;
@property (nonatomic, readonly) BOOL hidden;
@property (nonatomic, readonly) BOOL active;
@property (nonatomic, readonly) BOOL regular;
- (instancetype)initWithApp:(NSRunningApplication *)app event:(int)kind NS_DESIGNATED_INITIALIZER;
- (instancetype)init NS_UNAVAILABLE;
@end

// benchEmitApp reports an app event to Go.
void benchEmitApp(int kind, BenchAppSnapshot *snapshot);

// benchIsRegular reports whether an app appears in the Dock.
BOOL benchIsRegular(NSRunningApplication *app);

// ---------- Screens (screens_darwin.m) ----------

// benchCollectScreens reports the screens to Go. With changed, Go also sends
// ScreensChanged. Main thread, except once at start.
void benchCollectScreens(BOOL changed);

// benchCollectScrollBars reports to Go whether macOS shows scroll bars all
// the time, rather than only while scrolling. Go sends ScrollBarsChanged
// when that has changed. Main thread only.
void benchCollectScrollBars(void);

// benchCollectStageManager reports to Go whether Stage Manager is on. Go
// sends StageManagerChanged when that has changed. Main thread only.
void benchCollectStageManager(void);

// ---------- Keys that macOS keeps (keys_darwin.m) ----------

// benchCollectSystemKeys reports to Go the input sources' shortcuts, how
// many input sources the user can switch between, and whether VoiceOver is
// on. Go sends SystemKeysChanged when they have changed. Main thread only.
void benchCollectSystemKeys(void);

// benchWatchSystemKeys starts watching VoiceOver being turned on and off,
// and input sources being turned on and off, and benchUnwatchSystemKeys
// stops. Main thread only.
void benchWatchSystemKeys(void);
void benchUnwatchSystemKeys(void);

// ---------- Bench's window (window_darwin.m) ----------

// The level Bench's windows normally sit at: just below normal windows. A
// macro rather than a constant, since NSNormalWindowLevel isn't a constant
// expression in every SDK.
#define BenchLevel (NSNormalWindowLevel - 1)

// benchFindUIWebView finds Wails' web view in window: the window's webView
// property, or else the first web view in its content view. Main thread
// only.
WKWebView *_Nullable benchFindUIWebView(NSWindow *window);

// benchMakeWebContainer puts a new view for web views in window, above its
// other views, exactly over reference (the UI's web view), or over the
// content view for nil, and returns it, or nil if the window has no
// content view. Its coordinates are the UI's content coordinates. Main
// thread only.
NSView *_Nullable benchMakeWebContainer(NSWindow *window, NSView *_Nullable reference);

// benchWebContainerView returns the view that holds web views in Bench's
// window, or nil before AttachWindow. Main thread only.
NSView *_Nullable benchWebContainerView(void);

// benchBenchWindow returns Bench's window, or nil. Main thread only.
NSWindow *_Nullable benchBenchWindow(void);

// benchBenchHere reports whether Bench's window, or a display's (decision
// 79), is on screen, on a desktop (Space) that's shown. Main thread only.
BOOL benchBenchHere(void);

// benchLiveWindow returns the app's window at pointer, a window pointer
// that Go read on another thread, or nil if no window of the app's is
// there: the window may have closed, and been freed, since. pointer isn't
// used as an object unless a window is found there. Main thread only.
NSWindow *_Nullable benchLiveWindow(void *_Nullable pointer);

// benchPanelAppearance returns the appearance that Bench's panels, the drop
// guide and the live preview, take (benchSetPanelsAppearance): nil for the
// system setting, which follows macOS. Main thread only.
NSAppearance *_Nullable benchPanelAppearance(void);

// benchThemeColour returns a colour that follows the appearance it's drawn
// in, as the UI's tokens do: dark, as 0xRRGGBB with its alpha, in a dark
// appearance, and light in a light one. Any thread.
NSColor *benchThemeColour(uint32_t dark, CGFloat darkAlpha, uint32_t light, CGFloat lightAlpha);

// benchReportContentFrame tells Go where Bench's content area is. Main
// thread only.
void benchReportContentFrame(void);

// benchDetachWindow stops watching Bench's window. Main thread only.
void benchDetachWindow(void);

// benchUIWebView returns Wails' web view, which shows Bench's UI, or nil.
// Main thread only.
WKWebView *_Nullable benchUIWebView(void);

// benchActivateBench makes Bench the active app, if it isn't. Main thread
// only.
void benchActivateBench(void);

// benchFocusView activates Bench, brings its window forward, and gives view
// (a web view in it), or the UI's web view for nil, the keyboard focus.
// While Bench is raised, a web view gets it when Bench is lowered. A web
// view in a display's window brings that window forward instead, and gets
// the focus unless it's hidden. Main thread only.
void benchFocusView(NSView *_Nullable view);

// benchYieldFocusFrom gives the UI's web view the keyboard focus if view,
// or a view inside it, has it: for a web view that's about to be hidden,
// moved, or closed, so that the keys don't go to nothing. Main thread only.
void benchYieldFocusFrom(NSView *view);

// benchFocusShownView gives view, a web view that has just been shown, the
// keyboard focus, if it was to get it back as Bench was lowered but was
// still hidden then, and the UI still has it. Main thread only.
void benchFocusShownView(NSView *view);

// benchBenchPressHeld reports whether the mouse button held now was pressed
// in one of Bench's own windows (a divider, or the edge of Bench's window),
// so that it isn't the user dragging another app's window. Any thread.
BOOL benchBenchPressHeld(void);

// ---------- Web views (web_darwin.m) ----------

// benchWebAttachContainer puts the web views that exist into a new
// container: those of the main window's tabs, and, hidden, those of
// displays' windows that aren't attached. Main thread only.
void benchWebAttachContainer(NSView *container);

// benchWebAttachScreenContainer puts the web views that a display's
// window, by its key, shows into its new container, and
// benchWebDetachScreenContainer moves them back into the main window's
// container, hidden, as the window closes. Main thread only.
void benchWebAttachScreenContainer(NSString *key, NSView *container);
void benchWebDetachScreenContainer(NSString *key);

// ---------- Displays' windows (screenwin_darwin.m, decision 79) ----------

// benchShownFocusStands reports whether a web view that was still hidden
// as its window was lowered, at since (CFAbsoluteTimeGetCurrent), may still
// take the keyboard focus as it's shown: Go shows the web views straight
// after lowering the window, so one shown later isn't shown for that. Any
// thread.
BOOL benchShownFocusStands(CFAbsoluteTime since);

// benchScreenWindowHere reports whether a display's window is on screen, on
// a desktop (Space) that's shown. Main thread only.
BOOL benchScreenWindowHere(void);

// benchScreenFocusShownView is benchFocusShownView for a web view in a
// display's window, and benchScreenYieldFocusFrom benchYieldFocusFrom.
// They do nothing for a view in another window. Main thread only.
void benchScreenFocusShownView(NSView *view);
void benchScreenYieldFocusFrom(NSView *view);

// benchScreenForgetFocus has no web view in a display's window take the
// keyboard focus as it's shown, once the user has gone to another app. Main
// thread only.
void benchScreenForgetFocus(void);

// benchScreenForgetFocusIn does so for one display's window, as the focus
// there goes elsewhere first. Main thread only.
void benchScreenForgetFocusIn(NSWindow *window);

// benchContainerForWindow returns the view that holds web views in one of
// Bench's windows: a display's window, by its key, or the main window's
// (benchWebContainerView), for nil or "". It's nil before the window is
// attached. Main thread only.
NSView *_Nullable benchContainerForWindow(NSString *_Nullable key);

// benchScreenWindowKey returns the key of a display's window, or nil for
// any other window. Main thread only.
NSString *_Nullable benchScreenWindowKey(NSWindow *_Nullable window);

// benchUpdateScreenLevels puts each display's window at its level, as Bench
// becomes active or not, or another window takes the keyboard. Main thread
// only.
void benchUpdateScreenLevels(void);

// benchWebViewForItem returns an item's web view, or nil. Main thread only.
WKWebView *_Nullable benchWebViewForItem(NSString *itemID);

// benchWebCloseAll closes every web view. Main thread only.
void benchWebCloseAll(void);

// benchWebItemAtPoint returns the ID of the Web item whose web view, shown
// in window, is at a point in window coordinates, or nil. Main thread only.
NSString *_Nullable benchWebItemAtPoint(NSWindow *window, NSPoint locationInWindow);

// benchWebItemHost returns the host of the page in a Web item's view, once
// it has come into view, or nil. Main thread only.
NSString *_Nullable benchWebItemHost(NSString *itemID);

// benchWebShowWaitingDialogs shows the alerts, confirmations, and requests
// for the camera or microphone that pages asked for while they couldn't be
// seen, for those that can be now. Main thread only.
void benchWebShowWaitingDialogs(void);

// ---------- Previews (preview_darwin.m) ----------

// benchPreviewStopOnMain hides the preview and stops capturing. Main thread
// only.
void benchPreviewStopOnMain(void);

// ---------- Drags and popped-out windows (drag_darwin.m) ----------

// benchMarkPopOut gives one of Bench's windows the identifier of an item's
// popped-out window ("bench.item:" and the item's ID), for its drags, and
// when it gets and loses the keyboard, to be reported. Main thread only.
void benchMarkPopOut(NSWindow *window, NSString *itemID);

// benchAddBackToBench puts a Back to Bench button in the title bar of an
// item's popped-out window, which reports BENCH_EV_DOCK_REQUESTED. Main
// thread only.
void benchAddBackToBench(NSWindow *window, NSString *itemID);

// benchWatchPopOuts starts watching Bench's popped-out windows getting and
// losing the keyboard, and benchUnwatchPopOuts stops, and stops tracking
// drags too. Main thread only.
void benchWatchPopOuts(void);
void benchUnwatchPopOuts(void);

// ---------- The drop guide (guide_darwin.m) ----------

// benchDropGuideStopOnMain hides the drop guide. Main thread only.
void benchDropGuideStopOnMain(void);

// ---------- Notifications (notify_darwin.m) ----------

// benchNotificationsSetUp makes Bench the notification centre's delegate,
// so clicks are reported. It does nothing without a bundle identifier.
void benchNotificationsSetUp(void);

// benchEmitItem reports an item event (a web view's title or notification,
// or a click on a notification) to Go, or, with an empty itemID, an event
// about Bench's window, the user logging out, the Mac waking, or the user
// going to Bench's desktop. Its page goes with benchEmitPage, in
// web_darwin.m.
void benchEmitItem(int kind, NSString *itemID, NSString *_Nullable title, NSString *_Nullable body);

NS_ASSUME_NONNULL_END

#endif
