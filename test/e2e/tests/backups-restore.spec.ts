// Tests, browsing, restoring and the system's own backup (docs/specs/plus.md
// C4, R10) on answers made here, so that every path and name can be hostile.
// Real ones are in test/itest/proof.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const DAY = 86_400_000;
const PASSWORD = 'abcd-efgh-jkmn-pqrs';
const ID = 'b0123456789ab';
const SNAP = 'a'.repeat(64);

test.use({ actionTimeout: 10_000 });

const bad = ['missing', 'differs', 'mode', 'unread', 'content'].map((what) => ({ path: `/home/me/${what}/${BAD}`, what, run: now }));
const tests = [
  { id: 6, kind: 'sample', started: now, ended: now + 5000, result: 'failed', code: 'files', detail: BAD, run: now, files: 30, bytes: 1e6, bad, bad_count: 9, ill: null },
  { id: 5, kind: 'data', started: now, ended: now, result: 'ok', code: '', detail: '', slice: 3, of: 56, files: 0, bytes: 0, bad: null, bad_count: 0, ill: null },
  { id: 4, kind: 'structure', started: now, ended: now, result: 'not_run', code: 'disk', detail: BAD, files: 0, bytes: 0, bad: null, bad_count: 0, ill: null },
  { id: 3, kind: 'rehearsal', started: now - DAY, ended: now - DAY + 90_000, result: 'ok', code: '', detail: '', files: 1200, bytes: 5e9, bad: null, bad_count: 0, ill: null, dir: `/home/me/${BAD}` },
  { id: 2, kind: 'structure', started: now - DAY, ended: now, result: 'failed', code: 'damaged', detail: BAD, files: 0, bytes: 0, bad: null, bad_count: 0, ill: null },
];
const run = { id: 1, started: now - DAY, ended: now, result: 'ok', code: '', detail: '', files: 1200, new: 3, changed: 5, gone: 1, bytes: 5e9, added: 4e6, unread: [], unread_count: 0, pruned: true, unusual: false };
const plan = { id: ID, name: BAD, folders: ['/home/me'], skip: [], target: { kind: 'sftp', host: 'nas', user: 'me', path: 'b' }, when: 'daily', hour: 12, metered: false, leave_out: true, keep: { daily: 7, weekly: 4, monthly: 12 }, weeks: 8, same: false };
const backup = (more: object = {}): object => ({ ...plan, ready_at: 1, kit_at: 1, kit_where: 'paper', last_ok: now - DAY, next: now + DAY, waits: '', place: BAD, trouble: [], runs: [run], tests, proven: now - 2 * DAY, round: { done: 3, of: 56 }, ...more });
const nodes = [
  { path: `/home/me/${BAD}`, name: BAD, type: 'dir', size: 0, mtime: new Date(now).toISOString() },
  { path: '/home/me/note.txt', name: 'note.txt', type: 'file', size: 12, mtime: new Date(now).toISOString() },
  { path: `/home/me/${BAD}.png`, name: `${BAD}.png`, type: 'file', size: 12, mtime: new Date(now).toISOString() },
];
const system = (more: object = {}): object => ({
  plan: { target: { kind: 's3', url: 'https://s3.example.org', bucket: 'box', path: 'hearth-system-backup' }, when: 'daily', metered: false, same: false, host: 'box', ready_at: 1, kit_at: 1 },
  place: BAD, runs: [{ ...run, result: 'failed', code: 'denied', detail: BAD }, run], tests, last_ok: now - DAY, proven: now - DAY, round: { done: 1, of: 56 }, busy: false,
  stored: [{ snapshot: SNAP, time: now - DAY, host: BAD, archives: [{ app: BAD, file: '20261201T100000Z.tar.zst', size: 5e6 }] }],
  trouble: [{ kind: 'broken', severity: 'crit', code: 'files', test: tests[0] }, { kind: 'failed', severity: 'warn', code: 'denied' }, { kind: 'unusual', severity: 'crit', since: now }], ...more,
});

interface Seen { path: string; body: string }
interface Opts { backup?: object; system?: object; setup?: object[]; status?: number }

