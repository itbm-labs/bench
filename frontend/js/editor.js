// Tab properties: a sheet for a tab's own name, place among the tabs,
// colour, display, layout, and small-screen setting, or a new tab's, saved with
// SaveTab. It opens from a tab's menu (right-click a tab), the jump
// palette, Tab ▸ Tab Properties…, and + for a new tab. A new tab can start
// with an empty layout, or with windows that are open (fromwindows.js),
// which Tab ▸ New Tab from Open Windows…, the jump palette, and the
// welcome guide choose.
// The settings that apply to every tab are in the Settings dialog
// (settings.js).

import { WINDOW, call, errorText } from './bridge.js';
import { act, closeOverlay, openerKey, store, toast, update } from './state.js';
import { GRIP } from './dialogs.js';
import {
  autoName, followTicks, loadWindowsPreview, newWindowsDraft, renderWindowsChoice, suggestFor, tickedWindows,
} from './fromwindows.js';
import {
  esc, fmt, itemOf, keysOf, pairText, radioState, shortcutPrefix, tabKey, TAB_COLOURS, uniqueTabName, unsavedNote,
} from './util.js';

// PRESETS are the layout presets, in the order the editor shows them.
export const PRESETS = [
  { id: 'single', label: 'Single' },
  { id: 'side', label: 'Side by side' },
  { id: 'main-side', label: 'Main and side' },
  { id: 'three', label: 'Three columns' },
  { id: 'top-bottom', label: 'Top and bottom' },
  { id: 'grid', label: 'Grid of four' },
];

const SMALL_SCREENS = [
  { id: 'stack', label: 'Stack panes' },
  { id: 'tabs', label: 'One pane with sub-tabs' },
  { id: 'same', label: 'Keep the layout' },
];

// START_WITH are what a new tab can start with.
const START_WITH = [
  { id: 'empty', label: 'An empty layout' },
  { id: 'windows', label: 'Windows that are open' },
];

// openEditor opens Tab properties for tab index, or for a new tab if index
// is -1. A new tab's name starts as "New tab", numbered if a tab has that
// name already. A new tab starts with an empty layout, or with
// opts.start 'windows', with windows that are open, named after the first
// one's app. With opts.back, the dialog that opened it, the welcome guide,
// comes back as it closes: { overlay, focus, made }, where made, if it's
// given, runs with the name of the tab made.
export function openEditor(index, opts = {}) {
  const { ui } = store;
  const view = store.view;
  const tab = index >= 0 ? view.tabs[index] : null;
  if (index >= 0 && !tab) return;
  if (!ui.overlay) ui.opener = openerKey();
  ui.menu = null;
  ui.paneLater = null;
  ui.add = null;
  ui.settings = null;
  ui.overlay = 'editor';
  ui.editor = {
    index,
    // tabName is the tab's name when the editor opened, to find it by.
    tabName: tab ? tab.name : '',
    name: tab ? tab.name : uniqueTabName(view.tabs, 'New tab', -1),
    preset: tab ? tab.preset || 'single' : 'single',
    smallScreens: tab ? tab.smallScreens || 'stack' : 'stack',
    // colour is one of TAB_COLOURS, or '' for none, which a new tab has.
    // A tab's starts as Go sent it, which Go checks, so that Save keeps
    // even one the page doesn't know, unless another is chosen.
    colour: tab ? tab.colour || '' : '',
    // place is the place among the tabs chosen for the tab, counting from
    // 1, or 0 to leave it where it is, or put a new tab last (placeOf).
    place: 0,
    // screen is the display chosen for the tab, by its name, as the
    // Display field shows it, and screenStart what it showed as the
    // editor opened (screenOf): Save sends it only if it changed, or for
    // a new tab made in a display's window, which goes on that display.
    screen: '',
    screenStart: '',
    // The preview starts as the tab's own tree, until PreviewTree answers.
    preview: tab ? tab.root : null,
    previewSeq: 0,
    // busy is set while SaveTab, DeleteTab, or ResetLayout is on its way.
    busy: false,
    // start is what a new tab starts with: empty, or windows, whose ticks
    // win holds (newWindowsDraft). The name and layout follow the ticks
    // until the user types a name (nameTyped) or chooses a layout
    // (presetChosen).
    start: 'empty',
    win: null,
    nameTyped: false,
    presetChosen: false,
    back: index < 0 && opts.back ? opts.back : null,
  };
  ui.editor.screen = ui.editor.screenStart = screenOf(view, tab);
  ui.pendingFocus = 'tab-name';
  if (index < 0 && opts.start === 'windows') {
    setStartOf(ui.editor, 'windows');
  } else {
    loadPreview(ui.editor);
  }
  // base is the draft as it opened, to tell whether it has changed since
  // (editorChanged).
  ui.editor.base = stateOf(ui.editor);
  update();
}

