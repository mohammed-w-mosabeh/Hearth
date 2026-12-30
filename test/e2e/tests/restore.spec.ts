// Restore points (docs/specs/plus.md C3, R7) on answers made here, so every
// string that comes from a package or a log can be hostile. The points
// themselves are checked in test/itest/points.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const ID = '20261223T101010Z-abc123';
const BY = ['update', 'hook', 'manual', 'rollback'];
const KINDS = ['failed', 'stopped', 'port', 'names', 'audit', 'display'];
const WHY = ['core', 'kernel', 'boot', 'data', 'not_saved', 'altered', 'needed'];
const FROM = ['earlier', 'cache', 'source', 'snapshot', 'files'];
const NOT = ['space', 'time', 'failed', 'unplanned'];

test.use({ actionTimeout: 10_000 });

const trouble = KINDS.map((kind) => ({ kind, unit: ['names', 'audit'].includes(kind) ? undefined : `${BAD}${kind}.service`, port: kind === 'port' ? 8080 : undefined, lines: [BAD, 'second'] }));
const brief = (n: number, more: object = {}): object => ({
  id: n === 0 ? ID : `20261222T10101${n}Z-abc123`, time: now - n * 86_400_000, level: 'light', trigger: BY[n % 4], count: 2000, changed: 9, saved: 7, not: 2, size: 5_000_000, pinned: n === 1, kept: n === 2, snapshot: 's', kernel: BAD,
  after: n === 3 ? undefined : { time: now, health: { time: now, ok: n !== 0, trouble: n === 0 ? trouble : null } }, names: [{ name: BAD, old: '1', new: '2' }], ...more,
});
const point = {
  id: ID, time: now, trigger: 'update', count: 2000, snapshot: 'before', state: { kernel: BAD, kernels: [BAD], failed: [], active: [] },
  changes: [
    ...FROM.map((from, i) => ({ name: `${BAD}${i}`, arch: 'amd64', old: BAD, new: BAD, file: { sha: 'x', size: 1000, from } })),
    ...NOT.map((not) => ({ name: `not-${not}`, arch: 'amd64', old: '1', new: '2', not })),
    { name: 'added', arch: 'amd64', new: BAD },
  ],
  after: { time: now, snapshot: 'after', health: { time: now, ok: false, trouble } },
};
const plan = (include: string[] = [], more: object = {}): object => ({
  point: ID, back: [{ name: BAD, arch: 'amd64', now: BAD, then: '1' }, ...(include.length > 0 ? [{ name: 'postgresql-17', arch: 'amd64', now: '2', then: '1' }] : [])], remove: [{ name: 'added', arch: 'amd64', now: BAD }],
  stay: WHY.filter((w) => w !== 'data' || include.length === 0).map((why) => ({ name: why === 'data' ? 'postgresql-17' : `${BAD}${why}`, arch: 'amd64', now: '2', then: '1', why })), blocked: [], hash: `h${include.length}`, ...more,
});

interface Seen { path: string; body: string }

async function fake(page: Page, seen: Seen[], opts: { plan?: object; fail?: string; need?: boolean; empty?: boolean } = {}): Promise<void> {
  await page.route(/\/api\/v1\/(restore|actions\/restore|config)(\/|\?|$)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const body = r.request().postData() ?? '';
    if (r.request().method() === 'POST') seen.push({ path, body });
    if (path === '/restore') return r.fulfill({ json: { points: opts.empty ? [] : [0, 1, 2, 3].map((n) => brief(n)), settings: { hook: false, keep: 20 }, used: 1e6, free: 1e10, total: 1e11, open: false } });
    if (path === '/restore/full') return r.fulfill({ json: { points: [], settings: { on: false, auto: false, place: '', keep: 5, provider: '' }, menu: false, restart: false } });
    if (path === '/restore/attention') return r.fulfill({ json: opts.empty ? { trouble: [] } : { point: ID, trouble } });
    if (path === '/restore/points') return r.fulfill({ json: opts.need && body.includes('"ask"') ? { saved: 0, not: 0, need: { packages: 300, bytes: 4e8 }, metered: true } : { id: ID, saved: 7, not: 2, metered: false } });
    if (path.endsWith('/preview')) return r.fulfill({ json: plan((JSON.parse(body) as { include: string[] }).include, opts.plan) });
    if (path.startsWith('/restore/points/')) return r.fulfill({ json: point });
    if (path.startsWith('/config')) return r.fulfill({ json: { id: 'after', changes: [{ id: 'aaaa', path: `rp/${BAD}`, kind: 'content', type: 'f', when: now, cause: { kind: 'package' }, snapshot: 'after' }] } });
    if (body.includes('"preview":true')) return r.fulfill({ json: { summary: BAD, items: [], blocked: [], risk: 'destructive', token: 'tok' } });
    if (opts.fail && path === '/actions/restore/rollback') return r.fulfill({ status: 500, json: { error: `rollback_${opts.fail}\n${BAD}\nE: ${BAD}` } });
    return r.fulfill({ json: { done: 1, failed: [], blocked: [] } });
  });
}

