// The Launcher end to end (docs/specs/plus.md C8, R2): from Settings to an
// opened service with nothing typed but one address, the browser asks nobody
// but Hearth until a tile is clicked, and what services answer is only text.
// The services are small servers in this file, on loopback.
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const HOSTILE = '<img src=x onerror="window.__xss=1">\u202e';

const servers: Server[] = [];
async function serve(answer: (q: IncomingMessage, r: ServerResponse) => void, port = 0): Promise<{ url: string; port: number; stop: () => Promise<void>; seen: string[] }> {
  const seen: string[] = [];
  const s = createServer((q, r) => {
    seen.push(`${q.method} ${q.url} ${q.headers['user-agent'] ?? ''}`);
    answer(q, r);
  });
  servers.push(s);
  await new Promise<void>((ok) => s.listen(port, '127.0.0.1', ok));
  const at = (s.address() as AddressInfo).port;
  const stop = (): Promise<void> => new Promise((ok) => (s.closeAllConnections(), s.close(() => ok())));
  return { url: `http://127.0.0.1:${at}/`, port: at, stop, seen };
}
const page200 = (title: string) => (_: IncomingMessage, r: ServerResponse) => void r.setHeader('Content-Type', 'text/html').end(`<!doctype html><title>${title}</title><h1>hello</h1>`);
const escaped = (s: string): string => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');

const call = async (page: Page, method: string, path: string, data?: unknown): Promise<{ status: number; body: unknown }> => {
  const r = await page.request.fetch(`${origin}/api/v1/${path}`, { method, headers: { Authorization: `Bearer ${key}`, Origin: origin, 'Content-Type': 'application/json' }, ...(data === undefined ? {} : { data }) });
  const text = await r.text();
  return { status: r.status(), body: text ? JSON.parse(text) : null };
};
const blank = { description: '', icon: '', group: '', container: '', health_check: true, check_port: 0, more_urls: [], alias: '', tags: [], same_tab: false, pin: 0, parent_id: 0, paused: false, alert: false, check_path: '', check_method: '', check_codes: '', check_timeout: 0, login_down: false, cert_sha: '' };
const save = async (page: Page, part: object): Promise<number> => {
  const r = await call(page, 'POST', 'launcher/services', { ...blank, ...part });
  expect(r.status, JSON.stringify(r.body)).toBe(201);
  return (r.body as { id: number }).id;
};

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

test.beforeEach(async ({ page }) => {
  // Only this file's services: what other specs saved stays out of the way.
  const all = (await call(page, 'GET', 'launcher')).body as { services: { id: number; name: string }[] };
  for (const s of all.services) if (s.name.startsWith('e2e')) await call(page, 'DELETE', `launcher/services/${s.id}`);
});
test.afterAll(async () => {
  for (const s of servers) {
    s.closeAllConnections();
    s.close();
  }
});

test('from Settings to an opened service, typing nothing but its address', async ({ page, context }) => {
  const app = await serve(page200('e2e Recipe box'));
  const elsewhere: string[] = [];
  context.on('request', (q) => {
    if (!q.url().startsWith(origin) && !/^(data|blob):/.test(q.url())) elsewhere.push(q.url());
  });
  await start(page, '#/');
  await page.locator('nav').getByRole('link', { name: 'Settings' }).click();
  await page.locator('main').getByRole('button', { name: 'Add service' }).click();
  await expect(page.locator('dialog[open] input').first()).toBeFocused();
  await page.keyboard.type(`127.0.0.1:${app.port}`);
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('e2e Recipe box');
  await expect(page.locator('dialog[open]')).toContainText('It answers.');
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await page.getByRole('link', { name: 'Open the Launcher' }).click();
  const tile = page.locator('main').getByRole('link', { name: 'e2e Recipe box' });
  await expect(tile).toBeVisible();
  await expect(page.locator('.tile', { hasText: 'e2e Recipe box' })).toContainText('up', { timeout: 15_000 });
  // Up to here Hearth asked, never the browser.
  expect(elsewhere).toEqual([]);
  expect(app.seen.length).toBeGreaterThan(0);
  expect(app.seen.join('\n')).not.toMatch(/Mozilla/);
  const [opened] = await Promise.all([context.waitForEvent('page'), tile.click()]);
  await opened.waitForLoadState();
  expect(opened.url()).toBe(app.url);
  expect(await opened.evaluate(() => window.opener === null && document.referrer === '')).toBe(true);
});