// stateOf returns what a draft would save, to compare: its name, layout,
// small-screen setting, colour, place, what a new tab starts with, and the
// windows ticked.
function stateOf(d) {
  return JSON.stringify({
    name: d.name.trim(),
    preset: d.preset,
    smallScreens: d.smallScreens,
    colour: d.colour,
    place: d.place > 0 && d.place !== d.index + 1 ? d.place : 0,
    screen: d.screen,
    start: d.start,
    ticked: d.win ? [...d.win.ticked].sort() : null,
  });
}

// editorChanged reports whether Tab properties' draft has changes that
// Cancel would lose (discard.js).
export function editorChanged(d) {
  return Boolean(d) && stateOf(d) !== d.base;
}

// canSave reports whether the draft can be saved now: a new tab of windows
// needs a window ticked, as its Make tab button does.
export function canSave(view, d) {
  return !(d.index < 0 && d.start === 'windows' && d.win && !tickedWindows(view, d).length);
}

// saveLabel is the name of the draft's button that saves it: Make tab for
// a new tab of windows, or else Save.
export function saveLabel(d) {
  return d.index < 0 && d.start === 'windows' && d.win ? 'Make tab' : 'Save';
}

// setStart chooses what the new tab starts with: an empty layout, or
// windows that are open.
export function setStart(id) {
  const d = store.ui.editor;
  if (!d || d.index >= 0 || d.start === id) return;
  setStartOf(d, id);
  update();
}

// setStartOf sets what draft d starts with. Its name and layout follow,
// unless the user has chosen their own.
function setStartOf(d, id) {
  d.start = id === 'windows' ? 'windows' : 'empty';
  if (d.start === 'windows') {
    if (!d.win) d.win = newWindowsDraft(store.view);
    followTicks(d);
    return;
  }
  if (!d.nameTyped) d.name = uniqueTabName(store.view.tabs, 'New tab', -1);
  if (!d.presetChosen) d.preset = 'single';
  loadPreview(d);
}

// loadPreview asks Go for the tree the draft's preset would make. A custom
// layout shows the tab's own tree.
function loadPreview(d) {
  const view = store.view;
  if (d.start === 'windows') {
    loadWindowsPreview(d);
    return;
  }
  if (d.preset === 'custom') {
    const tab = view.tabs[d.index];
    d.preview = tab ? tab.root : null;
    return;
  }
  const seq = ++d.previewSeq;
  call('PreviewTree', d.index, d.preset).then((tree) => {
    if (store.ui.editor !== d || d.previewSeq !== seq) return;
    d.preview = tree || null;
    update();
  }, (err) => {
    if (store.ui.editor === d) toast(errorText(err));
  });
}

// setPreset chooses a preset in the draft.
export function setPreset(id) {
  const d = store.ui.editor;
  if (!d) return;
  d.presetChosen = true;
  if (d.preset === id) return;
  d.preset = id;
  loadPreview(d);
  update();
}

// setSmallScreens chooses the draft's small-screen setting.
export function setSmallScreens(id) {
  const d = store.ui.editor;
  if (!d) return;
  d.smallScreens = id;
  update();
}

