'use strict';

// Tabs that belong to a display (decision 79), with the real engine. The
// browser preview pretends to be a laptop with a monitor: the demo bar's
// Simulate ▸ Unplug monitor and Plug in monitor give it two displays.
// Bench's main window stays on the laptop once the user undoes the move
// back to the monitor (decision 70). A tab moved to the monitor then shows
// in Bench's window there, whose page the demo bar opens in a browser tab
// of its own; while the monitor is unplugged, the tab is in the main
// window, and it goes back when the monitor does.

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const {
  TIMEOUT, openPage, setScreen, startPreview, tabIndex, view, waitForToast, waitUntil, waitView,
} = require('./helpers/preview.js');

const MONITOR = 'display-monitor';

// monitorButton presses the demo bar's Simulate ▸ Unplug monitor, or Plug
// in monitor, whichever it shows, and checks which.
async function monitorButton(page, label) {
  await page.click('#demo-simulate');
  assert.equal(await page.textContent('#demo-monitor'), label);
  await page.click('#demo-monitor');
}

// twoDisplays gives the preview a laptop and a monitor, with Bench's main
// window on the laptop, by the user's choice.
async function twoDisplays(page) {
  await setScreen(page, 'monitor');
  await monitorButton(page, 'Unplug monitor');
  await waitView(page, (x) => x.demo.unplugged);
  await monitorButton(page, 'Plug in monitor');
  await waitForToast(page, 'Back on Monitor.');
  await page.click('#toast [data-action="toast-run"]');
  await waitForToast(page, 'Back on Laptop.');
  return waitView(page, (x) => x.demo.screen === 'laptop' && (x.screens || []).length === 2);
}

// stripNames returns the names of the tabs that a page's tab strip lists.
const stripNames = (page) => page.$$eval('#titlebar .tab .tab-name', (els) => els.map((el) => el.textContent));

// openWindowPage opens a display's window's page, as the demo bar's link
// does, and waits for it to draw its tab.
async function openWindowPage(preview, key) {
  const opened = await openPage(preview, { path: '/?window=' + encodeURIComponent(key) });
  await opened.page.waitForFunction(() => {
    const v = window.bench && window.bench.store.view;
    return Boolean(v && v.display && v.display.area.h > 0 && document.querySelector('.pane'));
  }, null, { timeout: TIMEOUT });
  return opened;
}

