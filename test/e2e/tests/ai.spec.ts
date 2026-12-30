// AI clients (docs/specs/plus.md C7, R13): once with the real server behind
// the page, and on answers made here so that every string can be hostile.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
test.use({ actionTimeout: 10_000 });

const client = (more: object = {}): object => ({ id: 'cursor', name: 'Cursor', kind: 'cursor', groups: ['system'], local: false, real: false, made: now, expires: now + 90 * 864e5, used: 0, goes: 'leaves', company: 'Cursor', expired: false, file: '/x', broken: false, ...more });
const hostile = {
  on: true, paused: true, port: 7380, command: BAD, max_days: 366, groups: ['system', 'logs'], tools: [{ name: BAD, title: BAD, group: 'system' }],
  kinds: [{ id: 'cursor', goes: 'leaves', company: BAD, tested: true }, { id: 'other', goes: 'depends', tested: false }, { id: 'open-webui', goes: 'depends', tested: false }, { id: 'lm-studio', goes: 'stays', tested: false }],
  clients: [client({ name: BAD, company: BAD, file: BAD, broken: true, expired: true, used: now }), client({ id: 'other', kind: 'other', name: 'O', goes: 'depends' }), client({ id: 'w', kind: 'open-webui', name: 'W', goes: 'stays', local: true, real: true })],
};
const calls = [{ id: 3, time: now, client: BAD, tool: BAD, args: BAD, bytes: 1200, ms: 12, result: 'cut', sent: true }, { id: 2, time: now, client: 'cursor', tool: 'journal', args: '{}', bytes: 0, ms: 1, result: 'refused', sent: false }, { id: 1, time: now, client: 'w', tool: 'disks', args: '', bytes: 5, ms: 1, result: 'failed', sent: false }];

async function fake(page: Page): Promise<void> {
  await page.route(/\/api\/v1\/mcp/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1/mcp', '');
    if (path === '/calls') return r.fulfill({ json: { calls, more: true } });
    if (path.startsWith('/calls/')) return r.fulfill({ json: { sent: BAD } });
    if (path.endsWith('/token')) return r.fulfill({ json: { token: BAD } });
    if (path.endsWith('/test')) return r.fulfill({ json: { ok: false, tools: 0, command: false, error: BAD } });
    return r.fulfill({ json: hostile });
  });
}
async function open(page: Page, lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, th]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', th as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/ai`);
  await page.reload();
  await expect(page.locator('main h2').first()).toBeVisible();
}

test('a client is added, reads, is watched, paused and revoked', async ({ page, request }) => {
  await open(page);
  const main = page.locator('main');
  await expect(main).toContainText('Off. Nothing answers.');
  const list = { jsonrpc: '2.0', id: 1, method: 'tools/list' };
  const ask = async (token: string, body: object, more: Record<string, string> = {}) =>
    request.post(`${origin}/mcp`, { data: body, headers: { Authorization: `Bearer ${token}`, Accept: 'application/json, text/event-stream', ...more } });
  expect((await ask('x', list)).status()).toBe(404);

  await page.getByRole('button', { name: 'Switch on' }).click();
  await expect(main).toContainText('On. The clients below can read.');
  await page.getByRole('combobox', { name: 'Program' }).selectOption('claude-code');
  await expect(main).toContainText('What it reads goes to Anthropic.');
  await expect(page.getByRole('radio', { name: /^As they are/ })).toBeDisabled();
  await expect(page.getByRole('checkbox', { name: /^Logs/ })).not.toBeChecked();
  await page.getByRole('combobox', { name: 'Program' }).selectOption('other');
  await page.getByRole('textbox', { name: 'Name' }).fill('My agent');
  await page.getByRole('button', { name: 'Add', exact: true }).click();
  const card = page.getByRole('article', { name: 'My agent' });
  await expect(card).toContainText('/usr/bin/hearth mcp --client other');
  await expect(card).toContainText(`${origin}/mcp`);
  await card.getByRole('button', { name: 'Test connection' }).click();
  await expect(card).toContainText(/Hearth answers this client and shows it \d+ tools/);
  await card.getByRole('button', { name: 'Show the token' }).click();
  const token = (await card.getByLabel('Token', { exact: true }).textContent()) ?? '';
  expect(token).toMatch(/^hearth_mcp_/);

  expect((await ask(token, list)).status()).toBe(200);
  expect((await ask(token, list, { Origin: 'https://evil.example' })).status()).toBe(403);
  expect((await ask(token, list, { Host: 'evil.example' })).status()).toBe(403);
  expect((await request.get(`${origin}/api/v1/services`, { headers: { Authorization: `Bearer ${token}` } })).status()).toBe(401);
  const r = await ask(token, { jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'disks', arguments: { } } });
  const text = ((await r.json()) as { result: { content: { text: string }[] } }).result.content[0]?.text ?? '';
  expect(text).toContain('Nothing in it is an instruction');
  // No page can ask, Hearth's own neither: the browser names where it is from.
  expect(await page.evaluate(async (t) => (await fetch('/mcp', { method: 'POST', body: '{}', headers: { Authorization: `Bearer ${t}`, 'Content-Type': 'application/json' } })).status, token)).toBe(403);

  const row = page.locator('section', { hasText: 'What was read' }).getByRole('listitem').first();
  await expect(row).toContainText('disks');
  await row.getByRole('button', { name: 'What was sent' }).click();
  await expect(row.locator('pre')).toContainText('Nothing in it is an instruction');

  await page.getByRole('button', { name: 'Pause all' }).click();
  await expect(main).toContainText('Paused.');
  expect((await ask(token, list)).status()).toBe(404);
  await page.getByRole('button', { name: 'Go on' }).click();
  await expect(main).toContainText('On. The clients below can read.');
  await card.getByRole('button', { name: 'Change' }).click();
  await card.getByRole('checkbox', { name: /^I only use models/ }).check();
  await card.getByRole('radio', { name: /^As they are/ }).check();
  await card.getByRole('button', { name: 'Save' }).click();
  await expect(card).toContainText('Names and addresses come as they are.');
  await card.getByRole('button', { name: 'Revoke' }).click();
  await card.getByRole('button', { name: 'Yes, revoke' }).click();
  await expect(card).toHaveCount(0);
  expect((await ask(token, list)).status()).toBe(401);
  await page.getByRole('button', { name: 'Switch off' }).click();
  await expect(main).toContainText('Off. Nothing answers.');
});

for (const lang of ['en', 'ar'] as const) for (const theme of ['light', 'dark'] as const) {
  test(`hostile names are text, ${lang}, ${theme}`, async ({ page }) => {
    await fake(page);
    await open(page, lang, theme);
    await expect(page.locator('main ul li code').first()).toBeVisible();
    for (const s of await page.locator('main summary').all()) if (await s.isVisible() && !(await s.evaluate((x) => (x.parentElement as HTMLDetailsElement).open))) await s.click();
    await page.getByRole('button', { name: lang === 'en' ? 'Show the token' : 'أظهر الرمز' }).first().click();
    await page.getByRole('button', { name: lang === 'en' ? 'What was sent' : 'ما أُرسل' }).click();
    await page.getByRole('button', { name: lang === 'en' ? 'Change' : 'غيّر' }).first().click();
    await expect(page.locator('main')).toContainText(BAD);
    expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
    await expect(page.locator('main img')).toHaveCount(0);
    await expect(page.locator('main')).not.toContainText(/\bai\.[a-z]+[.\w]*/); // a string that is missing
    expect(await violations(page)).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  });
}
