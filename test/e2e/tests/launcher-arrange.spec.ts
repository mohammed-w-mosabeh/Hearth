// Arranging the Launcher (docs/specs/plus.md C8, R3): 200 services open fast
// and move with the mouse and with the keyboard alone, in both directions of
// writing; Cancel and undo bring back the exact layout; an exported page needs
// no Hearth and holds no key; a hostile SVG loads nothing.
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const HOSTILE = '<img src=x onerror="window.__xss=1">';

interface Place { id: number; group: string; size: string; favourite: boolean; hidden: boolean }
interface State { services: (Place & { name: string; position: number; opens: number })[]; layout: { pages: string[]; groups: object[] }; background: string }

async function call(page: Page, method: string, path: string, data?: unknown): Promise<unknown> {
  for (let i = 0; ; i++) {
    const r = await page.request.fetch(`${origin}/api/v1/${path}`, { method, headers: { Authorization: `Bearer ${key}`, Origin: origin, 'Content-Type': 'application/json' }, ...(data === undefined ? {} : { data }) });
    if (r.status() === 429 && i < 100) {
      await new Promise((ok) => setTimeout(ok, 200)); // SECURITY S5's rate limit
      continue;
    }
    const text = await r.text();
    expect(r.ok(), `${method} ${path}: ${r.status()} ${text}`).toBe(true);
    return text ? JSON.parse(text) : null;
  }
}
const state = async (page: Page): Promise<State> => (await call(page, 'GET', 'launcher')) as State;
/** All that a layout is, in order. */
const exact = async (page: Page): Promise<string> => {
  const s = await state(page);
  return JSON.stringify([s.layout, [...s.services].sort((a, b) => a.position - b.position || a.id - b.id).map(({ id, group, size, favourite, hidden }) => ({ id, group, size, favourite, hidden }))]);
};
const blank = { description: '', icon: '', group: '', container: '', health_check: false, check_port: 0, more_urls: [], alias: '', tags: [], same_tab: false, pin: 0, parent_id: 0, paused: false, alert: false, check_path: '', check_method: '', check_codes: '', check_timeout: 0, login_down: false, cert_sha: '' };
const add = async (page: Page, part: object): Promise<number> => ((await call(page, 'POST', 'launcher/services', { ...blank, ...part })) as { id: number }).id;

async function clear(page: Page): Promise<void> {
  for (const s of (await state(page)).services) await call(page, 'DELETE', `launcher/services/${s.id}`);
  await call(page, 'PUT', 'launcher/layout', { pages: [], groups: [], services: [] });
  await call(page, 'DELETE', 'launcher/background');
  await call(page, 'PUT', 'settings/launcher', {});
}
async function start(page: Page, hash: string, lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/${hash}`);
  await page.reload();
}
const group = (page: Page, name: string) => page.locator('section', { has: page.locator(`input[data-group="${name}"]`) }).last();
const names = (page: Page, name: string) => group(page, name).locator('li strong');

test.beforeEach(async ({ page }) => clear(page));
test.afterAll(async ({ browser }) => {
  const page = await browser.newPage();
  await clear(page);
  await page.close();
});

test('200 services open in under 300 ms and can be arranged', async ({ page }) => {
  test.setTimeout(120_000);
  for (let i = 0; i < 200; i++) await add(page, { name: `App ${String(i).padStart(3, '0')}`, url: `http://10.9.${i % 4}.1:${8000 + i}/`, group: `Group ${i % 10}` });
  await start(page, '#/processes');
  await expect(page.getByRole('navigation').first()).toBeVisible();
  const times: number[] = [];
  for (let i = 0; i < 3; i++) {
    times.push(await page.evaluate(async () => {
      const from = performance.now();
      location.hash = '#/launcher';
      while (document.querySelectorAll('[data-service]').length < 200) await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
      const took = performance.now() - from;
      location.hash = '#/processes';
      while (document.querySelector('[data-service]')) await new Promise(requestAnimationFrame);
      return took;
    }));
  }
  console.log(`200 services: ${times.map((t) => Math.round(t)).join(', ')} ms`);
  expect([...times].sort((a, b) => a - b)[1]).toBeLessThan(300);

  await page.evaluate(() => (location.hash = '#/launcher'));
  await page.getByRole('button', { name: 'Arrange' }).click();
  const move = page.getByRole('button', { name: 'Move App 000' });
  await move.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Enter');
  await expect(names(page, 'Group 1').nth(1)).toHaveText('App 000');
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('button', { name: 'Arrange' })).toBeVisible();
  expect((await state(page)).services.find((s) => s.name === 'App 000')?.group).toBe('Group 1');
});

