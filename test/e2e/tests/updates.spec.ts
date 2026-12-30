// "Updates explained" (docs/specs/plus.md C2, R6) on answers made here, so
// every string that comes from apt, a source or a changelog can be hostile.
// What apt really answers is checked in test/itest/check.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const KINDS = ['changes', 'blocked', 'held', 'pinned', 'phased', 'restart', 'other_source', 'disabled_source', 'no_source'];
const PROBLEMS = ['unreachable', 'not_found', 'expired', 'renamed', 'key', 'tampered', 'unsigned', 'component', 'denied', 'tls', 'malformed', 'mismatch', 'other'];

test.use({ actionTimeout: 10_000 });

const update = (name: string, more: object = {}): object => ({ name, arch: 'amd64', old: '1.0', new: '2.0', source: `http://${BAD} trixie`, size: 1000, disk: -2000, security: false, major: false, reboot: false, automatic: false, services: [], ...more });
const view = (more: object = {}): object => ({
  time: now, refreshed: now, checked: now, packages: 2000, ready: true, stale: false, metered: false,
  updates: [update('openssl', { security: true, reboot: true, automatic: true, services: [`${BAD}.service`] }), update('nginx', { major: true })],
  reasons: KINDS.map((kind) => ({
    name: `pkg-${kind.replace('_', '-')}`, arch: 'amd64', installed: BAD, newest: kind === 'restart' || kind === 'no_source' ? undefined : BAD, kind, source: BAD, file: `/etc/apt/${BAD}`, line: 3, priority: 1001, percent: 20, since: now,
    add: kind === 'changes' ? [{ name: BAD, new: '1' }] : undefined, remove: kind === 'changes' ? [{ name: 'gone', old: BAD }] : undefined, chain: kind === 'blocked' ? [`a needs ${BAD}`, 'b'] : undefined, detail: kind === 'blocked' ? [BAD] : undefined, services: kind === 'restart' ? [BAD] : undefined,
  })),
  findings: [
    ...PROBLEMS.map((kind) => ({ kind: 'source', severity: 'warn', file: `/etc/apt/${BAD}`, line: 2, source: BAD, problem: { kind, detail: BAD, value: BAD } })),
    { kind: 'interrupted', severity: 'crit', items: [`${BAD}: unpacked`], count: 1 },
    { kind: 'no_security', severity: 'crit', file: BAD, line: 1 },
    { kind: 'mixed', severity: 'warn', groups: { [BAD]: [BAD, 'x'] } },
    { kind: 'auto_failed', severity: 'warn', time: now, items: [BAD] },
    ...['offline', 'old_lists', 'auto_off', 'auto_skips', 'metered', 'restart', 'reboot'].map((kind) => ({ kind, severity: 'info', source: BAD, count: 2, time: now })),
  ],
  sources: [{ file: BAD, line: 1, enabled: true, uri: `http://${BAD}`, suite: BAD, components: [BAD], problem: { kind: 'expired', detail: BAD }, updates: 1, security: true }, { file: '/etc/apt/b.list', line: 4, enabled: false, uri: 'http://x.invalid', suite: 'forky', components: null, updates: 0, security: false }],
  unattended: { installed: true, on: true, last: { time: now, failed: true, lines: [BAD], finished: true } },
  summary: { updates: 2, security: 1, services: 1, reboot: 1, major: 1, size: 2000, disk: -4000 },
  ...more,
});
const entry = { version: BAD, suite: 'trixie', urgency: BAD, date: BAD, text: `  * ${BAD} <script>window.__xss=1</script>`, cves: ['CVE-2099-12345'] };

interface Seen { path: string; body: string }

async function fake(page: Page, seen: Seen[], opts: { view?: object; metered?: boolean; failAt?: string; moved?: boolean } = {}): Promise<void> {
  const v = view(opts.view);
  await page.route(/\/api\/v1\/updates(\/|$)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const body = r.request().postData() ?? '';
    seen.push({ path, body });
    if (path === '/updates/check' && opts.metered && !body.includes('"anyway":true')) return r.fulfill({ status: 409, json: { error: 'metered' } });
    if (path === '/updates/news') {
      const n = { name: 'openssl', version: '2.0', entries: [entry], news: [], more: true, from: 'source', homepage: BAD, size: 1000 };
      if (body.includes('nginx')) return r.fulfill({ json: { ...n, entries: [], more: false, from: '' } });
      if (body.includes('"package":true')) return r.fulfill({ json: { ...n, from: 'package', news: [entry] } });
      return r.fulfill({ json: n });
    }
    return r.fulfill({ json: v });
  });
  await page.route(/\/api\/v1\/restore\/(points|check|full)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    seen.push({ path, body: r.request().postData() ?? '' });
    return r.fulfill({ json: path === '/restore/full/auto' ? { id: '' } : path === '/restore/points' ? { id: 'p1', saved: 2, not: 0, metered: false } : path === '/restore/check' ? {} : { id: 'p1', changes: [], after: { time: now, health: { time: now, ok: true, trouble: null } } } });
  });
  let previews = 0;
  await page.route(/\/api\/v1\/actions\/(package|updates)\//, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1/actions', '');
    const body = r.request().postData() ?? '';
    seen.push({ path, body });
    if (body.includes('"preview":true')) {
      const items = [{ id: 'openssl:amd64', name: 'openssl', detail: 'updating 2.0' }, { id: 'new:amd64', name: BAD, detail: `installing ${BAD}` }, { id: 'old:amd64', name: BAD, detail: 'removing 1' }];
      if (opts.moved && ++previews > 1) items.pop();
      return r.fulfill({ json: { summary: '', items, blocked: [], risk: 'destructive', token: 'tok' } });
    }
    if (opts.failAt && path === opts.failAt) return r.fulfill({ json: { done: 0, failed: [{ id: 'x', name: 'x', reason: 'error', detail: BAD }], blocked: [] } });
    return r.fulfill({ json: { done: 1, failed: [], blocked: [] } });
  });
}