// setColour chooses the draft's colour: one of TAB_COLOURS, or '' for none.
export function setColour(id) {
  const d = store.ui.editor;
  if (!d) return;
  d.colour = TAB_COLOURS.some((c) => c.id === id) ? id : '';
  update();
}

// setScreen chooses the draft's display, by its name.
export function setScreen(name) {
  const d = store.ui.editor;
  if (!d) return;
  d.screen = String(name || '');
  update();
}

// screenOf returns the display that the Display field starts with: the
// tab's own display, by its name, connected or not, or for a tab that
// belongs to none, or a new tab, the display of the window it's made in:
// the main window's, or a display's window's (decision 79).
function screenOf(view, tab) {
  const screens = view.screens || [];
  if (tab && tab.screen) return tab.screen;
  const own = WINDOW && (view.windows || []).find((w) => w.key === WINDOW);
  if (!tab && own) return own.screen;
  const main = screens.find((sc) => sc.main);
  return main ? main.name : '';
}

// screenShown reports whether Tab properties has a Display field: while Go
// lists the displays (View.screens), when there's more than one, or the
// tab belongs to one.
function screenShown(view, d) {
  const screens = view.screens || [];
  if (!screens.length) return false;
  const tab = d.index >= 0 ? view.tabs[d.index] : null;
  return screens.length > 1 || Boolean(tab && tab.screen);
}

// screenText says where the draft's tab shows with the display chosen.
function screenText(view, d) {
  const sc = (view.screens || []).find((x) => x.name === d.screen);
  if (!sc) return 'This display isn\u2019t connected, so the tab is in Bench\u2019s main window until it\u2019s back.';
  if (sc.main) return 'The tab shows in Bench\u2019s main window, wherever that is.';
  return 'The tab shows in Bench\u2019s window on ' + sc.name + '. While that display isn\u2019t connected, it\u2019s in the main window.';
}

// screenHTML returns the choice of display: each connected display, the
// main window's named so, and the tab's own while it isn't connected.
function screenHTML(view, d) {
  if (!screenShown(view, d)) return '';
  const screens = view.screens || [];
  const options = screens.map((sc) => ({ name: sc.name, label: sc.main ? sc.name + ' (main window)' : sc.name }));
  if (d.screen && !screens.some((sc) => sc.name === d.screen)) options.push({ name: d.screen, label: d.screen + ' (not connected)' });
  return '<div class="editor-row screen-row"><h3><label for="tab-screen">Display</label></h3>'
    + '<select class="select-input" id="tab-screen" data-key="tab-screen" aria-describedby="tab-screen-text">'
    + options.map((o) => '<option value="' + esc(o.name) + '"' + (o.name === d.screen ? ' selected' : '') + '>' + esc(o.label) + '</option>').join('')
    + '</select><p id="tab-screen-text" aria-live="polite">' + esc(screenText(view, d)) + '</p></div>';
}

// setName changes the draft's name. The field keeps what's typed in it
// without a redraw, so the note under it, which says what the tab will be
// called, changes in place.
export function setName(value) {
  const d = store.ui.editor;
  if (!d) return;
  d.name = value;
  d.nameTyped = true;
  const note = document.getElementById('tab-name-note');
  if (note) note.textContent = nameNote(store.view, d);
}

// nameNote says what the draft's tab will be called when that isn't the
// name typed: with no name, it's called Untitled, and Go numbers a name that
// another tab has, ignoring case (uniqueTabName). It's '' otherwise. It
// follows the tabs as they are, so it changes if a tab is added, renamed, or
// deleted while Tab properties is open.
export function nameNote(view, d) {
  const typed = d.name.trim();
  const fallback = d.start === 'windows' && d.win ? autoName(view, d) : 'Untitled';
  const name = uniqueTabName(view.tabs, typed || fallback, d.index);
  if (!typed) return 'With no name, it will be called ' + name + '.';
  if (name === typed) return '';
  const other = view.tabs.find((t, i) => i !== d.index && t.name.toLowerCase() === typed.toLowerCase());
  return 'There\'s already a tab called ' + (other ? other.name : typed) + ', so this one will be called ' + name + '.';
}

