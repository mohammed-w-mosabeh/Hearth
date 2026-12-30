// Backups of the user's files (docs/specs/plus.md C4, R9) on answers made
// here, so that every path, name and error can be hostile. Real runs are in
// test/itest/backups.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const DAY = 86_400_000;
const PASSWORD = 'abcd-efgh-jkmn-pqrs';
const CODES = ['inside', 'source', 'empty', 'disk', 'cut', 'same', 'no_place', 'tidy', 'no_repo', 'locked', 'password', 'full', 'host_key', 'denied', 'offline', 'damaged', 'missing', 'stopped', 'never heard of'];

test.use({ actionTimeout: 10_000 });

const plan = { id: '', name: '', folders: ['/home/me'], skip: [], target: { kind: '' }, when: 'daily', hour: 12, metered: false, leave_out: true, keep: { daily: 7, weekly: 4, monthly: 12 }, weeks: 8, same: false };
const run = (n: number, more: object = {}): object => ({
  id: n + 1, started: now - n * DAY, ended: now - n * DAY + 60_000, result: 'ok', code: '', detail: '', files: 1200, new: 3, changed: 5, gone: 1, bytes: 5e9, added: 4e6, unread: [], unread_count: 0, pruned: true, unusual: false, ...more,
});
const backup = (more: object = {}): object => ({
  ...plan, id: 'b0123456789ab', name: BAD, target: { kind: 'sftp', host: 'nas', user: 'me', path: 'b' }, ready_at: now - 9 * DAY, kit_at: now - 9 * DAY, kit_where: 'here', last_ok: now - DAY, next: now + DAY, waits: '', place: `me@nas:${BAD}`,
  trouble: [{ kind: 'failed', severity: 'crit', code: 'offline' }, { kind: 'unusual', severity: 'crit', since: now }, { kind: 'kit_inside', severity: 'warn' }],
  runs: [run(0, { result: 'failed', code: 'denied', detail: BAD }), run(1, { result: 'partial', code: 'partial', unread_count: 2, unread: [{ path: `/home/${BAD}`, why: BAD }] }), run(2, { unusual: true, pruned: false }), run(3), run(4), run(5), run(6)], tests: [], proven: 0, round: { done: 0, of: 56 }, ...more,
});
const look = {
  time: now, bytes: 5e10, saved: 6e10, remote: [`/home/me/${BAD}`], kits: [], unread: 2,
  parts: [{ path: '/home/me', bytes: 1e6, left: 0, off: false }, { path: `/home/me/${BAD}`, bytes: 4e10, left: 1e9, off: false }],
  left: ['cache', 'rebuilt', 'trash', 'vm', 'apps', 'containers', 'chosen'].map((why) => ({ why, bytes: 1e9, count: 9, examples: [`/home/me/${BAD}`] })),
};
const place = { exists: false, same: [], unknown: false, inside: false, network: false, free: 1e12, fs: 'ext4', writable: true };

interface Seen { path: string; body: string }
interface Opts { backups?: object[]; place?: object; init?: object; job?: object; restic?: boolean }

