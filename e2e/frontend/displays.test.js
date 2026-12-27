'use strict';

// The pages of Bench's windows, one for each display that tabs belong to
// (decision 79): each lists its own tabs, by their places among all of
// them, and says which window the user is in before a call that acts on
// that window's tab.

const assert = require('node:assert/strict');
const test = require('node:test');
const { openBench, settle } = require('./helpers/harness.js');
const { defaultWorld, pane } = require('./helpers/fixture.js');

const MONITOR = 'display-monitor';

// twoWindows is the default world with a tab more, Notes, and the tabs
// named in onMonitor in the monitor's window, which shows the first. The
// user is in the main window.
function twoWindows(...onMonitor) {
  const world = defaultWorld();
  world.tabs.push({ name: 'Notes', preset: 'single', smallScreens: 'tabs', focus: 'p7', root: pane('p7', ['w10']) });
  for (const t of world.tabs) if (onMonitor.includes(t.name)) t.window = MONITOR;
  world.current = world.tabs.findIndex((t) => !t.window);
  world.windows = [{ key: MONITOR, current: world.tabs.findIndex((t) => t.window) }];
  return world;
}

// dragTab drags the tab called name to the fraction fx of the width of the
// tab called to.
async function dragTab(page, name, to, fx) {
  const at = async (n, f) => {
    const b = await page.locator('.tab', { hasText: n }).boundingBox();
    return [b.x + b.width * f, b.y + b.height / 2];
  };
  await page.mouse.move(...await at(name, 0.5));
  await page.mouse.down();
  await page.mouse.move(...await at(to, fx), { steps: 8 });
  await page.mouse.up();
}

const names = (page) => page.$$eval('#titlebar .tab .tab-name', (els) => els.map((el) => el.textContent));

const after = (fake, method) => fake.calls.slice(fake.calls.findIndex((c) => c.method === method)).map((c) => c.method);

test('a tab dragged along a window\'s strip goes to its place among all the tabs', async (t) => {
  // All the tabs: Comms, Code, Research, Notes. The main window's: Comms,
  // Research, Notes.
  const { page, fake, close } = await openBench({ world: twoWindows('Code') });
  t.after(close);
  await settle(page);
  assert.deepEqual(await names(page), ['Comms', 'Research', 'Notes']);
  // Comms to after Research: past Code too.
  await dragTab(page, 'Comms', 'Research', 0.8);
  assert.deepEqual((await fake.waitForCall('MoveTab')).args, [0, 2]);
  await page.waitForFunction(() => [...document.querySelectorAll('#titlebar .tab .tab-name')].map((el) => el.textContent).join() === 'Research,Comms,Notes');
});

test('a tab dragged back along a window\'s strip, or to its end, goes there', async (t) => {
  const { page, fake, close } = await openBench({ world: twoWindows('Code'), setup: (f) => f.on('MoveTab', () => null) });
  t.after(close);
  await settle(page);
  // Notes to before Research, which is third of all the tabs.
  await dragTab(page, 'Notes', 'Research', 0.2);
  assert.deepEqual((await fake.waitForCall('MoveTab')).args, [3, 2]);
  fake.clearCalls();
  await dragTab(page, 'Research', 'Notes', 0.9);
  assert.deepEqual((await fake.waitForCall('MoveTab')).args, [2, 3]);
  // Where it is already, nothing moves.
  fake.clearCalls();
  await dragTab(page, 'Research', 'Notes', 0.2);
  await settle(page);
  assert.equal(fake.callsTo('MoveTab').length, 0);
});

test('a display\'s window\'s page puts its own tabs in order', async (t) => {
  // The monitor's: Research, Notes, third and fourth of all the tabs.
  const { page, fake, close } = await openBench({ world: twoWindows('Research', 'Notes'), windowKey: MONITOR });
  t.after(close);
  await settle(page);
  assert.deepEqual(await names(page), ['Research', 'Notes']);
  await dragTab(page, 'Notes', 'Research', 0.2);
  assert.deepEqual((await fake.waitForCall('MoveTab')).args, [3, 2]);
});

test('a window\'s only tab can\'t be dragged, though other windows have tabs', async (t) => {
  const { page, close } = await openBench({ world: twoWindows('Code', 'Research', 'Notes') });
  t.after(close);
  await settle(page);
  const b = await page.locator('.tab', { hasText: 'Comms' }).boundingBox();
  await page.mouse.move(b.x + 10, b.y + 10);
  await page.mouse.down();
  await page.mouse.move(b.x + 60, b.y + 10, { steps: 5 });
  assert.equal(await page.locator('.drag-ghost').count(), 0);
  await page.mouse.up();
});

test('Jump to… shows a window in another window\'s tab with one call', async (t) => {
  const { page, fake, close } = await openBench({ world: twoWindows('Code') });
  t.after(close);
  await settle(page);
  await page.click('[data-action="open-palette"]');
  await page.fill('#palette-query', 'go test');
  fake.clearCalls();
  await page.keyboard.press('Enter');
  assert.deepEqual((await fake.waitForCall('ShowInTab')).args, [1, 'w6']);
  await settle(page);
  assert.equal(fake.callsTo('SwitchTab').length + fake.callsTo('ShowItem').length, 0);
});

