'use strict';

// Shared set-up for the frontend tests: one browser and one static server
// per process; openBench, which loads the UI against a FakeGo; and openPage,
// which loads one of the frontend's static pages.

const { execSync } = require('node:child_process');
const path = require('node:path');
const { after } = require('node:test');
const { FakeGo } = require('./fakego.js');
const { defaultWorld } = require('./fixture.js');
const { serve } = require('./server.js');

const REPO = path.resolve(__dirname, '..', '..', '..');
const FRONTEND = path.join(REPO, 'frontend');
const DOCS = path.join(REPO, 'docs');
const SCREENSHOTS = path.join(__dirname, '..', 'screenshots');

// loadPlaywright finds the globally installed playwright package, with or
// without NODE_PATH set.
function loadPlaywright() {
  try {
    return require('playwright');
  } catch {
    const root = execSync('npm root -g', { encoding: 'utf8' }).trim();
    return require(path.join(root, 'playwright'));
  }
}

let browserPromise = null;
let barsPromise = null;
let serverPromise = null;

function browser() {
  if (!browserPromise) browserPromise = loadPlaywright().chromium.launch();
  return browserPromise;
}

// barsBrowser is a browser that draws scroll bars, which headless Chromium
// otherwise hides, as a Mac set to show them always does.
function barsBrowser() {
  if (!barsPromise) barsPromise = loadPlaywright().chromium.launch({ ignoreDefaultArgs: ['--hide-scrollbars'] });
  return barsPromise;
}

function server() {
  if (!serverPromise) {
    serverPromise = serve([
      { prefix: '/__docs/', dir: DOCS },
      { prefix: '/', dir: FRONTEND },
    ]);
  }
  return serverPromise;
}

after(async () => {
  if (browserPromise) await (await browserPromise).close();
  if (barsPromise) await (await barsPromise).close();
  if (serverPromise) await (await serverPromise).close();
  browserPromise = null;
  barsPromise = null;
  serverPromise = null;
});

// openBench loads the UI with a FakeGo holding world, and waits until the
// panes are drawn at the rectangles for the measured pane area. setup, if
// given, runs with the FakeGo before the page loads, to override methods,
// and init, if given, is a script that the page runs before its own, as
// Playwright's addInitScript takes it. With scrollBars, the browser draws
// scroll bars. windowKey loads the page of a display's window instead of
// the main window's (world.windows). It returns { page, fake, close };
// close fails if the page had errors.
async function openBench({
  world = defaultWorld(), viewport = { width: 1440, height: 900 }, contextOptions = {}, setup = null, init = null,
  scrollBars = false, windowKey = '',
} = {}) {
  const [b, s] = await Promise.all([scrollBars ? barsBrowser() : browser(), server()]);
  const context = await b.newContext({ viewport, ...contextOptions });
  const page = await context.newPage();
  const fake = new FakeGo(world);
  page.on('pageerror', (err) => fake.errors.push(String(err && err.stack ? err.stack : err)));
  page.on('console', (msg) => {
    if (msg.type() === 'error') fake.errors.push(msg.text());
  });
  await fake.attach(page);
  if (setup) setup(fake);
  if (init) await page.addInitScript(init);
  await page.goto(s.url + '/index.html' + (windowKey ? '?window=' + encodeURIComponent(windowKey) : ''));
  await fake.waitForCall(windowKey ? 'ReadyWindow' : 'Ready');
  await fake.waitForCall(windowKey ? 'SetWindowPaneArea' : 'SetPaneArea');
  await page.waitForFunction(() => {
    const v = window.bench && window.bench.store.view;
    return Boolean(v && v.display.area.h > 0 && document.querySelector('.pane'));
  });
  // Closing fails the test if the page had errors.
  const close = async () => {
    await context.close();
    if (fake.errors.length) throw new Error('The page had errors:\n' + fake.errors.join('\n'));
  };
  return { page, fake, context, close };
}

// openTerminalWindow loads the page a popped-out terminal's window loads,
// /index.html?terminal=<id>, with a FakeGo holding world, and waits until
// it shows the terminal or a message: with dropdown, the page the
// drop-down's panel loads, /index.html?dropdown=1&terminal=<id>. setup
// and init work as for openBench. It returns { page, fake, close }; close
// fails if the page had errors.
async function openTerminalWindow({
  id, world = defaultWorld(), viewport = { width: 760, height: 480 }, setup = null, init = null, dropdown = false,
} = {}) {
  const [b, s] = await Promise.all([browser(), server()]);
  const context = await b.newContext({ viewport });
  const page = await context.newPage();
  const fake = new FakeGo(world);
  page.on('pageerror', (err) => fake.errors.push(String(err && err.stack ? err.stack : err)));
  page.on('console', (msg) => {
    if (msg.type() === 'error') fake.errors.push(msg.text());
  });
  await fake.attach(page);
  if (setup) setup(fake);
  if (init) await page.addInitScript(init);
  await page.goto(s.url + '/index.html?' + (dropdown ? 'dropdown=1&' : '') + 'terminal=' + encodeURIComponent(id));
  await page.waitForSelector('.terminal-window .xterm, .terminal-window .empty');
  const close = async () => {
    await context.close();
    if (fake.errors.length) throw new Error('The page had errors:\n' + fake.errors.join('\n'));
  };
  return { page, fake, context, close };
}