// setPlace chooses the draft's place among the tabs, counting from 1.
export function setPlace(value) {
  const d = store.ui.editor;
  if (!d) return;
  d.place = Math.max(0, Math.floor(Number(value)) || 0);
  update();
}

// placeCount is how many places the draft's tab can take: one for each tab,
// and one more for a new tab.
function placeCount(view, d) {
  return view.tabs.length + (d.index < 0 ? 1 : 0);
}

// placeOf is the draft's place among the tabs, counting from 1: the one
// chosen, or else where the tab is, or last for a new tab.
function placeOf(view, d) {
  const n = placeCount(view, d);
  if (d.place > 0) return Math.min(d.place, n);
  return d.index >= 0 ? d.index + 1 : n;
}

// ordinal returns n as 1st, 2nd, 3rd, 4th, and so on.
function ordinal(n) {
  const tens = n % 100;
  const suffix = tens >= 11 && tens <= 13 ? 'th' : { 1: 'st', 2: 'nd', 3: 'rd' }[n % 10] || 'th';
  return n + suffix;
}

// placeText names place n among the tabs, with the shortcut that a tab
// there has: shortcuts follow tab order, and only the first nine tabs have
// one.
function placeText(view, n) {
  const p = shortcutPrefix(view);
  return ordinal(n) + (p && n <= 9 ? ' (' + p + n + ')' : '');
}

// placeNote says how to reach the draft's tab when its place has no
// shortcut, or '' when it has one.
function placeNote(view, d) {
  if (!shortcutPrefix(view)) return 'Tabs have no shortcuts. Settings ▸ Keyboard can give them some.';
  if (placeOf(view, d) <= 9) return '';
  const k = keysOf(view);
  const steps = pairText(k.previousTab, k.nextTab);
  return 'Only the first nine tabs have shortcuts. Use ' + (steps ? steps + ' or ' : '') + 'Jump to… for this one.';
}

// shortcutText says which shortcut the draft's tab gets from its place,
// and where to change the keys, or '' when its place has none. It's in the
// part of the sheet that scrolls, as the fields above can't grow.
function shortcutText(view, d) {
  const p = shortcutPrefix(view);
  const n = placeOf(view, d);
  if (!p || n > 9) return '';
  return p + n + ', which follows the tab\'s position. Settings ▸ Keyboard changes the keys.';
}

// draftOf returns the TabDraft that SaveTab takes. Go numbers the name if
// it's taken (nameNote). It has a place only if one was chosen. A tab of
// windows with no name typed is named after the first one's app, by Go.
// Its colour is '' for none. It has a display only if one was chosen, or
// for a new tab made in a display's window (screenOf).
export function draftOf(d) {
  const screen = d.screen !== d.screenStart || (d.index < 0 && WINDOW && d.screen);
  return {
    name: d.name.trim() || (d.start === 'windows' ? '' : 'Untitled'),
    preset: d.preset,
    smallScreens: d.smallScreens,
    colour: d.colour,
    ...(d.place > 0 ? { place: d.place } : {}),
    ...(screen ? { screen: d.screen } : {}),
  };
}

// submit calls one of the editor's bound methods for draft d, and closes the
// editor if Go accepts it, after running accepted if it's given. While the
// call is on its way, the editor ignores further submissions, so that a
// double click can't add a tab twice, and a new View doesn't close it from
// under the call.
async function submit(d, method, args, accepted = null) {
  if (d.busy) return;
  d.busy = true;
  try {
    const r = await act(method, ...args);
    if (!r.ok) return;
    if (store.ui.editor !== d) return;
    if (accepted) accepted();
    closeOverlay();
  } finally {
    d.busy = false;
    // Check the draft against the latest View, which may have changed
    // while the call was on its way.
    if (store.ui.editor === d) update();
  }
}