async function fake(page: Page, seen: Seen[], o: Opts = {}): Promise<void> {
  const setup = [...(o.setup ?? [])];
  let sys = o.system ?? system({ plan: null });
  await page.route(/\/api\/v1\/(backups|actions\/(backup|sysbackup))(\/|\?|$)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const body = r.request().postData() ?? '';
    const post = r.request().method() === 'POST';
    if (post) seen.push({ path, body });
    if (path === '/backups/system' && post) {
      const answer = setup.shift() ?? { code: '', detail: '' };
      if ((answer as { code: string }).code === '') sys = system({ plan: { target: { kind: 'disk', uuid: 'ABCD-1234' }, when: 'daily', ready_at: 1, kit_at: 0 }, runs: [], tests: [], stored: [], last_ok: 0, proven: 0, trouble: [{ kind: 'kit_missing', severity: 'warn' }] });
      return r.fulfill({ json: answer });
    }
    if (path === '/backups/system') return o.status ? r.fulfill({ status: o.status, json: { error: 'not_member', code: 'not_member' } }) : r.fulfill({ json: sys });
    if (path === '/backups') return r.fulfill({ json: { backups: [backup(o.backup)], defaults: plan, home: '/home/me', restic: true, rclone: true } });
    if (path === '/backups/disks') return r.fulfill({ json: [{ uuid: 'ABCD-1234', label: BAD, model: '', fs: 'ext4', size: 1e12, at: '', removable: true }] });
    if (path.startsWith('/backups/ended/')) {
      const answers: Record<string, object> = {
        runs: { runs: [{ snapshot: SNAP, time: now, host: BAD, paths: ['/home/me'], files: 3, bytes: 9 }] },
        list: { found: { nodes, more: true } },
        find: { found: { nodes: nodes.map((n) => ({ ...n, snapshot: SNAP })), more: false } },
        peek: { peek: { kind: 'text', text: BAD, more: true } },
        size: { size: { files: 3, bytes: 9, free: 1e12, there: [`/home/me/${BAD}`] } },
        restore: { restored: { dir: `/home/me/${BAD}`, files: 3, bytes: 9, done: [`/home/me/${BAD}`], trashed: [`/home/me/${BAD}`], bad, bad_count: 5 } },
      };
      return r.fulfill({ json: { sized: 'tok', answer: { code: '', detail: '', ...answers[path.split('/').at(-1) ?? ''] } } });
    }
    if (path.endsWith('/kit')) return r.fulfill({ json: { name: 'kit.txt', where: BAD, password: PASSWORD, commands: [], also: '', text: `Password: ${PASSWORD}\n${BAD}\n` } });
    if (body.includes('"preview":true')) return r.fulfill({ json: { summary: BAD, items: [{ id: BAD, name: BAD, detail: BAD }], blocked: [], risk: 'destructive', token: 'tok', confirm: 'YES' } });
    return r.fulfill({ json: { done: 1, failed: [], blocked: [], ok: true } });
  });
}