async function start(page: Page, lang = 'en', theme = 'dark', at = 'restore'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/${at}`);
  await page.reload();
}
const harmless = async (page: Page): Promise<void> => {
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"]').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar'])
    test(`points and a rollback show hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen);
      await start(page, lang, theme);
      const main = page.locator('main');
      await expect(main.locator('.points > li')).toHaveCount(4);
      await expect(main.locator('.warn li')).toHaveCount(KINDS.length);
      await main.locator('.warn details summary').first().click();
      await expect(main.locator('.warn pre').first()).toContainText(BAD);
      await main.locator('.points > li').first().locator('button[aria-expanded]').click();
      await expect(main.locator('table tbody tr')).toHaveCount(FROM.length + NOT.length + 1);
      await expect(main.getByText(`/etc/rp/${BAD}`)).toBeVisible();
      expect(await main.innerText()).not.toMatch(/rp\.[a-z]/); // every text has its string
      expect(await violations(page)).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

      await main.locator('.warn .btn.primary').click();
      const dialog = page.locator('dialog[open]');
      await expect(dialog.locator('input[type=checkbox]')).toHaveCount(1);
      expect(await dialog.innerText()).not.toMatch(/rp\.[a-z]/);
      expect(await violations(page)).toEqual([]);
      const go = dialog.locator('button[type=submit]');
      await expect(go).toBeDisabled();
      await dialog.locator('input[type=checkbox]').check();
      await expect(dialog.locator('h3').first()).toContainText('2');
      await dialog.locator('input[type=text]').fill('roll back');
      await go.click();
      await expect(dialog.getByRole('status')).toBeVisible();
      await harmless(page);
      const sent = (): unknown[] => seen.filter((s) => s.path === '/actions/restore/rollback').map((s) => JSON.parse(s.body) as { target: string; token?: string; params: object }).map((s) => [s.target, s.token ?? '', s.params]);
      await expect.poll(sent).toEqual([[ID, '', { hash: 'h1', include: 'postgresql-17:amd64' }], [ID, 'tok', { hash: 'h1', include: 'postgresql-17:amd64' }]]);
    });

test('a rollback apt cannot do is said and cannot be started', async ({ page }) => {
  await fake(page, [], { plan: { blocked: [BAD] } });
  await start(page);
  await page.locator('main .warn .btn.primary').click();
  const dialog = page.locator('dialog[open]');
  await expect(dialog.getByRole('alert')).toContainText(BAD);
  await expect(dialog.locator('input[type=text]')).toHaveCount(0);
  await expect(dialog.locator('button[type=submit]')).toBeDisabled();
  await harmless(page);
});

for (const kind of ['changed', 'busy', 'blocked', 'failed'])
  test(`a rollback that ends with "${kind}" says so in words`, async ({ page }) => {
    await fake(page, [], { fail: kind });
    await start(page);
    await page.locator('main .warn .btn.primary').click();
    const dialog = page.locator('dialog[open]');
    await dialog.locator('input[type=text]').fill('Roll back');
    await dialog.locator('button[type=submit]').click();
    await expect(dialog.getByRole('alert')).toBeVisible();
    await expect(dialog.locator('pre')).toContainText(BAD);
    expect(await dialog.innerText()).not.toContain('rollback_');
    await expect(dialog.locator('input[type=text]')).toHaveValue('');
    await harmless(page);
  });

test('a point asks before it uses a metered network, and settings are sent', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { need: true, empty: true });
  await start(page);
  const main = page.locator('main');
  await expect(main.getByText('There are none yet.', { exact: false })).toBeVisible();
  await main.locator('header .btn').click();
  await expect(main.getByRole('alert')).toContainText('300');
  await main.getByRole('button', { name: 'Use the installed files' }).click();
  await expect(main.getByRole('alert')).toHaveCount(0);
  expect(seen.filter((s) => s.path === '/restore/points').map((s) => (JSON.parse(s.body) as { download: string }).download)).toEqual(['ask', 'no']);
  await main.getByRole('checkbox').click();
  await expect.poll(() => seen.at(-1)?.path).toBe('/actions/restore/setup');
  expect(JSON.parse(seen.at(-1)?.body ?? '{}')).toMatchObject({ target: 'light', params: { hook: 'true', keep: '20' } });
});

test('Home names what stopped working and leads to it', async ({ page }) => {
  await fake(page, []);
  await start(page, 'en', 'dark', '');
  const item = page.locator('main').getByText('Stopped working after an update:', { exact: false });
  await expect(item).toContainText(BAD);
  await page.getByRole('link', { name: 'See why, or go back' }).or(page.getByRole('button', { name: 'See why, or go back' })).first().click();
  await expect(page.locator('main .points > li').first()).toBeVisible();
  await harmless(page);
});