// save saves the draft. A new tab of windows is made with
// NewTabFromWindows, of the windows ticked, and the dialog that opened the
// draft, if any, hears its name (openEditor's opts.back).
export async function save() {
  const d = store.ui.editor;
  if (!d) return;
  if (d.index < 0 && d.start === 'windows') {
    const ids = tickedWindows(store.view, d).map((w) => w.id);
    const draft = draftOf(d);
    const name = uniqueTabName(store.view.tabs, draft.name || autoName(store.view, d), -1);
    await submit(d, 'NewTabFromWindows', [draft, ids], () => {
      if (d.back && d.back.made) d.back.made(name);
    });
    return;
  }
  await submit(d, 'SaveTab', [d.index, draftOf(d)]);
}

// deleteTab deletes the draft's tab. Its windows move to "Not in a tab".
// The tab's button goes with it, so if it opened Tab properties, focus goes
// to the current tab's button instead. Once the View without the tab has
// come, render has done that already (followTabKey); until then, it's done
// here, and the focus follows the current tab when the View comes. (If the
// tab was current, Go chooses another, which the focus moves to then.)
export async function deleteTab() {
  const d = store.ui.editor;
  if (!d || d.index < 0) return;
  await submit(d, 'DeleteTab', [d.index], () => {
    const { ui, view } = store;
    const shown = view.tabs[d.index] && view.tabs[d.index].name === d.tabName;
    if (shown && ui.opener === tabKey(d.index)) ui.opener = tabKey(view.current);
  });
}

// resetLayout returns the draft's tab to its layout from config.toml.
export async function resetLayout() {
  const d = store.ui.editor;
  if (!d || d.index < 0) return;
  await submit(d, 'ResetLayout', [d.index]);
}

// followTab keeps the draft pointing at its tab when tabs are added or
// deleted elsewhere, by the tab's name, which is unique. It reports false if
// the tab has gone. A draft with a call on its way is left alone: its tab
// may be being renamed or deleted by that call.
export function followTab(d, view) {
  if (d.busy || d.index < 0) return true;
  if (view.tabs[d.index] && view.tabs[d.index].name === d.tabName) return true;
  const i = view.tabs.findIndex((t) => t.name === d.tabName);
  if (i < 0) return false;
  d.index = i;
  return true;
}

// renderMini draws a layout tree to scale: its splits, sized as they are,
// and in each pane what pane gives, its windows' chips by default. The
// overview of every tab (overview.js) draws its tabs' panes with it too.
export function renderMini(view, node, pane = miniChips) {
  if (!node) return '<div class="mini-loading">Getting the preview…</div>';
  if (node.type === 'pane') return pane(view, node);
  const sizes = node.sizes || [];
  return '<div class="mini-split" data-dir="' + esc(node.dir) + '">' + (node.children || []).map((c, n) =>
    '<div class="mini-cell" style="flex: ' + (Number(sizes[n]) || 1) + ' 1 0px">' + renderMini(view, c, pane) + '</div>').join('') + '</div>';
}

// miniChips draws a pane of Tab properties' preview: a chip for each of its
// windows, or a note that it's empty.
function miniChips(view, node) {
  const chips = (node.items || []).map((id) => {
    const it = itemOf(view, id);
    return it && !it.hidden ? '<span>' + esc(it.app + ': ' + it.title) + '</span>' : '';
  }).join('');
  return '<div class="mini-pane">' + (chips ? '<div class="chips">' + chips + '</div>' : '<span class="empty-note">Empty pane</span>') + '</div>';
}