async function start(page: Page, lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/backups`);
  await page.reload();
}
const fine = async (page: Page): Promise<void> => {
  expect(await page.locator('main').innerText()).not.toMatch(/\bfb\.[a-z]/); // every text has its string
  expect(await violations(page)).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"]').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar']) {
    test(`what is proven leads, and tests show hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen, { backup: { trouble: [{ kind: 'broken', severity: 'crit', code: 'files', test: tests[0] }, { kind: 'ill', severity: 'warn', test: { ...tests[0], ill: bad } }] } });
      await start(page, lang, theme);
      const card = page.locator('main .card').first();
      await expect(card.getByTestId('proven')).toBeVisible();
      await expect(card.locator('.trouble').first()).toContainText(BAD);
      await card.locator('details summary').first().click();
      await expect(card.locator('details > ul > li')).toHaveCount(5);
      await expect(card.locator('details')).toContainText(BAD);
      await fine(page);
      await card.locator('.trouble').first().getByRole('button').click(); // repair
      await page.locator('dialog[open] input').fill('YES');
      await fine(page);
      await page.locator('dialog[open] button').last().click();
      await expect.poll(() => seen.some((s) => s.path === '/actions/backup/mend' && s.body.includes('"token":"tok"'))).toBe(true);
    });

    test(`the system's backup shows hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen, { system: system({ answer: { do: 'restore', at: now, code: 'no_room', detail: BAD } }) });
      await start(page, lang, theme);
      const card = page.getByTestId('system-backup');
      await expect(card.getByTestId('system-proven')).toBeVisible();
      await expect(card.locator('.trouble')).toHaveCount(3);
      for (const s of await card.locator('details > summary').all()) await s.click();
      await expect(card.locator('select option')).toHaveCount(1);
      await expect(card).toContainText('20261201T100000Z.tar.zst');
      await fine(page);
      await card.locator('details').last().getByRole('button').click(); // bring the archives back
      await page.locator('dialog[open] input').fill('YES');
      await page.locator('dialog[open] button').last().click();
      await expect.poll(() => seen.find((s) => s.path === '/actions/sysbackup/restore' && s.body.includes('"token":"tok"'))?.body ?? '').toContain(SNAP);
    });

    test(`the system's backup is set up, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen, { setup: [{ code: 'same', detail: 'sda' }, { code: 'password', detail: BAD }] });
      await start(page, lang, theme);
      const main = page.locator('main');
      await main.getByTestId('system-backup').getByRole('button').click();
      await main.locator('#fs-uuid').selectOption('ABCD-1234');
      await fine(page);
      const go = main.locator('button[type=submit]');
      await go.click();
      await expect(main.locator('.danger')).toContainText('sda');
      await expect(go).toBeDisabled(); // not on the same disk without a yes
      await main.locator('.danger input').check();
      await go.click();
      await expect(main.locator('#fs-pw')).toBeVisible(); // one is there already
      await fine(page);
      await main.locator('#fs-pw').fill('its-password');
      await go.click();
      await expect(main.getByTestId('system-backup').locator('.trouble')).toHaveCount(1);
      const sent = seen.filter((s) => s.path === '/backups/system').map((s) => JSON.parse(s.body) as object);
      expect(sent).toHaveLength(3);
      expect(sent[2]).toEqual({ target: { kind: 'disk', uuid: 'ABCD-1234' }, when: 'daily', metered: false, same: true, keys: { id: '', secret: '' }, password: 'its-password' });
      await main.getByTestId('system-backup').locator('.trouble').getByRole('button').click();
      await expect(main.locator('pre')).toContainText(PASSWORD);
      await fine(page);
      await main.locator('input[value=paper]').check();
      await main.locator('#fb-tail').fill('jkmn pqrs');
      await main.locator('button[type=submit]').click();
      await expect.poll(() => seen.find((s) => s.path === '/backups/system/kit/saved')?.body).toBe('{"tail":"jkmn pqrs"}');
    });

    test(`files are found, looked at and restored, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen);
      await start(page, lang, theme);
      const main = page.locator('main');
      await main.locator('.foot button').first().click();
      await expect(main).toContainText('note.txt');
      await expect(main).toContainText(BAD);
      await fine(page);
      await main.locator('input[type=search]').fill(BAD);
      await main.locator('input[type=search]').press('Enter');
      await expect.poll(() => seen.some((s) => s.path.endsWith('/find') && s.body.includes('onerror'))).toBe(true);
      const hits = main.locator('.hits li');
      await expect(hits).toHaveCount(3);
      await hits.nth(1).getByRole('button').first().click(); // look at it
      await expect(main.locator('pre')).toHaveText(BAD);
      await fine(page);
      await hits.nth(1).getByRole('button').last().click(); // restore it to a new folder
      const form = main.locator('form.card');
      await form.locator('#fb-to').fill('/home/me/back');
      await form.locator('button[type=submit]').click();
      await expect(form).toContainText(BAD); // what is there already
      await fine(page);
      await form.locator('.btn.primary').click();
      await expect(main.getByTestId('restored')).toContainText(BAD);
      expect(JSON.parse(seen.find((s) => s.path.endsWith('/size'))?.body ?? '{}')).toMatchObject({ snapshot: SNAP, paths: ['/home/me/note.txt'], to: '/home/me/back' });
      expect(seen.find((s) => s.path === '/actions/backup/restore')?.body).toContain('"ask":"tok"');
      await fine(page);
      await hits.nth(1).getByRole('button').last().click(); // in place needs the typed word
      await form.locator('input[type=radio]').last().check();
      await form.locator('button[type=submit]').click();
      await form.locator('.btn.primary').click();
      await fine(page);
      await expect(page.locator('dialog[open] button').last()).toBeDisabled();
      await page.locator('dialog[open] input').fill('YES');
      await page.locator('dialog[open] button').last().click();
      await expect.poll(() => seen.some((s) => s.path === '/actions/backup/replace' && s.body.includes('"confirm":"YES"'))).toBe(true);
    });
  }

test('S3 and REST ask for their keys, and a user outside the group learns why', async ({ page }) => {
  await fake(page, []);
  await start(page);
  const main = page.locator('main');
  await main.getByTestId('system-backup').getByRole('button').click();
  for (const [kind, ids] of Object.entries({ s3: ['url', 'bucket', 'region', 'id', 'secret'], rest: ['url', 'id', 'secret'] })) {
    await main.locator('#fs-kind').selectOption(kind);
    for (const id of ids) await expect(main.locator(`#fs-${id}`), kind).toBeVisible();
    await expect(main.locator('#fs-path')).toHaveCount(0); // root makes no folder that a page names
    await fine(page);
  }
  await page.unrouteAll();
  await fake(page, [], { status: 403 });
  await page.reload();
  await expect(main.getByTestId('system-backup')).toContainText('group hearth');
  await fine(page);
});