// openPrototype loads docs/prototype.html, with its Google Fonts replaced
// by the vendored copies so that it works offline.
async function openPrototype({ viewport = { width: 1440, height: 900 } } = {}) {
  const [b, s] = await Promise.all([browser(), server()]);
  const context = await b.newContext({ viewport });
  const page = await context.newPage();
  await page.route(/fonts\.googleapis\.com/, (route) => route.fulfill({
    status: 200,
    contentType: 'text/css',
    body: '@import url("' + s.url + '/vendor/fonts/fonts.css");',
  }));
  await page.route(/fonts\.gstatic\.com/, (route) => route.abort());
  await page.goto(s.url + '/__docs/prototype.html');
  await page.evaluate(() => document.fonts.ready);
  return { page, context, close: () => context.close() };
}

// openPage loads a static page of the frontend, such as
// /acknowledgements.html, and waits for its fonts. Requests to other origins
// are stopped. It returns { page, url, close }, where url is the page's
// address; close fails if the page had errors, or if a request failed or
// went to another origin.
async function openPage(pathname, { viewport = { width: 1440, height: 900 } } = {}) {
  const [b, s] = await Promise.all([browser(), server()]);
  const context = await b.newContext({ viewport });
  const page = await context.newPage();
  const url = s.url + pathname;
  const { origin } = new URL(url);
  const elsewhere = (address) => new URL(address).origin !== origin;
  const errors = [];
  page.on('pageerror', (err) => errors.push(String(err && err.stack ? err.stack : err)));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text());
  });
  page.on('request', (req) => {
    if (elsewhere(req.url())) errors.push('A request to another origin: ' + req.url());
  });
  page.on('requestfailed', (req) => {
    if (!elsewhere(req.url())) errors.push('A request failed: ' + req.url() + ' (' + req.failure().errorText + ')');
  });
  page.on('response', (res) => {
    if (res.status() >= 400) errors.push('A request failed: ' + res.url() + ' (' + res.status() + ')');
  });
  await context.route((u) => u.origin !== origin, (route) => route.abort());
  await page.goto(url);
  await page.evaluate(() => document.fonts.ready);
  const close = async () => {
    await context.close();
    if (errors.length) throw new Error('The page had errors:\n' + errors.join('\n'));
  };
  return { page, url, close };
}

// openTabProperties opens Tab properties for tab index (the current tab by
// default) as a user does: it right-clicks the tab in the tab strip and
// chooses Tab Properties… in the tab's menu.
async function openTabProperties(page, index = null) {
  const i = index ?? await page.evaluate(() => window.bench.store.view.current);
  await page.click('.tab[data-index="' + i + '"]', { button: 'right' });
  await page.waitForSelector('#tab-menu');
  await page.click('#tab-menu .menu-item:has-text("Tab Properties…")');
  await page.waitForSelector('.editor-sheet');
}

// openSettings opens the Settings dialog with the title bar's gear button,
// and shows section, if given (showSection).
async function openSettings(page, section = '') {
  await page.click('[data-action="open-settings"]');
  await page.waitForSelector('.settings-sheet');
  if (section) await showSection(page, section);
}

// showSection shows a section of the Settings dialog, such as 'keyboard',
// as a user does: from the list of sections down its side, or, in a narrow
// dialog, from the pop-up menu of them beside its title.
async function showSection(page, id) {
  const tab = page.locator('[data-key="settings-section-' + id + '"]');
  if (await tab.isVisible()) await tab.click();
  else await page.selectOption('#settings-section-menu', id);
  await page.waitForSelector('#settings-panel[aria-labelledby="settings-tab-' + id + '"]');
}

// chooseMode chooses a layout (auto, wide, or compact) as a user does: with
// its button in the title bar, or, in a slim title bar, where those buttons
// are one, from the layout button's menu.
async function chooseMode(page, mode) {
  const seg = page.locator('[data-action="mode"][data-mode="' + mode + '"]');
  if (await seg.isVisible()) {
    await seg.click();
    return;
  }
  const label = mode[0].toUpperCase() + mode.slice(1);
  await page.click('[data-action="layout-menu"]');
  await page.waitForSelector('#layout-menu');
  await page.click('#layout-menu [role="menuitemradio"]:has-text("' + label + '")');
}

// settle waits for pending renders, terminal fits, and calls to finish.
async function settle(page, ms = 120) {
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
  await page.waitForTimeout(ms);
}

module.exports = {
  chooseMode, openBench, openPage, openPrototype, openSettings, openTabProperties, openTerminalWindow, settle, SCREENSHOTS, showSection,
};