function thumbFor(id) {
  const s = (flex) => '<span style="flex: ' + flex + ' 1 0px"></span>';
  switch (id) {
    case 'single': return '<span class="thumb" aria-hidden="true">' + s(1) + '</span>';
    case 'side': return '<span class="thumb" aria-hidden="true">' + s(1) + s(1) + '</span>';
    case 'main-side': return '<span class="thumb" aria-hidden="true">' + s(65) + s(35) + '</span>';
    case 'three': return '<span class="thumb" aria-hidden="true">' + s(40) + s(30) + s(30) + '</span>';
    case 'top-bottom': return '<span class="thumb" aria-hidden="true" style="flex-direction: column">' + s(65) + s(35) + '</span>';
    case 'grid': return '<span class="thumb" aria-hidden="true" style="flex-direction: column"><span class="group" style="flex: 1 1 0px; flex-direction: row">' + s(1) + s(1) + '</span><span class="group" style="flex: 1 1 0px; flex-direction: row">' + s(1) + s(1) + '</span></span>';
    default: return '';
  }
}

// smallScreensText says when the small-screen setting applies: while Bench's
// window is narrower than the threshold in Settings, which applies to every
// tab.
function smallScreensText(view) {
  const below = (view.settings || {}).compactBelow;
  return below > 0
    ? 'When Bench is narrower than ' + fmt(below) + ' points, as set in Settings.'
    : 'When Bench is narrow, as set in Settings.';
}

// layoutText says what the draft's layout does with its windows.
function layoutText(d) {
  if (d.preset === 'custom') return 'Custom, from dragging windows. Choose a layout to start again; windows stay in order.';
  if (d.start !== 'windows') return 'Windows stay in their panes, in order. Drag sub-tabs later to fine-tune.';
  const n = d.win.apps;
  if (!n) return 'Tick windows, and Bench suggests a layout with a pane for each app.';
  const suggested = PRESETS.find((p) => p.id === suggestFor(n));
  return 'Bench suggests ' + suggested.label + ' for ' + n + (n === 1 ? ' app' : ' apps')
    + '. Apps after the last pane go in it too.';
}

// colourText names the draft's colour, and says where it shows, beside the
// swatches, so that the choice is in words as well as in colour. It's
// short enough to fit beside them in Tab properties as it opens.
function colourText(d) {
  const c = TAB_COLOURS.find((t) => t.id === d.colour);
  return c
    ? c.label + ': under the tab, along the top of its panes, and in lists.'
    : 'None. A colour shows under the tab, along the top of its panes, and in lists.';
}

// colourHTML returns the draft's choice of colour: a radio group of
// swatches, None first, each named for a screen reader and in its
// tooltip. The chosen one has a ring, and its name shows beside them.
function colourHTML(d) {
  const swatches = [{ id: '', label: 'None' }, ...TAB_COLOURS].map((c) =>
    '<button type="button" class="swatch" data-action="draft-colour" data-colour="' + c.id + '" data-key="colour-' + (c.id || 'none') + '"'
    + radioState(d.colour === c.id) + ' aria-label="' + esc(c.label) + '" title="' + esc(c.label) + '"></button>').join('');
  return '<div class="editor-row colour-row"><h3 id="colour-label">Colour</h3>'
    + '<div class="swatches" role="radiogroup" aria-labelledby="colour-label" aria-describedby="colour-text">' + swatches + '</div>'
    + '<p id="colour-text">' + esc(colourText(d)) + '</p></div>';
}

// startHTML returns the choice of what a new tab starts with.
function startHTML(d) {
  if (d.index >= 0) return '';
  return '<div class="editor-start"><span class="field-label" id="start-label">Start with</span>'
    + '<div class="seg" role="radiogroup" aria-labelledby="start-label">' + START_WITH.map((s) =>
      '<button type="button" data-action="draft-start" data-start="' + s.id + '" data-key="start-' + s.id + '"' + radioState(d.start === s.id) + '>'
      + esc(s.label) + '</button>').join('') + '</div></div>';
}

