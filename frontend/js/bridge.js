// The bridge to Go: bound methods of ui.Service and events from it.
//
// In the app (and the browser preview), calls go through the Wails runtime,
// which the asset server provides at /wails/runtime.js. A test can set
// window.__BENCH_MOCK__ before the page loads, with { call(method, args) =>
// Promise, on(event, handler) }, to stand in for Go.

const SERVICE = 'github.com/itbm/bench/internal/ui.Service.';

let runtime = null;
let connected = null;

// load returns the Wails runtime, importing it the first time.
function load() {
  if (!runtime) {
    watchEventSocket();
    runtime = import('/wails/runtime.js');
  }
  return runtime;
}

// watchEventSocket notices each time the browser preview's event socket
// opens. In Wails' server mode, events come over a WebSocket to
// /wails/events that the runtime opens a moment after it loads, and opens
// again if it drops; events sent while it isn't open are lost. The app's
// web view gets events directly and never opens one.
function watchEventSocket() {
  const Native = window.WebSocket;
  if (!Native) return;
  window.WebSocket = class extends Native {
    constructor(...args) {
      super(...args);
      if (String(args[0]).includes('/wails/events')) {
        this.addEventListener('open', () => { if (connected) connected(); });
      }
    }
  };
}

// runtimeReady resolves once the Wails runtime has loaded, which sets up
// window._wails, or at once with a test's stand-in for Go, which loads no
// runtime.
export function runtimeReady() {
  return mock() ? Promise.resolve() : load();
}

// onConnected calls handler each time the browser preview's event socket
// opens, so that the UI can catch up on events it missed.
export function onConnected(handler) {
  connected = handler;
}

function mock() {
  return typeof window !== 'undefined' ? window.__BENCH_MOCK__ : undefined;
}

// WINDOW is the Bench window that this page draws: "" for the main
// window, or a display's window's key, from the page's ?window=
// (decision 79).
export const WINDOW = typeof location === 'undefined' ? '' : new URLSearchParams(location.search).get('window') || '';

// activeWindow is the window that the user is in, as the last View
// (View.active) or bench:active event said, or as this page last told Go
// (claimWindow). claiming is the claim on its way to Go, if any.
let activeWindow = '';
let claiming = null;

// PASSIVE are the methods that don't act on the current tab, or that say
// which window they are for: a page may call them while the user is in
// another of Bench's windows. Every other call makes this page's window
// the active one first (claimWindow), so that it acts on the tab that
// this page shows.
const PASSIVE = new Set([
  'Ready', 'ReadyWindow', 'UseWindow', 'SetPaneArea', 'SetWindowPaneArea', 'SetOverlay', 'SetWindowOverlay', 'ShowPreview',
  'ShowWindowPreview', 'HidePreview', 'ShowMenu', 'SetDialogSize', 'TermInput', 'TermResize', 'TermSnapshot', 'TermAttach',
  'TermAck', 'TermDetach', 'TermClear', 'PreviewSettings', 'PreviewTree', 'PreviewTabFromWindows', 'CheckShortcuts',
  'PauseShortcuts', 'WebAppChoice', 'ChooseFolder', 'SetDemoScreen', 'SetDemoMonitor', 'SetDemoVoiceOver',
  'SetDemoWindowTool', 'DemoModifiers', 'DemoToolMoves', 'DemoNotify', 'DemoComeForward',
]);

// noteActiveWindow notes which window the user is in, from a View or a
// bench:active event.
export function noteActiveWindow(key) {
  activeWindow = key || '';
}

// isActiveWindow reports whether the user is in this page's window.
export function isActiveWindow() {
  return activeWindow === WINDOW;
}

// claimWindow makes this page's window the active one, if it isn't, as
// the user clicks or types in it. It resolves once Go has answered, for
// each caller, so that a call made while another's claim is on its way
// waits for it too: Go can handle calls out of order.
export function claimWindow() {
  if (claiming) return claiming;
  if (activeWindow === WINDOW) return Promise.resolve();
  activeWindow = WINDOW;
  // If it fails, the window has closed, or Go has gone: the call that
  // follows fails too, and says so.
  claiming = callGo('UseWindow', [WINDOW]).catch(() => {}).then(() => { claiming = null; });
  return claiming;
}

// call calls a bound method of ui.Service by name. It resolves with the
// method's result, or rejects with an Error whose message is Go's. With no
// claim to wait for, the call leaves at once, so that calls leave in the
// order that they're made.
export async function call(method, ...args) {
  if ((claiming || activeWindow !== WINDOW) && !PASSIVE.has(method)) await claimWindow();
  return callGo(method, args);
}

async function callGo(method, args) {
  const m = mock();
  if (m) return m.call(method, args);
  const { Call } = await load();
  return Call.ByName(SERVICE + method, ...args);
}

// on calls handler with each event's data.
export async function on(event, handler) {
  const m = mock();
  if (m) {
    m.on(event, handler);
    return;
  }
  const { Events } = await load();
  Events.On(event, (e) => handler(e.data));
}

// clipboardText resolves with the text on the clipboard, and
// setClipboardText puts text there, for a terminal's Copy and Paste menu
// entries, which, unlike ⌘C and ⌘V, come with no copy or paste event. In the
// app they use the Wails runtime, as a page may not read the clipboard
// itself; in the browser preview (browser set), whose Go has no clipboard,
// they use the browser's. A test's stand-in for Go can give its own
// ({ text(), setText(text) }).
export async function clipboardText(browser) {
  const m = mock();
  if (m && m.clipboard) return m.clipboard.text();
  if (browser || m) return navigator.clipboard ? navigator.clipboard.readText() : '';
  const { Clipboard } = await load();
  return Clipboard.Text();
}

export async function setClipboardText(text, browser) {
  const m = mock();
  if (m && m.clipboard) return m.clipboard.setText(text);
  if (browser || m) return navigator.clipboard ? navigator.clipboard.writeText(text) : undefined;
  const { Clipboard } = await load();
  return Clipboard.SetText(text);
}

// errorText returns the message to show for a rejected call.
export function errorText(err) {
  if (!err) return 'Something went wrong.';
  if (typeof err === 'string') return err;
  if (typeof err.message === 'string' && err.message) return err.message;
  return String(err);
}