for (const lang of ['en', 'ar']) {
  test(`the keyboard alone arranges, and Cancel and undo are exact (${lang})`, async ({ page }) => {
    for (const [n, g] of [['A1', 'One'], ['A2', 'One'], ['A3', 'One'], ['B1', 'Two']]) await add(page, { name: n, url: `http://10.9.0.1/${n}`, group: g });
    await call(page, 'PUT', 'launcher/layout', { pages: ['P', 'Q'], groups: [{ name: 'One', page: '', parent: '', colour: 'blue', collapsed: false }, { name: 'Two', page: 'Q', parent: '', colour: '', collapsed: false }], services: [] });
    const before = await exact(page);
    await start(page, '#/launcher', lang);
    const words = lang === 'en' ? { arrange: 'Arrange', cancel: 'Cancel', done: 'Done', undo: 'Undo', move: 'Move A1' } : { arrange: 'ترتيب', cancel: 'إلغاء', done: 'تم', undo: 'تراجع', move: 'نقل \u2068A1\u2069' };
    const forward = lang === 'en' ? 'ArrowRight' : 'ArrowLeft';
    const press = async (name: string): Promise<void> => {
      await page.getByRole('button', { name, exact: true }).focus();
      await page.keyboard.press('Enter');
    };
    await press(words.arrange);
    await expect(page.locator('#arrange-hint')).toBeVisible();

    // Forward past one, then the same way back with Esc.
    await press(words.move);
    await page.keyboard.press(forward);
    await expect(names(page, 'One')).toHaveText(['A2', 'A1', 'A3']);
    await expect(page.getByRole('button', { name: words.move })).toBeFocused();
    await expect(page.locator('[aria-live="assertive"]').last()).toContainText('A1');
    await page.keyboard.press('Escape');
    await expect(names(page, 'One')).toHaveText(['A1', 'A2', 'A3']);
    await expect(page.getByRole('button', { name: words.undo, exact: true })).toBeDisabled();

    // Down to the next group, which is on the other page; one undo takes all of it back.
    await press(words.move);
    await page.keyboard.press(forward);
    await page.keyboard.press('ArrowDown');
    await expect(names(page, 'Two')).toHaveText(['A1', 'B1']);
    await page.keyboard.press('Enter');
    await press(words.undo);
    await expect(page.getByRole('button', { name: words.undo, exact: true })).toBeDisabled();
    await press(words.move.replace('A1', 'A2')); // still there, on the page it was
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('Enter');
    await press(words.cancel);
    await expect(page.getByRole('button', { name: words.arrange, exact: true })).toBeVisible();
    expect(await exact(page)).toBe(before);

    // Done saves, and its undo brings back the exact layout.
    await press(words.arrange);
    await press(words.move);
    await page.keyboard.press(forward);
    await page.keyboard.press('Enter');
    await press(words.done);
    await expect.poll(() => exact(page)).not.toBe(before);
    await page.locator('[data-toaster], [role="status"]').getByRole('button').first().click();
    await expect.poll(() => exact(page)).toBe(before);
  });

  test(`the mouse arranges (${lang})`, async ({ page }) => {
    for (const [n, g] of [['A1', 'One'], ['A2', 'One'], ['A3', 'One'], ['B1', 'Two']]) await add(page, { name: n, url: `http://10.9.0.1/${n}`, group: g });
    await start(page, '#/launcher', lang);
    await page.getByRole('button', { name: lang === 'en' ? 'Arrange' : 'ترتيب', exact: true }).click();
    const row = (n: string) => page.locator('li', { has: page.locator('strong', { hasText: n }) });
    const box = (await row('A3').boundingBox()) as { width: number; height: number };
    // The later half of a tile: right in English, left in Arabic.
    await row('A1').dragTo(row('A3'), { targetPosition: { x: lang === 'en' ? box.width - 4 : 4, y: box.height / 2 } });
    await expect(names(page, 'One')).toHaveText(['A2', 'A3', 'A1']);
    await row('A1').dragTo(row('B1'), { targetPosition: { x: lang === 'en' ? 4 : box.width - 4, y: box.height / 2 } });
    await expect(names(page, 'Two')).toHaveText(['A1', 'B1']);
    await group(page, 'Two').locator('.grip').first().dragTo(group(page, 'One').locator('.head'));
    await expect(page.locator('input[data-group]').first()).toHaveValue('Two');
    // To another page, by its tab.
    await page.getByRole('button', { name: lang === 'en' ? 'Add page' : 'إضافة صفحة' }).click();
    await page.locator('#arrange-page').fill('Media');
    await page.keyboard.press('Tab');
    await page.locator('[role="group"] button').first().click();
    await row('A2').dragTo(page.getByRole('button', { name: 'Media', exact: true }));
    await expect(names(page, 'Media')).toHaveText(['A2']);
    await page.getByRole('button', { name: lang === 'en' ? 'Done' : 'تم', exact: true }).click();
    await page.getByRole('link', { name: 'Media', exact: true }).click();
    await expect(page.locator('[data-service]')).toHaveCount(1);
  });
}