test('A tab on another display shows in Bench\'s window there, and joins the main window while the display is away', async (t) => {
  const preview = await startPreview({ t });
  const { page, close } = await openPage(preview);
  let v = await twoDisplays(page);
  assert.deepEqual(v.screens.map((s) => [s.name, Boolean(s.main)]), [['Laptop', true], ['Monitor', false]]);
  assert.equal(v.windows, undefined);

  // A new tab's Display field puts it on the monitor.
  await page.click('[data-action="new-tab"]');
  await page.waitForSelector('.editor-sheet #tab-screen');
  assert.equal(await page.inputValue('#tab-screen'), 'Laptop');
  await page.fill('#tab-name', 'Docs');
  await page.selectOption('#tab-screen', 'Monitor');
  assert.match(await page.textContent('#tab-screen-text'), /Bench's window on Monitor/);
  await page.click('[data-key="editor-save"]');
  v = await waitView(page, (x, key) => (x.windows || []).some((w) => w.key === key), MONITOR);
  const docs = v.tabs[tabIndex(v, 'Docs')];
  assert.equal(docs.window, MONITOR);
  assert.equal(docs.screen, 'Monitor');
  assert.equal(v.active, MONITOR);
  // The main window lists its own tabs, and the demo bar opens the
  // monitor's window.
  assert.deepEqual(await stripNames(page), ['Comms', 'Code', 'Research']);
  await page.waitForSelector('[data-key="demo-window-' + MONITOR + '"]');
  await waitUntil(() => /^screen = "Monitor"$/m.test(fs.readFileSync(path.join(preview.home, 'config.toml'), 'utf8')),
    'config.toml to give Docs its display');

  // The monitor's window draws Docs, with no traffic lights, at the
  // monitor's size.
  const monitor = await openWindowPage(preview, MONITOR);
  assert.deepEqual(await stripNames(monitor.page), ['Docs']);
  assert.equal(await monitor.page.evaluate(() => document.body.classList.contains('display-window')), true);
  assert.equal(await monitor.page.locator('.traffic').count(), 0);
  assert.equal(await monitor.page.getAttribute('#app-window', 'data-screen'), 'monitor');
  const mv = await view(monitor.page);
  assert.equal(mv.current, tabIndex(mv, 'Docs'));

  // A click in the main window makes it the one the user is in.
  await page.click('#statusbar');
  await waitView(page, (x) => !x.active);

  // Unplugged, the monitor's tab joins the main window, which says so.
  await monitorButton(page, 'Unplug monitor');
  await waitForToast(page, 'Monitor isn\'t connected, so Docs is in Bench\'s main window until it\'s back.');
  v = await waitView(page, (x) => !x.windows);
  assert.deepEqual(await stripNames(page), ['Comms', 'Code', 'Research', 'Docs']);
  assert.equal(v.tabs[tabIndex(v, 'Docs')].screenAway, true);

  // Plugged in again, it goes back.
  await monitorButton(page, 'Plug in monitor');
  await waitForToast(page, 'Docs is back on Monitor.');
  await waitView(page, (x, key) => (x.windows || []).some((w) => w.key === key), MONITOR);
  assert.deepEqual(await stripNames(page), ['Comms', 'Code', 'Research']);
  await monitor.page.waitForFunction(() => [...document.querySelectorAll('#titlebar .tab .tab-name')].map((el) => el.textContent).join() === 'Docs');
  await monitor.close();
  await close();
});

test('Move to Display moves a tab, and the main window keeps a tab of its own', async (t) => {
  const preview = await startPreview({ t });
  const { page, close } = await openPage(preview);
  let v = await twoDisplays(page);
  assert.deepEqual(await stripNames(page), ['Comms', 'Code', 'Research']);

  // moveTab moves a tab to a display with its menu's Move to Display, in
  // a page, and checks that the display it's on is off.
  const moveTab = async (p, name, to, on) => {
    const i = tabIndex(await view(p), name);
    await p.click('#titlebar .tab[data-index="' + i + '"]', { button: 'right' });
    await p.click('#tab-menu [data-action="menu-sub"]:has-text("Move to Display")');
    assert.equal(await p.locator('#menu-sub .menu-item:has(.menu-label:text-is("' + on + '"))').isDisabled(), true);
    await p.locator('#menu-sub .menu-item:has(.menu-label:text-is("' + to + '"))').click();
  };

  // Its submenu opens with the pointer over it too, without a click.
  await page.click('#titlebar .tab[data-index="' + tabIndex(v, 'Research') + '"]', { button: 'right' });
  await page.hover('#tab-menu [data-action="menu-sub"]:has-text("Move to Display")');
  await page.waitForSelector('#menu-sub .menu-item:has(.menu-label:text-is("Monitor"))');
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  await page.waitForSelector('#tab-menu', { state: 'detached' });

  await moveTab(page, 'Research', 'Monitor', 'Laptop (Main Window)');
  await waitForToast(page, 'Moved Research to Monitor.');
  await moveTab(page, 'Code', 'Monitor', 'Laptop (Main Window)');
  await waitForToast(page, 'Moved Code to Monitor.');
  v = await waitView(page, (x, key) => (x.windows || []).some((w) => w.key === key) && x.tabs[1].window && x.tabs[2].window, MONITOR);
  assert.deepEqual(await stripNames(page), ['Comms']);
  // The main window's last tab can't go.
  await moveTab(page, 'Comms', 'Monitor', 'Laptop (Main Window)');
  await waitForToast(page, 'Bench\'s main window needs a tab of its own. Move another tab to its display first.');

  // From the main window, Jump to… shows a window of the monitor's tabs
  // there, and the user stays in that window.
  await page.click('#statusbar');
  v = await waitView(page, (x) => !x.active);
  const research = tabIndex(v, 'Research');
  const [target] = Object.values(v.items).filter((it) => it.tab === research && it.kind === 'app');
  await page.click('[data-action="open-palette"]');
  await page.fill('#palette-query', target.title);
  await page.click('.palette-item[data-item="' + target.id + '"]');
  await waitView(page, (x, [key, id]) => x.active === key
    && x.windows.some((w) => w.key === key && w.display.panes.some((p) => p.active === id)), [MONITOR, target.id]);

  // From the monitor's window, the tab it shows comes back to the main
  // window's display, and the user with it: the window that they're in
  // shows the toast.
  const monitor = await openWindowPage(preview, MONITOR);
  assert.deepEqual(await stripNames(monitor.page), ['Code', 'Research']);
  await moveTab(monitor.page, 'Research', 'Laptop (Main Window)', 'Monitor');
  await Promise.any([page, monitor.page].map((p) => waitForToast(p, 'Moved Research to Laptop.')));
  v = await waitView(page, (x) => !x.tabs[2].window && !x.active);
  assert.equal(v.tabs[2].screen, undefined);
  assert.equal(v.tabs[v.current].name, 'Research');
  assert.deepEqual(await stripNames(page), ['Comms', 'Research']);
  await monitor.page.waitForFunction(() => [...document.querySelectorAll('#titlebar .tab .tab-name')].map((el) => el.textContent).join() === 'Code');
  await monitor.close();
  await close();
});