async function fake(page: Page, seen: Seen[], o: Opts = {}): Promise<void> {
  let list = o.backups ?? [];
  await page.route(/\/api\/v1\/(backups|actions\/(backup|package))(\/|\?|$)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const body = r.request().postData() ?? '';
    const post = r.request().method() === 'POST';
    if (post) seen.push({ path, body });
    if (path === '/backups' && post) {
      list = [backup({ ...(JSON.parse(body) as { plan: object }).plan, id: 'b0123456789ab', ready_at: 0, kit_at: 0, runs: [], trouble: [], last_ok: 0 })];
      return r.fulfill({ json: { id: 'b0123456789ab' } });
    }
    if (path === '/backups') return r.fulfill({ json: { backups: list, defaults: plan, home: '/home/me', restic: o.restic ?? true, rclone: true, ...(o.job ? { job: o.job } : {}) } });
    if (path === '/backups/system') return r.fulfill({ json: { plan: null, place: '', runs: [], tests: [], stored: [], last_ok: 0, proven: 0, round: { done: 0, of: 56 }, trouble: [], busy: false } });
    if (path === '/backups/attention') return r.fulfill({ json: { items: [{ backup: 'b', name: BAD, kind: 'failed', severity: 'crit' }] } });
    if (path === '/backups/disks') return r.fulfill({ json: [{ uuid: 'ABCD-1234', label: BAD, model: '', fs: 'ntfs', size: 1e12, at: '', removable: true }] });
    if (path === '/backups/remotes') return r.fulfill({ json: [BAD] });
    if (path === '/backups/ended/look') return r.fulfill({ json: { answer: { code: '', detail: '', look } } });
    if (path === '/backups/ended/place') return r.fulfill({ json: { answer: { code: '', detail: '', place: { ...place, ...o.place } } } });
    if (path === '/backups/ended/init') {
      if (!o.init) list = list.map((b) => ({ ...b, ready_at: now }));
      return r.fulfill({ json: { answer: { code: '', detail: '', ...o.init } } });
    }
    if (path.endsWith('/kit')) return r.fulfill({ json: { name: 'kit.txt', where: BAD, password: PASSWORD, commands: [], also: '', text: `Password: ${PASSWORD}\n${BAD}\n` } });
    if (path.endsWith('/look')) return r.fulfill({ json: look });
    if (body.includes('"preview":true')) return r.fulfill({ json: { summary: BAD, items: [{ id: BAD, name: BAD, detail: BAD }], blocked: [], risk: 'destructive', token: 'tok', confirm: 'FORGET' } });
    return r.fulfill({ json: { done: 1, failed: [], blocked: [], ok: true } });
  });
}

async function start(page: Page, lang = 'en', theme = 'dark', at = 'backups'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/${at}`);
  await page.reload();
}
const fine = async (page: Page): Promise<void> => {
  const main = page.locator('main');
  expect(await main.innerText()).not.toMatch(/\bfb\.[a-z]/); // every text has its string
  expect(await violations(page)).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"]').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar']) {
    test(`backups and their runs show hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen, { backups: [backup()], job: { do: 'run', backup: 'b0123456789ab', since: now, progress: { phase: 'save', files: 5, percent: 40, bytes: 4e8, total: 1e9, left: 90 } } });
      await start(page, lang, theme);
      const main = page.locator('main');
      await expect(main.locator('.trouble')).toHaveCount(3);
      await expect(main.locator('progress')).toHaveCount(1);
      await main.locator('.runs button[aria-expanded]').first().click();
      await expect(main.locator('.runs pre')).toHaveText(BAD);
      await fine(page);
      await main.locator('.runs button[aria-expanded]').nth(1).click();
      await expect(main.locator('.unread li')).toHaveCount(1);
      await main.locator('.trouble').nth(1).getByRole('button').click();
      await expect.poll(() => seen.some((s) => s.path === '/actions/backup/clear')).toBe(true);
      await fine(page);
    });

    test(`a backup is set up in one page, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen, { place: { same: ['sda'] } });
      await start(page, lang, theme);
      const main = page.locator('main');
      await main.locator('.card').first().getByRole('button').click();
      await expect(main.locator('.parts li')).toHaveCount(2);
      await main.locator('details summary').first().click();
      await main.locator('.parts input').uncheck();
      await main.locator('#fb-uuid').selectOption('ABCD-1234');
      await fine(page);
      const go = main.locator('button[type=submit]');
      await go.click();
      const warning = main.locator('.danger');
      await expect(warning).toContainText('sda');
      await expect(go).toBeDisabled(); // not on the same disk without a yes
      await fine(page);
      await warning.getByRole('checkbox').check();
      await go.click();
      await expect(main.locator('pre')).toContainText(PASSWORD);
      await fine(page);
      const saved = JSON.parse(seen.filter((s) => s.path === '/backups').at(-1)?.body ?? '{}') as { plan: object };
      expect(saved.plan).toMatchObject({ same: true, skip: [`/home/me/${BAD}`], target: { kind: 'disk', uuid: 'ABCD-1234', path: 'hearth-backup' }, folders: ['/home/me'] });
      await page.emulateMedia({ media: 'print' });
      await expect(page.locator('form')).toBeHidden();
      await expect(main.locator('pre')).toBeVisible();
      await page.emulateMedia({ media: 'screen' });
      await main.locator('input[value=paper]').check();
      await main.locator('#fb-tail').fill('jkmn pqrs');
      await main.locator('button[type=submit]').click();
      await expect.poll(() => seen.find((s) => s.path.endsWith('/kit/saved'))?.body).toBe('{"tail":"jkmn pqrs","where":"paper"}');
      await expect(main.locator('pre')).toHaveCount(0);
    });
  }

test('every kind of place asks for what it needs', async ({ page }) => {
  await fake(page, []);
  await start(page);
  const main = page.locator('main');
  await main.locator('.card').first().getByRole('button').click();
  for (const [kind, ids] of Object.entries({ folder: ['path'], sftp: ['host', 'user', 'port', 'path'], s3: ['url', 'bucket', 'region', 'path', 'id', 'secret'], b2: ['bucket', 'path', 'id', 'secret'], rest: ['url', 'id', 'secret'], rclone: ['remote', 'path'] })) {
    await main.locator('#fb-kind').selectOption(kind);
    for (const id of ids) await expect(main.locator(`#fb-${id}`), kind).toBeVisible();
    await expect(main.locator('input[value=plugged]')).toHaveCount(0);
    await fine(page);
  }
  await main.locator('#fb-kind').selectOption('rest');
  await main.locator('#fb-url').fill('http://nas:8000');
  await expect(main).toContainText('This address is not encrypted');
});