test('a second address opens when the first is off, and Why? names the reason', async ({ page, context }) => {
  const home = await serve(page200('one'));
  const away = await serve(page200('two'));
  await save(page, { name: 'e2e Two ways', url: home.url, more_urls: [away.url], alias: 'e2e-two' });
  await home.stop();
  await start(page, '#/launcher');
  const tile = page.locator('.tile', { hasText: 'e2e Two ways' });
  await expect(tile).toContainText(`opens at 127.0.0.1:${away.port}`, { timeout: 15_000 });
  const [opened] = await Promise.all([context.waitForEvent('page'), tile.getByRole('link').click()]);
  await opened.waitForLoadState();
  expect(opened.url()).toBe(away.url);
  await opened.close();
  // /go/ takes the same way, in its own tab.
  const go = await context.newPage();
  await go.goto(`${origin}/go/e2e-two`);
  await go.waitForURL(away.url);
  await go.goto(`${origin}/go/not-there`);
  await expect(go.locator('main')).toContainText('No service has the short name “not-there”.');
  await go.close();

  await away.stop();
  await page.reload();
  // The last check still says up; the menu can ask at any time.
  await page.getByRole('button', { name: 'Actions for e2e Two ways' }).click();
  await page.locator('[popover]:popover-open').getByRole('button', { name: 'Why can’t I open e2e Two ways?' }).click();
  const drawer = page.locator('dialog[open]');
  await expect(drawer.locator('[data-reason]')).toHaveAttribute('data-reason', 'port_closed', { timeout: 15_000 });
  await expect(drawer).toContainText('nothing listens on that port');
  expect(await violations(page)).toEqual([]);
  // The fix opens the form with the address in it.
  await drawer.locator('[data-fix="address"]').click();
  await expect(page.getByLabel('Address', { exact: true })).toHaveValue(home.url);
});

test('what a service answers is text, and a hostile one is only slow', async ({ page }) => {
  test.setTimeout(90_000);
  const evil = await serve(page200(escaped(`e2e ${HOSTILE}`)));
  const lost = await serve((_, r) => void r.writeHead(302, { Location: 'http://elsewhere.example/<b>' }).end());
  const endless = await serve((_, r) => {
    r.writeHead(200, { 'Content-Type': 'text/html' });
    const t = setInterval(() => r.write('x'.repeat(1 << 16)), 5);
    r.on('close', () => clearInterval(t));
  });
  await start(page, '#/launcher');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Add service' }).first().click();
  await expect(page.locator('dialog[open] input').first()).toBeFocused();
  await page.keyboard.type(evil.url);
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue(/<img src=x/, { timeout: 15_000 });
  await page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }).click();
  await save(page, { name: 'e2e lost', url: lost.url });
  await save(page, { name: 'e2e endless', url: endless.url });
  await page.reload();
  await expect(page.locator('main')).toContainText('<img src=x onerror=');
  await expect(page.locator('.tile', { hasText: 'e2e lost' })).toContainText('sends visitors to elsewhere.example', { timeout: 20_000 });
  await expect(page.locator('.tile', { hasText: 'e2e endless' })).toContainText(/up|slow|down/, { timeout: 20_000 });
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('img[src="x"]').count()).toBe(0);
  // The palette finds it from another page, as text as well.
  await page.goto(`${origin}/#/settings`);
  await page.keyboard.press('Control+k');
  await page.keyboard.type('e2e <img');
  await expect(page.locator('dialog[open] [role=option]').first()).toContainText('<img src=x');
});

