// The config history page (docs/specs/plus.md C1, R5) on answers made here, so
// every string that comes from the system can be hostile. What the broker
// really answers is checked in test/itest/check.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const SNAP = ['20261223T100000.000', '20261222T100000.000'] as const;
const E = (n: number): string => n.toString(16).padStart(16, '0');
const now = Date.UTC(2026, 11, 23, 10);

const row = (n: number, path: string, cause: object, more: object = {}): object => ({ id: E(n), path, kind: 'content', type: 'f', when: now, cause, ...more });
const side = { type: 'f', mode: '0644', user: BAD, group: 'root', size: 10, mtime: now };
const diff = { lines: [{ op: ' ', a: 1, b: 1, text: 'same' }, { op: '-', a: 2, text: `old ${BAD}` }, { op: '+', b: 2, text: `new ${BAD}` }, { op: '+', b: 3, text: 'password = ********', masked: true }, { op: ' ', text: '', gap: true }] };
const detail = { id: E(1), path: `conf/${BAD}`, old: side, new: { ...side, mode: '0600', acl: [`user:${BAD}:rw-`] }, diff, cause: { kind: 'hand', uid: 1000 }, when: now };

test.use({ actionTimeout: 10_000 });

interface Seen { method: string; path: string; body: string }

/** Answers for /api/v1/config and the two actions; the rest is hearthd's. */
async function fake(page: Page, seen: Seen[], broken = false): Promise<void> {
  const answers: Record<string, unknown> = {
    status: { count: 2, first: SNAP[1], last: SNAP[0], looked: now, bytes: 1000, max_bytes: 200 << 20, etckeeper: true },
    timeline: {
      points: [
        { id: SNAP[0], time: now, since: now - 864e5, entries: 900, total: 4, changes: [row(1, `conf/${BAD}`, { kind: 'hand', uid: 1000 }), row(2, 'shadow', { kind: 'hand', uid: 1000 }, { why: 'name' }), row(3, 'x.conf', { kind: 'package', names: [BAD], owner: true }), row(4, 'y.conf', { kind: 'unknown' })] },
        { id: SNAP[1], time: now - 864e5, since: 0, entries: 900, total: 0, changes: [] },
      ],
      commits: [{ hash: 'abcdef0123456789', time: now - 1000, subject: BAD }],
    },
    change: detail,
    compare: detail,
    versions: [{ snapshot: SNAP[0], time: now, kind: 'content', cause: { kind: 'hand' } }, { snapshot: SNAP[1], time: now - 864e5, kind: 'first', cause: { kind: '' } }],
    mine: { snapshot: SNAP[0], rows: [{ id: E(1), path: `conf/${BAD}`, state: 'changed', type: 'f', package: BAD }, { id: E(5), path: BAD, state: 'own', type: 'f' }, { id: E(6), path: 'ld.so.cache', state: 'own', type: 'f', made: true }] },
    merges: [{ id: E(7), path: `${BAD}.dpkg-dist`, target: BAD, holds: 'package', mtime: now, package: BAD }],
    merge: [{ id: E(7), path: `${BAD}.dpkg-dist`, target: BAD, holds: 'package', mtime: now, package: BAD, detail }],
    undo: { hash: 'a'.repeat(64), steps: [{ ...detail, op: 'write' }], left: [{ id: E(2), path: `shadow${BAD}`, reason: 'content', why: 'name' }], checks: [`visudo ${BAD}`], units: [{ name: 'demo.service' }] },
    search: { hits: [{ id: E(1), path: `conf/${BAD}`, text: BAD, from: SNAP[0], cause: { kind: 'package', names: [BAD] } }], more: true },
    refresh: { count: 2, last: SNAP[0], bytes: 1000, max_bytes: 200 << 20, etckeeper: false },
    [`shipped/${E(1)}`]: { package: BAD, version: '1.0', downloaded: true, diff, masked: 1 },
  };
  answers['merge-plan'] = answers.undo;
  await page.route('**/api/v1/config/**', (r) => {
    const u = new URL(r.request().url());
    seen.push({ method: r.request().method(), path: u.pathname + u.search, body: r.request().postData() ?? '' });
    return r.fulfill({ json: answers[u.pathname.replace('/api/v1/config/', '')] ?? {} });
  });
  await page.route(/\/api\/v1\/actions\/(config|unit)\//, (r) => {
    const body = r.request().postData() ?? '';
    seen.push({ method: 'POST', path: new URL(r.request().url()).pathname, body });
    if (body.includes('"preview":true')) return r.fulfill({ json: { summary: '', items: [{ id: E(1), name: BAD }], blocked: [], risk: 'destructive', token: 'tok' } });
    if (broken && r.request().url().includes('/config/')) return r.fulfill({ status: 409, json: { error: `check_failed\nvisudo -c\n${BAD}: syntax error` } });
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
  await page.goto(`${origin}/#/config`);
  await page.reload();
}
const harmless = async (page: Page): Promise<void> => {
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"]').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar'])
    test(`every tab shows hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      await fake(page, []);
      await start(page, lang, theme);
      const main = page.locator('main');
      const ok = async (): Promise<void> => {
        await harmless(page);
        expect(await violations(page)).toEqual([]);
      };
      await expect(main).toContainText(BAD); // the commit, the package, the file
      await main.getByRole('button', { name: `/etc/conf/${BAD}` }).click();
      const panel = main.locator('section.panel');
      await expect(panel).toContainText(`new ${BAD}`);
      await expect(panel).toContainText(lang === 'ar' ? 'مخفي' : 'masked: this line may hold a secret');
      await expect(panel).toContainText(`user:${BAD}:rw-`);
      await panel.getByRole('checkbox').check(); // side by side
      await expect(panel.locator('table')).toContainText(`old ${BAD}`);
      await ok();
      const tabs = main.getByRole('group', { name: lang === 'ar' ? 'سجل الإعدادات' : 'Config history', exact: true }).getByRole('button');
      await tabs.nth(1).click();
      await expect(main).toContainText(`/etc/${BAD}`);
      await expect(main).not.toContainText('ld.so.cache');
      await main.getByRole('button', { name: `/etc/conf/${BAD}` }).click();
      await expect(panel).toContainText(`${BAD} 1.0`);
      await ok();
      await tabs.nth(2).click();
      await main.locator('li.merge button').first().click();
      await expect(main.locator('li.merge')).toContainText(`new ${BAD}`);
      await main.getByRole('searchbox').fill('anything');
      await main.getByRole('searchbox').press('Enter');
      await expect(main.locator('#ch-hits')).toBeVisible();
      await ok();
      await main.locator('li.merge button').nth(2).click();
      await expect(page.locator('dialog[open]')).toContainText(`visudo ${BAD}`);
      await ok();
    });

test('it is reached by clicking, and a search is in no address', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen);
  await start(page);
  await page.goto(`${origin}/#/`);
  await page.getByRole('link', { name: 'Config history' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Config history');
  await page.getByRole('searchbox').last().fill('PermitRootLogin');
  await page.getByRole('searchbox').last().press('Enter');
  await expect(page.locator('#ch-hits')).toBeVisible();
  const s = seen.find((x) => x.path.endsWith('/search'));
  expect(s?.method).toBe('POST');
  expect(seen.some((x) => x.path.includes('PermitRootLogin'))).toBe(false);
  await page.getByRole('button', { name: 'Look now' }).click();
  await expect.poll(() => seen.some((x) => x.path.endsWith('/refresh'))).toBe(true);
});

test('an undo is previewed, sends ids only, and reloads nothing by itself', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen);
  await start(page);
  await page.getByRole('button', { name: 'Undo these 2' }).click();
  const dialog = page.getByRole('dialog', { name: 'Undo changes in /etc' });
  await expect(dialog).toContainText(`new ${BAD}`);
  await expect(dialog).toContainText('this kind of file holds secrets');
  expect(seen.some((x) => x.path.includes('/actions/'))).toBe(false);
  await dialog.getByRole('button', { name: 'Write 1' }).click();
  const done = page.getByRole('dialog', { name: 'Written' });
  await expect(done).toContainText('demo.service');
  const sent = seen.filter((x) => x.path.endsWith('/actions/config/undo')).map((x) => JSON.parse(x.body) as { target: string; params: Record<string, string>; token?: string });
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual({ target: SNAP[0], params: { side: 'old', entries: `${E(1)},${E(2)}`, hash: 'a'.repeat(64) }, token: 'tok' });
  expect(seen.some((x) => x.path.includes('/actions/unit/'))).toBe(false);
  await done.getByRole('button', { name: 'Reload demo.service' }).click();
  await page.getByRole('dialog', { name: 'Reload demo.service' }).getByRole('button', { name: 'Reload', exact: true }).click();
  await expect(done).toContainText('Reloaded');
  await harmless(page);
});

test('an undo that a check refuses says why and can be closed by keyboard', async ({ page }) => {
  await fake(page, [], true);
  await start(page);
  await page.getByRole('button', { name: 'Undo these 2' }).click();
  const dialog = page.getByRole('dialog', { name: 'Undo changes in /etc' });
  await dialog.getByRole('button', { name: 'Write 1' }).click();
  await expect(dialog.getByRole('alert')).toContainText('Nothing was written. visudo -c refused the result:');
  await expect(dialog.getByRole('alert')).toContainText(`${BAD}: syntax error`);
  expect(await violations(page)).toEqual([]);
  await harmless(page);
  await page.keyboard.press('Escape');
  await expect(dialog).toBeHidden();
});