test('favourites are on Home, and hidden services only in the search', async ({ page }) => {
  await add(page, { name: 'Seen', url: 'http://10.9.0.1/a' });
  await add(page, { name: 'Loved', url: 'http://10.9.0.1/b' });
  await add(page, { name: 'Quiet', url: 'http://10.9.0.1/c' });
  await start(page, '#/launcher');
  await page.getByRole('button', { name: 'Actions for Loved' }).click();
  await page.getByRole('button', { name: 'Add to favourites' }).click();
  await page.getByRole('button', { name: 'Actions for Quiet' }).click();
  await page.getByRole('button', { name: 'Hide from the page' }).click();
  await expect(page.locator('[data-service]')).toHaveCount(2);
  await page.getByRole('searchbox').fill('quiet');
  await expect(page.locator('[data-service]')).toHaveCount(1);
  await page.goto(`${origin}/#/`);
  await expect(page.getByRole('heading', { name: 'Your favourites' })).toBeVisible();
  await expect(page.locator('section[aria-labelledby="home-services"] li')).toHaveText(/Loved/);
});

test('a hostile SVG icon runs and loads nothing', async ({ page }) => {
  let hits = 0;
  const s = createServer((_, r) => (hits++, r.end()));
  await new Promise<void>((ok) => s.listen(0, '127.0.0.1', ok));
  const at = `http://127.0.0.1:${(s.address() as AddressInfo).port}`;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" onload="window.__xss=1"><script>window.__xss=1;fetch("${at}/s")</script><style>@import url(${at}/c);*{fill:url(${at}/f)}</style><image href="${at}/i"/><use xlink:href="${at}/u#a"/><foreignObject><img src="${at}/o"/></foreignObject><rect width="9" height="9" fill="url(${at}/g)"/></svg>`;
  const up = (await call(page, 'POST', 'launcher/icons', Buffer.from(svg))) as { icon: string; data: string };
  expect(Buffer.from(up.data.split(',')[1] as string, 'base64').toString()).not.toContain(at);
  await add(page, { name: 'Icon', url: 'http://10.9.0.1/', icon: up.icon });
  await start(page, '#/launcher');
  await expect(page.locator('[data-service] img')).toBeVisible();
  await page.waitForTimeout(500);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
  expect(hits).toBe(0);
  s.close();
});

