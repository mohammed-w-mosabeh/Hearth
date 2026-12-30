// The Launcher's live numbers, finding and importing (docs/specs/plus.md C8,
// R4). The apps are small servers in this file, on loopback; what they answer
// and what stands in imported files is hostile, and only text.
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const HOSTILE = '<img src=x onerror="window.__xss=1">\u202e';
const SECRET = 'e2e-SECRETVALUE-42';

const servers: Server[] = [];
async function serve(answer: (q: IncomingMessage, r: ServerResponse) => void): Promise<{ url: string; port: number }> {
  const s = createServer(answer);
  servers.push(s);
  await new Promise<void>((ok) => s.listen(0, '127.0.0.1', ok));
  const port = (s.address() as AddressInfo).port;
  return { url: `http://127.0.0.1:${port}/`, port };
}
const json = (r: ServerResponse, v: unknown, code = 200): void => void r.writeHead(code, { 'Content-Type': 'application/json' }).end(JSON.stringify(v));

const call = async (page: Page, method: string, path: string, data?: unknown): Promise<{ status: number; text: string }> => {
  const r = await page.request.fetch(`${origin}/api/v1/${path}`, { method, headers: { Authorization: `Bearer ${key}`, Origin: origin, 'Content-Type': 'application/json' }, ...(data === undefined ? {} : { data }) });
  return { status: r.status(), text: await r.text() };
};
const save = async (page: Page, part: object): Promise<number> => {
  const r = await call(page, 'POST', 'launcher/services', { health_check: true, ...part });
  expect(r.status, r.text).toBe(201);
  return (JSON.parse(r.text) as { id: number }).id;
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
const clean = async (page: Page): Promise<void> => {
  const all = JSON.parse((await call(page, 'GET', 'launcher')).text) as { services: { id: number; name: string }[] };
  for (const s of all.services) if (s.name.startsWith('e2e')) await call(page, 'DELETE', `launcher/services/${s.id}`);
};
const harmless = (page: Page): Promise<unknown> => page.evaluate(() => (window as unknown as { __xss?: number }).__xss);

test.beforeEach(({ page }) => clean(page));
test.afterAll(() => {
  for (const s of servers) {
    s.closeAllConnections();
    s.close();
  }
});

test('a known app shows its numbers, its key stays inside, and the last numbers stay with their age', async ({ page }) => {
  let up = true;
  const app = await serve((q, r) => {
    if (!q.url?.startsWith('/api/')) return void r.setHeader('Content-Type', 'text/html').end('<title>Gitea</title>');
    if (!up) return json(r, {}, 502);
    if (q.headers.authorization !== `token ${SECRET}`) return json(r, { message: SECRET }, 401);
    if (q.url.startsWith('/api/v1/repos')) r.setHeader('X-Total-Count', '1234');
    json(r, q.url.startsWith('/api/v1/repos') ? { data: [] } : { new: 7 });
  });
  const id = await save(page, { name: 'e2e Gitea', url: app.url });
  await start(page, '#/launcher');
  const tile = page.locator(`[data-service="${id}"]`);
  await tile.getByRole('button', { name: 'Actions for e2e Gitea' }).click();
  await page.getByRole('button', { name: 'Live numbers' }).click();
  const dialog = page.getByRole('dialog', { name: 'Live numbers of e2e Gitea' });
  await expect(dialog.locator('select').first()).toHaveValue('gitea'); // by its name
  await expect(dialog).toContainText('Make a key that can only read');
  await dialog.getByLabel('Key', { exact: true }).fill('wrong');
  await dialog.getByRole('button', { name: 'Try it' }).click();
  await expect(dialog).toContainText('The app refused the key.');
  await dialog.getByLabel('Key', { exact: true }).fill(SECRET);
  await dialog.getByRole('button', { name: 'Try it' }).click();
  await expect(dialog).toContainText('1,234 Repositories');
  expect(await violations(page)).toEqual([]);
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(tile).toContainText('1,234');
  await expect(tile).toContainText('Notifications');
  expect(await violations(page)).toEqual([]);

  // The key is in nothing the browser can read.
  for (const path of ['launcher', 'launcher/cards', 'backup/export']) expect((await call(page, 'GET', path)).text).not.toContain(SECRET);
  expect(await page.content()).not.toContain(SECRET);
  await tile.getByRole('button', { name: 'Actions for e2e Gitea' }).click();
  await page.getByRole('button', { name: 'Live numbers' }).click();
  await expect(dialog.getByLabel('Key', { exact: true })).toHaveValue('');
  await expect(dialog.getByLabel('Key', { exact: true })).toHaveAttribute('placeholder', /saved/);
  await dialog.getByRole('button', { name: 'Cancel' }).click();

  // The app breaks: old numbers, their time, and the reason.
  up = false;
  const s = (JSON.parse((await call(page, 'GET', 'launcher')).text) as { services: { id: number; card: unknown }[] }).services.find((x) => x.id === id);
  expect(JSON.stringify(s?.card)).toBe('{"app":"gitea"}');
  await call(page, 'PUT', `launcher/services/${id}/keys`, { values: { key: SECRET } }); // makes it read again
  await expect(tile).toContainText('The app answered with 502.', { timeout: 20_000 });
  await expect(tile).toContainText('1,234');
});

test('a key does not follow the service to a new address before the user says so', async ({ page }) => {
  const seen: string[] = [];
  const handler = (name: string) => (q: IncomingMessage, r: ServerResponse): void => {
    if (q.headers['x-api-key']) seen.push(`${name} ${q.headers['x-api-key']}`);
    json(r, { size: 5 });
  };
  const a = await serve(handler('a'));
  const b = await serve(handler('b'));
  const card = { app: 'custom', path: '/', headers: ['X-Api-Key'], fields: [{ label: 'Size', path: 'size' }] };
  const id = await save(page, { name: 'e2e Mover', url: a.url, card });
  await call(page, 'PUT', `launcher/services/${id}/keys`, { values: { 'X-Api-Key': SECRET } });
  await start(page, '#/launcher');
  const tile = page.locator(`[data-service="${id}"]`);
  await expect(tile).toContainText('Size');
  await expect.poll(() => seen).toContain(`a ${SECRET}`);
  expect((await call(page, 'PUT', `launcher/services/${id}`, { health_check: true, name: 'e2e Mover', url: b.url, card })).status).toBe(204);
  await page.reload();
  await expect(tile).toContainText('The key was saved for another address.', { timeout: 20_000 });
  expect(seen.filter((x) => x.startsWith('b'))).toEqual([]);
  await tile.getByRole('button', { name: 'Set up the numbers of e2e Mover' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('alert')).toContainText(`Send the key there?`);
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
  await dialog.getByRole('button', { name: /^Yes, send it to/ }).click();
  await expect.poll(() => seen, { timeout: 20_000 }).toContain(`b ${SECRET}`);
});

test('a custom card is made by clicking a number in the real answer, which stays text', async ({ page }) => {
  const app = await serve((q, r) => json(r, q.url === '/api/x?a=1' ? { [HOSTILE]: 1, text: HOSTILE, queue_size: 91, list: [{ n: 1 }, { n: 2 }], used_percent: 12.5, echo: q.headers['x-key'] } : { no: 1 }));
  const id = await save(page, { name: 'e2e Custom', url: app.url });
  await start(page, '#/launcher');
  const tile = page.locator(`[data-service="${id}"]`);
  await tile.getByRole('button', { name: 'Actions for e2e Custom' }).click();
  await page.getByRole('button', { name: 'Live numbers' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.locator('select').first().selectOption('custom');
  await dialog.getByLabel('Path', { exact: true }).fill('/api/x?a=1');
  await dialog.getByRole('button', { name: 'Add a header' }).click();
  await dialog.getByLabel('Header name').fill('x-key');
  await dialog.getByLabel('Value', { exact: true }).fill(SECRET);
  await dialog.getByRole('button', { name: 'Read the answer' }).click();
  await expect(dialog.locator('.tree')).toContainText('<img src=x');
  await expect(dialog.locator('.tree')).toContainText('•••');
  expect(await dialog.locator('.tree').textContent()).not.toContain(SECRET);
  await dialog.getByRole('button', { name: 'Show queue_size: 91' }).click();
  await dialog.getByRole('button', { name: 'Show how many entries list has' }).click();
  await dialog.getByRole('button', { name: 'Show used_percent: 12.5' }).click();
  await expect(dialog).toContainText('It works:');
  await dialog.getByLabel('Name', { exact: true }).first().fill(HOSTILE.slice(0, 38));
  await dialog.getByLabel('Warn at').first().fill('90');
  await dialog.getByLabel('Warn at').first().blur();
  expect(await violations(page)).toEqual([]);
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(tile).toContainText('91');
  await expect(tile).toContainText('high');
  await expect(tile).toContainText('13%');
  await expect(tile).toContainText('<img src=x');
  expect(await harmless(page)).toBeUndefined();
});

test('finds a program on this machine and adds only what is ticked', async ({ page }) => {
  const one = await serve((_, r) => void r.setHeader('Content-Type', 'text/html').end(`<title>e2e ${HOSTILE.replace(/</g, '&lt;')}</title>`));
  const two = await serve((_, r) => void r.setHeader('Content-Type', 'text/html').end('<title>e2e Second</title>'));
  await start(page, '#/launcher');
  await page.getByRole('button', { name: 'Find services' }).click();
  const dialog = page.getByRole('dialog', { name: 'Find services' });
  await expect(dialog).toContainText(`127.0.0.1:${one.port}`, { timeout: 30_000 });
  await expect(dialog).toContainText(`127.0.0.1:${two.port}`);
  const add = dialog.getByRole('button', { name: /^Add \d+$/ });
  await expect(add).toBeDisabled();
  await dialog.locator('li', { hasText: `127.0.0.1:${one.port}` }).getByRole('checkbox').check();
  expect(await violations(page)).toEqual([]);
  await add.click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator('.tile', { hasText: '<img src=x' })).toHaveCount(1);
  expect((await call(page, 'GET', 'launcher')).text).not.toContain('e2e Second');
  expect(await harmless(page)).toBeUndefined();
});

test('looks at one address on a click, never outside home, and can be stopped', async ({ page }) => {
  await start(page, '#/launcher');
  await page.getByRole('button', { name: 'Find services' }).click();
  const dialog = page.getByRole('dialog', { name: 'Find services' });
  await dialog.getByRole('button', { name: 'On another address' }).click();
  const host = dialog.getByLabel('Name or IP address');
  for (const bad of ['8.8.8.8', '10.0.0.0/24', '169.254.169.254']) {
    const r = await call(page, 'POST', 'launcher/ports', { host: bad });
    expect([400, 429], `${bad}: ${r.text}`).toContain(r.status);
  }
  await page.waitForTimeout(5_200); // one address at a time, with a pause
  await host.fill('8.8.8.8');
  await dialog.getByRole('button', { name: 'What runs there?' }).click();
  await expect(dialog.getByRole('alert')).toContainText('home');
  // A held answer: the button stops it.
  await page.route('**/launcher/ports', () => {});
  await host.fill('127.0.0.1');
  await dialog.getByRole('button', { name: 'What runs there?' }).click();
  await dialog.getByRole('button', { name: 'Stop' }).click();
  await expect(dialog).toContainText('Stopped.');
  await page.unroute('**/launcher/ports');
  // What answers can be ticked.
  await page.route('**/launcher/ports', (r) => r.fulfill({ json: { ports: [{ port: 81, url: 'http://127.0.0.1:81/', name: `e2e ${HOSTILE}`, title: HOSTILE, have: false }, { port: 82, url: 'http://127.0.0.1:82/', name: 'e2e old', have: true }] } }));
  await dialog.getByRole('button', { name: 'What runs there?' }).click();
  await expect(dialog.locator('li')).toHaveCount(2);
  await expect(dialog.locator('li').nth(1).getByRole('checkbox')).toBeDisabled();
  await dialog.locator('li').first().getByRole('checkbox').check();
  await expect(dialog.getByRole('button', { name: 'Add 1' })).toBeEnabled();
  expect(await violations(page)).toEqual([]);
  expect(await harmless(page)).toBeUndefined();
});

test('imports a Homepage configuration with a full report and hidden keys', async ({ page }) => {
  await start(page, '#/launcher');
  await page.getByRole('button', { name: 'Find services' }).click();
  const dialog = page.getByRole('dialog', { name: 'Find services' });
  await dialog.getByRole('button', { name: 'From another dashboard' }).click();
  const services = `
- e2e Media:
    - e2e Shows:
        href: http://10.255.0.1:8989/
        widget: { type: sonarr, url: "http://10.255.0.1:8989", key: ${SECRET} }
    - 'e2e ${HOSTILE.replace('\u202e', '')}':
        href: http://10.255.0.2/
        widget: { type: nosuch, key: ${SECRET} }
    - e2e Inner:
        - e2e Third:
            href: http://10.255.0.3/
- e2e Nowhere:
    - e2e No address: { description: x }
`;
  const seen: string[] = [];
  page.on('response', (r) => {
    if (r.url().includes('/launcher/import')) void r.text().then((x) => seen.push(x), () => {});
  });
  const files = dialog.getByLabel('Files', { exact: true });
  await files.setInputFiles([{ name: 'services.yaml', mimeType: 'text/yaml', buffer: Buffer.from('a: &a [x,x]\nb: &b [*a,*a]\n'.concat(...'cdefghijklmnopqrstuvwxyz'.split('').map((c, i) => `${c}: &${c} [${Array(9).fill(`*${'bcdefghijklmnopqrstuvwxy'[i]}`).join(',')}]\n`))) }]);
  await expect(dialog.getByRole('alert')).toContainText('more than Hearth reads');
  await files.setInputFiles([
    { name: 'services.yaml', mimeType: 'text/yaml', buffer: Buffer.from(services) },
    { name: 'widgets.yaml', mimeType: 'text/yaml', buffer: Buffer.from('- datetime: {}\n- kubernetes: {}\n') },
  ]);
  await expect(dialog).toContainText('3 services found');
  await expect(dialog).toContainText('Nothing is saved yet.');
  await expect(dialog).toContainText('its key comes too, hidden');
  await expect(dialog).toContainText('no numbers for “nosuch”');
  await expect(dialog).toContainText('Left out: it has no address.');
  await expect(dialog).toContainText('no numbers for “kubernetes”');
  await expect(dialog).toContainText('<img src=x');
  expect(seen.join('')).toContain('e2e Shows');
  expect(seen.join('')).not.toContain(SECRET);
  expect(await violations(page)).toEqual([]);
  await dialog.locator('li', { hasText: 'e2e Third' }).getByRole('checkbox').uncheck();
  await dialog.getByRole('button', { name: 'Add 2' }).click();
  await expect(dialog).toContainText('2 services were added.');
  await dialog.getByRole('button', { name: 'Close' }).click();
  await expect(page.locator('.tile', { hasText: 'e2e Shows' })).toHaveCount(1);
  await expect(page.locator('.tile', { hasText: 'e2e Third' })).toHaveCount(0);
  const l = (await call(page, 'GET', 'launcher')).text;
  expect(l).toContain('"names":["key"]');
  expect(l).not.toContain(SECRET);
  expect((await call(page, 'GET', 'backup/export')).text).not.toContain(SECRET);
  expect(await harmless(page)).toBeUndefined();
});

test('a new container is one quiet line until it is answered', async ({ page }) => {
  await page.route('**/launcher/new', (r) => r.fulfill({ json: { suggestions: [{ name: `e2e ${HOSTILE}`, url: 'http://127.0.0.1:83/', source: 'container', container: 'e2e-box', port: 83 }] } }));
  await start(page, '#/launcher');
  const line = page.getByRole('list', { name: 'New containers' });
  await expect(line).toContainText('New container: e2e <img src=x');
  const answered = page.waitForRequest((q) => q.url().endsWith('/launcher/seen'));
  await line.getByRole('button', { name: /^Do not suggest/ }).click();
  expect((await answered).postDataJSON()).toEqual({ containers: ['e2e-box'] });
  await expect(line).toHaveCount(0);
  expect(await harmless(page)).toBeUndefined();
});

for (const [lang, theme] of [['ar', 'light'], ['ar', 'dark'], ['en', 'light']] as const) {
  test(`numbers and dialogs in ${lang}, ${theme}: axe and nothing over the edge`, async ({ page }) => {
    const app = await serve((_, r) => json(r, { a: 5, b: 81 }));
    const id = await save(page, { name: 'e2e Look', url: app.url, card: { app: 'custom', path: '/', fields: [{ label: 'Alpha', path: 'a' }, { label: 'Beta', path: 'b', format: 'percent', warn: 80 }] } });
    await page.setViewportSize({ width: 420, height: 800 });
    await start(page, '#/launcher', lang, theme);
    await expect(page.locator(`[data-service="${id}"] dl`)).toContainText('81%');
    const fits = (): Promise<boolean> => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('dialog[open]')].every((d) => d.scrollWidth <= d.clientWidth));
    expect(await violations(page)).toEqual([]);
    expect(await fits()).toBe(true);
    await page.locator(`[data-service="${id}"] .more`).click();
    await page.locator('.menu button').nth(2).click();
    await expect(page.locator('dialog[open] fieldset')).toHaveCount(2);
    expect(await violations(page)).toEqual([]);
    expect(await fits()).toBe(true);
    await page.keyboard.press('Escape');
    await page.locator('header .l-btn').first().click();
    for (const i of [0, 1, 2]) {
      await page.locator('dialog[open] .tab').nth(i).click();
      expect(await violations(page)).toEqual([]);
      expect(await fits()).toBe(true);
    }
  });
}