test('Files dropped on a terminal are typed once, by one of the windows that show it', async (t) => {
  // The terminal w5 is in the main window's Comms, and in both displays'
  // tabs. The user is in a window that shows no terminal.
  const typed = async (key) => {
    const world = defaultWorld({ current: 0 });
    world.tabs[0].root = pane('p1', ['w5']);
    world.tabs[1].root = pane('p3', ['w5']);
    world.tabs[2].root = pane('p5', ['w5']);
    world.tabs[0].focus = 'p1';
    world.tabs[1].focus = 'p3';
    world.tabs[2].focus = 'p5';
    world.tabs.push({ name: 'Notes', preset: 'single', smallScreens: 'tabs', focus: 'p7', root: pane('p7', ['w10']), window: 'display-c' });
    world.tabs[1].window = 'display-a';
    world.tabs[2].window = 'display-b';
    world.windows = [{ key: 'display-a', current: 1 }, { key: 'display-b', current: 2 }, { key: 'display-c', current: 3 }];
    world.active = 'display-c';
    const { page, fake, close } = await openBench({ world, windowKey: key });
    await settle(page);
    fake.clearCalls();
    await fake.emit('bench:command', { name: 'paste-terminal', itemId: 'w5', text: '/tmp/a' });
    await settle(page);
    const n = fake.callsTo('TermInput').length;
    await close();
    return n;
  };
  const counts = [];
  for (const key of ['', 'display-a', 'display-b', 'display-c']) counts.push(await typed(key));
  assert.deepEqual(counts, [1, 0, 0, 0]);
});

test('calls wait for the window to be the one that the user is in', async (t) => {
  const world = twoWindows('Code');
  world.active = MONITOR;
  let answer = null;
  const { page, fake, close } = await openBench({
    world, setup: (f) => f.on('UseWindow', () => new Promise((r) => { answer = r; })),
  });
  t.after(close);
  await settle(page);
  fake.clearCalls();
  const both = page.evaluate(async () => {
    const { call } = await import('./js/bridge.js');
    await Promise.all([call('AddOptions', 'p1'), call('Rearrange')]);
  });
  await fake.waitForCall('UseWindow');
  await settle(page);
  // Neither has gone, as Go would act on the monitor's tab.
  assert.deepEqual(fake.calls.map((c) => c.method).filter((m) => ['AddOptions', 'Rearrange'].includes(m)), []);
  assert.equal(fake.callsTo('UseWindow').length, 1);
  answer(null);
  await both;
  assert.deepEqual(after(fake, 'UseWindow').filter((m) => ['UseWindow', 'AddOptions', 'Rearrange'].includes(m)), ['UseWindow', 'AddOptions', 'Rearrange']);
});

test('the window follows the user as they go to another of Bench\'s windows', async (t) => {
  const { page, fake, close } = await openBench({ world: twoWindows('Code') });
  t.after(close);
  await settle(page);
  fake.clearCalls();
  // The user goes to the monitor's window, with no new View.
  await fake.emit('bench:active', MONITOR);
  await page.evaluate(async () => (await import('./js/bridge.js')).call('Rearrange'));
  assert.deepEqual(fake.calls.map((c) => c.method).filter((m) => ['UseWindow', 'Rearrange'].includes(m)), ['UseWindow', 'Rearrange']);
});

test('a switch shown at once in a display\'s window settles on that window\'s tab', async (t) => {
  const { page, fake, close } = await openBench({
    world: twoWindows('Research', 'Notes'), windowKey: MONITOR, setup: (f) => f.on('SwitchTab', () => null),
  });
  t.after(close);
  await settle(page);
  await page.locator('.tab', { hasText: 'Notes' }).click();
  await fake.waitForCall('SwitchTab');
  const switching = () => page.evaluate(() => Boolean(window.bench.store.ui.switching));
  assert.equal(await switching(), true);
  // The main window's tab is Comms still. The monitor's is Notes now.
  fake.world.windows[0].current = 3;
  await fake.emitState();
  assert.equal(await switching(), false);
});

test('a terminal in another window\'s tab alone isn\'t kept by this one', async (t) => {
  const world = defaultWorld();
  const { page, fake, close } = await openBench({ world });
  t.after(close);
  await page.waitForSelector('.xterm');
  await settle(page);
  fake.clearCalls();
  // Its tab, Code, moves to the monitor.
  world.tabs[1].window = MONITOR;
  world.windows = [{ key: MONITOR, current: 1 }];
  world.current = 0;
  await fake.emitState();
  assert.equal((await fake.waitForCall('TermDetach')).args[0], 'w5');
});

test('the welcome guide opens in the main window alone', async (t) => {
  const world = twoWindows('Code');
  world.firstRun = true;
  const { page, close } = await openBench({ world, windowKey: MONITOR });
  t.after(close);
  await settle(page);
  assert.equal(await page.evaluate(() => window.bench.store.ui.overlay || ''), '');
});