test('everything shows with the network off', async ({ page, context }) => {
  // Only Hearth itself can be reached; whatever else the page asks for is noted.
  const outside: string[] = [];
  await context.route((u) => u.origin !== origin && !['data:', 'blob:'].includes(u.protocol), (r) => (outside.push(r.request().url()), r.abort('internetdisconnected')));
  const up = (await call(page, 'POST', 'launcher/icons', Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><rect width="9" height="9"/></svg>'))) as { icon: string };
  await add(page, { name: 'Uploaded', url: 'http://10.9.0.1/', icon: up.icon, group: 'G' });
  await add(page, { name: 'Built in', url: 'http://10.9.0.2/', icon: 'builtin:book', group: 'G' });
  await add(page, { name: 'Letter', url: 'http://10.9.0.3/', group: 'G' });
  await start(page, '#/launcher');
  await expect(page.locator('[data-service]')).toHaveCount(3);
  expect(await page.locator('[data-service] img').evaluateAll((l) => l.every((i) => (i as HTMLImageElement).naturalWidth > 0))).toBe(true);
  await expect(page.locator('h1')).toBeVisible();
  expect(await page.evaluate(async () => (await document.fonts.ready, [...document.fonts].filter((f) => f.status === 'error').length))).toBe(0);
  await page.getByRole('button', { name: 'Arrange' }).click();
  await expect(names(page, 'G')).toHaveCount(3);
  expect(outside).toEqual([]);
});

test('look: sizes, columns, background, cards and the demo view', async ({ page }) => {
  for (let i = 1; i <= 6; i++) await add(page, { name: `Private ${i}`, url: `http://10.9.0.1/${i}`, group: 'Secret group' });
  await start(page, '#/launcher');
  await page.getByRole('button', { name: 'Look', exact: true }).click();
  await page.getByLabel('Tile size').selectOption('compact');
  await page.getByLabel('Columns').selectOption('2');
  await page.getByLabel('Clock').check();
  await page.getByLabel('A note').fill(`milk\n${HOSTILE}`);
  const png = await page.evaluate(() => {
    const c = document.createElement('canvas');
    [c.width, c.height] = [2400, 1600];
    const g = c.getContext('2d') as CanvasRenderingContext2D;
    for (let i = 0; i < 24; i++) {
      g.fillStyle = `hsl(${i * 15} 100% ${i % 2 ? 90 : 40}%)`;
      g.fillRect(i * 100, 0, 100, 1600);
    }
    return c.toDataURL('image/png').split(',')[1] as string;
  });
  await page.getByLabel('Choose a picture').setInputFiles({ name: 'x.png', mimeType: 'image/png', buffer: Buffer.from(png, 'base64') });
  await page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.locator('.back img')).toBeVisible();
  expect(Number(await page.locator('[data-dim]').getAttribute('data-dim'))).toBeGreaterThan(0.7);
  expect((await state(page)).background).toMatch(/^[0-9a-f]{64}$/);
  await expect(page.locator('.tile.compact')).toHaveCount(6);
  const tops = await page.locator('.tile').evaluateAll((l) => new Set(l.map((x) => Math.round(x.getBoundingClientRect().top))).size);
  expect(tops).toBe(3);
  await expect(page.locator('.note')).toHaveText(`milk\n${HOSTILE}`);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
  expect(await violations(page)).toEqual([]);

  // The search settings and the look share one setting; neither drops the other.
  await page.goto(`${origin}/#/settings`);
  await page.getByLabel('When nothing matches, use').selectOption({ label: 'DuckDuckGo' });
  await page.getByRole('button', { name: 'Save search' }).click();
  await expect(page.getByText('Search settings saved.')).toBeVisible();
  const set = (await call(page, 'GET', 'settings/launcher')) as { search: string; view: { columns: number }; cards: { clock: boolean } };
  expect([set.search.includes('duckduckgo'), set.view.columns, set.cards.clock]).toEqual([true, 2, true]);

  await page.goto(`${origin}/#/launcher`);
  await page.getByRole('button', { name: 'Look', exact: true }).click();
  await page.getByRole('button', { name: 'Demo view' }).click();
  await expect(page.locator('.tile')).toHaveCount(6);
  const seen = await page.locator('main').evaluate((m) => (m as HTMLElement).innerText + [...m.querySelectorAll('*')].flatMap((x) => [...x.attributes].map((a) => a.value)).join(' '));
  expect(seen).not.toMatch(/Private|Secret group|10\.9\.0\.1/);
  expect(await page.locator('.tile a[href]').count()).toBe(0);
  await page.getByRole('button', { name: 'Leave the demo view' }).click();
  await expect(page.locator('.tile').first()).toContainText('Private');
});

test('the exported page opens without Hearth and holds no key', async ({ page, browser }) => {
  await add(page, { name: `Notes ${HOSTILE}`, url: 'http://10.9.0.1/?api_key=SECRETVALUE&tab=2', icon: 'builtin:book', group: 'Everyday' });
  await add(page, { name: 'Plain', url: 'http://10.9.0.1:81/' });
  await start(page, '#/settings');
  const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'One page' }).click()]);
  const path = await file.path();
  const text = await readFile(path, 'utf8');
  expect(text).not.toContain('SECRETVALUE');
  expect(text).not.toContain(key);
  const [marks] = await Promise.all([page.waitForEvent('download'), page.getByRole('button', { name: 'Browser bookmarks' }).click()]);
  expect(await readFile(await marks.path(), 'utf8')).not.toContain('SECRETVALUE');

  const other = await browser.newContext({ offline: true, javaScriptEnabled: true });
  const p = await other.newPage();
  const asked: string[] = [];
  p.on('request', (r) => asked.push(r.url()));
  await p.setContent(text);
  await expect(p.getByRole('link')).toHaveCount(2);
  await expect(p.getByRole('link', { name: `Notes ${HOSTILE}` })).toHaveAttribute('href', 'http://10.9.0.1/?tab=2');
  await expect(p.locator('svg')).toBeVisible();
  await expect(p.getByText('can be opened only on the machine it runs on')).toBeVisible();
  expect(await p.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
  expect(asked.filter((u) => u.startsWith('http'))).toEqual([]);
  await other.close();
});