test('every reason has words, and an old backup asks for its password', async ({ page }) => {
  await fake(page, [], { backups: CODES.map((code, i) => backup({ id: `b${String(i).padStart(12, '0')}`, trouble: [{ kind: 'failed', severity: 'warn', code }], runs: [run(0, { result: 'failed', code })] })) });
  await start(page);
  await expect(page.locator('main .trouble')).toHaveCount(CODES.length);
  await fine(page);
});

test('a place with a backup asks for its password', async ({ page }) => {
  await fake(page, [], { place: { exists: true } });
  await start(page);
  const main = page.locator('main');
  await main.locator('.card').first().getByRole('button').click();
  await main.locator('#fb-uuid').selectOption('ABCD-1234');
  await main.locator('button[type=submit]').click();
  await expect(main.locator('#fb-pw')).toBeVisible();
  await fine(page);
});

test('forgetting a backup needs the word, and restic is offered when it is missing', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { backups: [backup({ trouble: [], waits: 'metered' })], restic: false });
  await start(page);
  const main = page.locator('main');
  await main.locator('.foot button').last().click();
  const dialog = page.locator('dialog[open]');
  const go = dialog.getByRole('button', { name: 'Forget' });
  await expect(go).toBeDisabled();
  await dialog.locator('input').fill('FORGET');
  await go.click();
  await expect.poll(() => seen.some((s) => s.path === '/actions/backup/forget' && s.body.includes('"confirm":"FORGET"'))).toBe(true);
  await main.locator('.foot button').nth(-3).click();
  await expect(main.getByRole('button', { name: 'Install restic' })).toBeVisible();
  await expect(main.locator('button[type=submit]')).toBeDisabled();
});

test('Home says when a backup needs the user', async ({ page }) => {
  await fake(page, []);
  await start(page, 'en', 'dark', '');
  await expect(page.getByText(`The backup “${BAD}” needs you`)).toBeVisible();
  await fine(page);
});