async function start(page: Page, lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/updates`);
  await page.reload();
}
const harmless = async (page: Page): Promise<void> => {
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"], main script').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar'])
    test(`the page shows hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      await fake(page, []);
      await start(page, lang, theme);
      const main = page.locator('main');
      await expect(main.locator('#upd-behind')).toBeVisible();
      await expect(main.locator('html[dir=rtl]')).toHaveCount(0);
      expect(await page.locator('html').getAttribute('dir')).toBe(lang === 'ar' ? 'rtl' : 'ltr');
      for (const k of KINDS) await expect(main.getByText(`pkg-${k.replace('_', '-')}`, { exact: true })).toBeVisible();
      expect(await main.getByText(BAD).count()).toBeGreaterThan(20);
      expect(await main.innerText()).not.toMatch(/upd\.[a-z]/); // every text has its string
      const first = main.locator('section').first();
      await first.locator('li button[aria-expanded]').first().click();
      await expect(main.locator('.news pre')).toContainText('<script>');
      await expect(main.locator('.news').getByText('CVE-2099-12345')).toBeVisible();
      await main.locator('.news button').click();
      await expect(main.locator('.news pre')).toHaveCount(2);
      await first.locator('li button[aria-expanded]').nth(1).click();
      await expect(main.locator('.news')).toHaveCount(2);
      await harmless(page);
      expect(await violations(page)).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    });

for (const lang of ['en', 'ar'])
  test(`an update runs its steps in order and asks once, ${lang}`, async ({ page }) => {
    const seen: Seen[] = [];
    await fake(page, seen, { view: { refreshed: now - 3 * 3_600_000 } });
    await start(page, lang);
    await page.locator('main .btn.primary').first().click();
    const dialog = page.locator('dialog[open]');
    await expect(dialog.locator('h3')).toHaveCount(3);
    await expect(dialog.getByText(BAD).first()).toBeVisible();
    expect(await violations(page)).toEqual([]);
    await dialog.locator('button[type=submit]').click();
    await expect(dialog.getByRole('status')).toHaveCount(2); // installed, and all runs
    await harmless(page);
    const steps = seen.filter((s) => s.path.startsWith('/package') || s.path.startsWith('/updates/refresh') || s.path.startsWith('/restore')).map((s) => s.path + (s.body.includes('"preview":true') ? ' preview' : ''));
    expect(steps).toEqual(['/updates/refresh', '/package/update-all preview', '/restore/points', '/restore/full/auto', '/package/download', '/package/update-all preview', '/package/update-all', '/restore/check', '/restore/points/p1']);
    await dialog.locator('button.btn').first().click();
    await expect(page.locator('dialog[open]')).toHaveCount(0);
  });

test('a failed download changes nothing', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { failAt: '/package/download' });
  await start(page);
  await page.locator('main').getByRole('button', { name: 'Update', exact: true }).first().click();
  await page.locator('dialog[open] button[type=submit]').click();
  await expect(page.locator('dialog[open]').getByRole('alert')).toContainText('nothing was changed');
  await expect(page.locator('dialog[open]').getByRole('alert')).toContainText(BAD);
  expect(seen.filter((s) => s.path === '/package/update' && !s.body.includes('"preview":true'))).toEqual([]);
  expect(seen.find((s) => s.path === '/package/update')?.body).toContain('openssl:amd64');
});

test('a plan that changed during the download is shown again', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { moved: true });
  await start(page);
  await page.locator('main .btn.primary').first().click();
  await page.locator('dialog[open] button[type=submit]').click();
  await expect(page.locator('dialog[open]').getByRole('alert')).toContainText('different now');
  expect(seen.filter((s) => s.path === '/package/update-all' && !s.body.includes('"preview":true'))).toEqual([]);
  await page.locator('dialog[open] button[type=submit]').click(); // seen and agreed to
  await expect(page.locator('dialog[open]').getByRole('status').first()).toBeVisible();
});

test('the fixes do what they say', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { metered: true, failAt: '/updates/repair' });
  await start(page);
  const main = page.locator('main');
  await main.getByRole('button', { name: 'Unhold' }).click();
  await expect.poll(() => seen.find((s) => s.path === '/package/unhold')?.body).toContain('pkg-held:amd64');
  await main.getByRole('button', { name: 'Preview the full upgrade…' }).click();
  await expect(page.locator('dialog[open]')).toContainText('pkg-changes');
  await page.keyboard.press('Escape');
  // On a network that counts its data nothing is fetched without a yes.
  await main.getByRole('checkbox').check();
  await main.getByRole('button', { name: 'Check the sources' }).click();
  await main.getByRole('button', { name: 'Fetch it anyway' }).click();
  await expect.poll(() => seen.filter((s) => s.path === '/updates/check').map((s) => s.body)).toEqual(['{"disabled":true,"anyway":false}', '{"disabled":true,"anyway":true}']);
  await main.getByRole('button', { name: 'Repair…' }).click();
  await page.locator('dialog[open]').getByRole('button', { name: 'Repair', exact: true }).click();
  await expect(page.getByText(`dpkg says: ${BAD}`)).toBeVisible();
  await harmless(page);
});

test('the Packages page leads here', async ({ page }) => {
  await fake(page, []);
  await page.route('**/api/v1/pkgs/updates', (r) => r.fulfill({ json: { updates: [] } }));
  await start(page);
  await page.goto(`${origin}/#/packages`);
  await page.locator('main').getByRole('link', { name: 'Explain' }).click();
  await expect(page.locator('main h1')).toHaveText('Updates');
});