for (const [lang, theme] of [['en', 'light'], ['ar', 'dark']] as const) {
  test(`Edit mode and the look dialog have no accessibility problem (${lang}, ${theme})`, async ({ page }) => {
    await add(page, { name: HOSTILE, url: 'http://10.9.0.1/', group: 'One' });
    await add(page, { name: 'B', url: 'http://10.9.0.1/b', group: 'Two' });
    await call(page, 'PUT', 'launcher/layout', { pages: ['P', 'Q'], groups: [{ name: 'One', page: '', parent: '', colour: 'pink', collapsed: false }, { name: 'Two', page: '', parent: 'One', colour: '', collapsed: false }], services: [] });
    await start(page, '#/launcher', lang, theme);
    await expect(page.locator('.tile')).toHaveCount(2);
    expect(await violations(page)).toEqual([]);
    await page.getByRole('button', { name: lang === 'en' ? 'Arrange' : 'ترتيب', exact: true }).click();
    await expect(page.locator('li[draggable]')).toHaveCount(2);
    expect(await violations(page)).toEqual([]);
    await page.getByRole('button', { name: lang === 'en' ? 'Cancel' : 'إلغاء', exact: true }).click();
    await page.getByRole('button', { name: lang === 'en' ? 'Look' : 'المظهر', exact: true }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    expect(await violations(page)).toEqual([]);
    expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
  });
}