test('the box finds, opens by Enter, and leaves the digits alone after Esc', async ({ page, context }) => {
  const app = await serve(page200('x'));
  await save(page, { name: 'e2e Jellyfin', url: app.url, pin: 7 });
  await save(page, { name: 'e2e مكتبة', url: `${app.url}lib`, group: 'e2e group' });
  await start(page, '#/launcher');
  const box = page.getByRole('searchbox');
  await expect(page.locator('.tile', { hasText: 'e2e Jellyfin' })).toBeVisible();
  await expect(box).toBeFocused();
  await page.keyboard.type('jelyfin');
  await expect(page.locator('.tile')).toHaveCount(1);
  let [opened] = await Promise.all([context.waitForEvent('page'), page.keyboard.press('Enter')]);
  await opened.waitForLoadState();
  expect(opened.url()).toBe(app.url);
  await opened.close();
  await page.bringToFront();
  await box.fill('مكتبه');
  await expect(page.locator('.tile')).toHaveCount(1);
  await box.fill('no such thing');
  await expect(page.locator('main')).toContainText('No service matches.');
  await box.fill('nas.local:99');
  await expect(page.getByRole('link', { name: 'Open http://nas.local:99' })).toBeVisible();
  await box.fill('');
  await page.keyboard.press('Escape');
  await expect(box).not.toBeFocused();
  [opened] = await Promise.all([context.waitForEvent('page'), page.keyboard.press('7')]);
  await opened.waitForLoadState();
  expect(opened.url()).toBe(app.url);
  await opened.close();
  await page.bringToFront();
  await page.keyboard.press('g');
  await page.keyboard.press('a');
  await expect(page).toHaveURL(/#\/apps/);
});

test('the menu edits, pauses and deletes, with undo', async ({ page }) => {
  const app = await serve(page200('x'));
  await save(page, { name: 'e2e One', url: app.url, group: 'e2e', more_urls: ['https://one.example/'] });
  await start(page, '#/launcher');
  const more = page.getByRole('button', { name: 'Actions for e2e One' });
  const menu = page.locator('[popover]:popover-open');
  await more.click();
  await expect(menu.getByRole('link', { name: 'one.example' })).toHaveAttribute('href', 'https://one.example/');
  await menu.getByRole('button', { name: 'Pause checks' }).click();
  await expect(page.locator('.tile', { hasText: 'e2e One' })).toContainText('checks paused');
  await more.click();
  await menu.getByRole('button', { name: 'Edit' }).click();
  await page.getByLabel('Name', { exact: true }).fill('e2e Uno');
  await page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.locator('.tile', { hasText: 'e2e Uno' })).toBeVisible();
  await page.getByRole('button', { name: 'Actions for e2e Uno' }).click();
  await menu.getByRole('button', { name: 'Delete' }).click();
  await expect(page.locator('.tile', { hasText: 'e2e Uno' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(page.locator('.tile', { hasText: 'e2e Uno' })).toContainText('checks paused');
});

test('a host moves all its services, from Settings', async ({ page }) => {
  await save(page, { name: 'e2e A', url: 'http://e2e-box.invalid:81/a' });
  await save(page, { name: 'e2e B', url: 'http://e2e-box.invalid:82/b' });
  await start(page, '#/settings');
  await page.getByRole('button', { name: /^Edit e2e-box/ }).click();
  await page.getByLabel(/^Addresses, one a line/).fill('192.0.2.7');
  await page.getByRole('dialog').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  const all = (await call(page, 'GET', 'launcher')).body as { services: { name: string; url: string }[] };
  expect(all.services.filter((s) => /^e2e [AB]$/.test(s.name)).map((s) => s.url)).toEqual(['http://192.0.2.7:81/a', 'http://192.0.2.7:82/b']);
});

for (const [lang, theme] of [['en', 'dark'], ['ar', 'light'], ['ar', 'dark'], ['en', 'light']] as const)
  test(`axe: the Launcher with its form open, ${theme}, ${lang}`, async ({ page }) => {
    const app = await serve(page200('x'));
    await save(page, { name: 'e2e One', url: app.url, group: 'e2e', pin: 3 });
    await save(page, { name: 'e2e Off', url: 'http://127.0.0.1:9/', group: 'e2e' });
    await start(page, '#/launcher', lang, theme);
    await expect(page.locator('.tile', { hasText: 'e2e Off' }).locator('button').first()).toBeVisible({ timeout: 15_000 });
    await page.waitForTimeout(1000);
    expect(await violations(page)).toEqual([]);
    await page.goto(`${origin}/#/launcher?add=1`);
    await expect(page.locator('dialog[open] input').first()).toBeFocused();
    await page.keyboard.type(app.url);
    await page.keyboard.press('Enter');
    await expect(page.locator('dialog[open] details')).toBeVisible({ timeout: 15_000 });
    await page.locator('dialog[open] summary').click();
    expect(await violations(page)).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  });