// renderEditor returns Tab properties' HTML.
export function renderEditor(view, ui) {
  const d = ui.editor;
  if (!d) return '';
  const windows = d.index < 0 && d.start === 'windows' && Boolean(d.win);
  const presets = PRESETS.map((p) =>
    '<button type="button" class="preset" data-action="draft-preset" data-preset="' + p.id + '" data-key="preset-' + p.id + '"' + radioState(d.preset === p.id) + '>'
    + thumbFor(p.id) + '<span>' + esc(p.label) + '</span></button>').join('');
  const compactSeg = SMALL_SCREENS.map((c) =>
    '<button type="button" data-action="draft-small" data-small="' + c.id + '" data-key="small-' + c.id + '"' + radioState(d.smallScreens === c.id) + '>'
    + esc(c.label) + '</button>').join('');

  const canDelete = d.index >= 0 && view.tabs.length > 1;
  const note = unsavedNote(view);
  // The tab's place gives it its shortcut, so the places name theirs.
  const place = placeOf(view, d);
  const shortcut = shortcutText(view, d);
  const places = Array.from({ length: placeCount(view, d) }, (_, i) =>
    '<option value="' + (i + 1) + '"' + (i + 1 === place ? ' selected' : '') + '>' + esc(placeText(view, i + 1)) + '</option>').join('');

  // The note under the name is always there, empty unless the name will
  // change, so that screen readers hear it change. The name and the buttons
  // stay in view, and the rest scrolls if the window is short.
  return '<div class="dialog editor-sheet" role="dialog" aria-modal="true" aria-labelledby="editor-title">'
    + '<div class="editor-head dialog-handle">'
    + '<div class="editor-title-row"><h2 id="editor-title">' + (d.index < 0 ? 'New tab' : 'Tab properties') + '</h2>' + startHTML(d) + '</div>'
    + '<div class="editor-fields"><div class="name-field">'
    + '<label class="field-label" for="tab-name">Name</label>'
    + '<input class="text-input" id="tab-name" data-key="tab-name" type="text" autocomplete="off" aria-describedby="tab-name-note" value="' + esc(d.name) + '">'
    + '<p class="field-note" id="tab-name-note" aria-live="polite">' + esc(nameNote(view, d)) + '</p></div>'
    + '<div class="place-field"><label class="field-label" for="tab-place">Position</label>'
    + '<select class="select-input" id="tab-place" data-key="tab-place" aria-describedby="tab-place-note">' + places + '</select>'
    + '<p class="field-note" id="tab-place-note" aria-live="polite">' + esc(placeNote(view, d)) + '</p></div></div></div>'
    + '<div class="dialog-body" data-scroll="editor-body">'
    + colourHTML(d)
    + screenHTML(view, d)
    + (windows ? renderWindowsChoice(view, d) : '')
    + '<div class="editor-row"><h3>Layout</h3><p id="layout-text"' + (windows ? ' aria-live="polite"' : '') + '>' + esc(layoutText(d)) + '</p></div>'
    + '<div class="presets" role="radiogroup" aria-label="Layout presets">' + presets + '</div>'
    + '<div class="preview-wrap"><div class="mini" role="group" aria-label="Preview of the layout">' + renderMini(view, d.preview) + '</div></div>'
    + '<div class="editor-row"><h3 id="small-screens-label">On small screens</h3>'
    + '<div class="seg" role="radiogroup" aria-labelledby="small-screens-label" aria-describedby="small-screens-text">' + compactSeg + '</div>'
    + '<p id="small-screens-text">' + esc(smallScreensText(view)) + '</p></div>'
    + (shortcut ? '<div class="editor-row"><h3>Shortcut</h3><p id="tab-shortcut-text">' + esc(shortcut) + '</p></div>' : '')
    + '</div>'
    + '<div class="editor-foot">'
    + (canDelete ? '<button type="button" class="btn danger" data-action="delete-tab" data-key="delete-tab">Delete tab</button>' : '')
    + (d.index >= 0 ? '<button type="button" class="btn" data-action="reset-layout" data-key="reset-layout">Reset layout</button>' : '')
    + '<div class="spacer"><button type="button" class="btn" data-action="close" data-key="editor-cancel">Cancel</button>'
    + '<button type="button" class="btn primary" data-action="save-tab" data-key="editor-save"'
    + (canSave(view, d) ? '' : ' disabled') + '>' + esc(saveLabel(d)) + '</button></div></div>'
    + note
    + GRIP
    + '</div>';
}
