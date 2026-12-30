// Full restore points (docs/specs/plus.md C3 level 2, R8) on answers made here,
// so that every path, package and name can be hostile. The points themselves
// are checked in test/itest/fullpoints.sh and test/vm/tests/full.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const ID = '20261223T101010Z-abc123';
const HASH = 'a'.repeat(64);
const RISKS = ['container_system_folder', 'not_in_snapshot', 'unknown_disk', 'bind_left_out', 'bind_included', 'same_disk', 'encrypted_place', 'unreadable'];
const NEVER = ['zfs', 'systemd_boot', 'no_grub', 'no_place', 'filesystem'];
const REFUSED = ['gone', 'no_kernel', 'kernel_modules', 'space', 'damaged', 'not_set_up'];

test.use({ actionTimeout: 10_000 });

const settings = { on: true, auto: true, place: 'ab-1', keep: 5, provider: 'copy' };
const card = { system: `Debian ${BAD}`, model: BAD, uefi: true, hidden: true, seconds: 0, root_locked: true, beside: `/home/${BAD}/hearth-rescue` };
const full = (n: number): object => ({
  id: n === 0 ? ID : `20261222T10101${n}Z-abc123`, time: now - n * 86_400_000, trigger: ['update', 'manual', 'hook'][n % 3], provider: n === 2 ? 'snapper' : 'copy', adopted: n === 2, note: BAD, packages: 2000, kernel: BAD,
  bytes: 5e9, written: 1e8, pinned: n === 1, kept: false, after: n === 0 ? { time: now, health: { time: now, ok: false, trouble: null } } : undefined,
});
const list = (more: object = {}): object => ({ points: [0, 1, 2].map(full), settings, card, menu: true, restart: false, ...more });
const ready = (more: object = {}): object => ({
  provider: 'copy', why: 'copy', missing: '', place: 'ab-1', first: 5e9, later: 3e8, after: 4e10, fits: true, rescue: false, settings: { ...settings, on: false, auto: false }, left: [BAD], skip: [`var/${BAD}/*`],
  places: [{ id: 'ab-1', at: `/home/${BAD}`, fs: 'ext4', free: 5e10, total: 1e11, root: false }, { id: 'cd-2', at: '/', fs: 'ext4', free: 1e10, total: 2e10, root: true }],
  parts: [{ path: '', bind: false, include: true, size: 4e9, files: 1 }, { path: 'opt', bind: true, include: true, from: BAD, size: 1e9, files: 1 }, { path: 'var/lib/flatpak', bind: true, include: false, size: 1e9, files: 1 }],
  docker: { roots: [BAD], mounts: ['srv/x'], risky: [] }, risks: RISKS.map((kind) => ({ kind, path: BAD, size: 1 })), ...more,
});
const preview = (more: object = {}): object => ({
  blocked: '', detail: '', write: 1200, delete: 30, bytes: 5e8, need: 1, accounts: true, kernel: BAD, running: 'x', boot_stays: true, unfinished: false, hash: HASH, folders: [`var/lib/${BAD}`],
  packages: [{ name: BAD, now: '2', then: '1' }, { name: 'added', now: BAD, then: '' }], config: ['write', 'rights', 'delete'].map((d) => ({ path: `etc/${BAD}${d}`, do: d })), ...more,
});

interface Seen { path: string; body: string }

async function fake(page: Page, seen: Seen[], opts: { list?: object; ready?: object; preview?: object; fail?: string } = {}): Promise<void> {
  await page.route(/\/api\/v1\/(restore|actions\/(restore|package|power))(\/|\?|$)/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const body = r.request().postData() ?? '';
    if (r.request().method() === 'POST') seen.push({ path, body });
    if (path === '/restore') return r.fulfill({ json: { points: [], settings: { hook: false, keep: 20 }, used: 0, free: 1e10, total: 1e11, open: false } });
    if (path === '/restore/attention') return r.fulfill({ json: { trouble: [], cut: true } });
    if (path === '/restore/full') return r.fulfill({ json: list(opts.list) });
    if (path === '/restore/full/ready') return r.fulfill({ json: ready(opts.ready) });
    if (path.endsWith('/preview')) return r.fulfill({ json: preview(opts.preview) });
    if (body.includes('"preview":true')) return r.fulfill({ json: { summary: BAD, items: [{ id: BAD, name: BAD }], blocked: [], risk: 'destructive', token: 'tok' } });
    if (opts.fail && path === '/actions/restore/full-rollback') return r.fulfill({ status: 409, json: { error: `full_${opts.fail}\n${BAD}` } });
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
const worded = async (text: Promise<string>): Promise<void> => expect(await text).not.toMatch(/\br[fp]\.[a-z]/); // every text has its string

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar']) {
    test(`full points, their check and a rollback show hostile strings as text, ${theme}, ${lang}`, async ({ page }) => {
      const seen: Seen[] = [];
      await fake(page, seen);
      await start(page, lang, theme);
      const main = page.locator('main');
      await expect(main.locator('.points > li')).toHaveCount(3);
      await worded(main.innerText());
      expect(await violations(page)).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);

      const section = main.locator('section[aria-labelledby=rf-title]');
      await section.locator('> .row').last().getByRole('button').last().click();
      let dialog = page.locator('dialog[open]');
      await expect(dialog.locator('.refused li')).toHaveCount(RISKS.length);
      await dialog.locator('details summary').click();
      await worded(dialog.innerText());
      expect(await violations(page)).toEqual([]);
      await dialog.locator('fieldset').nth(1).getByRole('checkbox').nth(1).check();
      await expect.poll(() => seen.filter((s) => s.path === '/restore/full/ready').length).toBe(2);
      await dialog.locator('button[type=submit]').click();
      await expect(dialog).toHaveCount(0);
      expect(JSON.parse(seen.find((s) => s.path === '/actions/restore/full-setup')?.body ?? '{}')).toMatchObject({ target: 'full', params: { on: 'true', auto: 'true', keep: '5', place: 'ab-1' } });

      await main.locator('.points > li').first().getByRole('button').first().click();
      dialog = page.locator('dialog[open]');
      await expect(dialog.locator('h3')).toHaveCount(3);
      await worded(dialog.innerText());
      expect(await violations(page)).toEqual([]);
      const go = dialog.locator('button[type=submit]');
      await expect(go).toBeDisabled();
      await dialog.locator('input[type=text]').fill('RESTORE');
      await go.click();
      await expect(dialog).toHaveCount(0);
      expect(seen.filter((s) => s.path === '/actions/restore/full-rollback').map((s) => JSON.parse(s.body) as object)).toEqual([
        { target: ID, params: { hash: HASH }, preview: true }, { target: ID, params: { hash: HASH }, token: 'tok', confirm: 'RESTORE' }]);
      await harmless(page);
    });

    test(`the rescue card is whole, ${theme}, ${lang}`, async ({ page }) => {
      await fake(page, []);
      await start(page, lang, theme, 'restore?q=card');
      const article = page.locator('article');
      await expect(article.locator('table tr')).toHaveCount(7);
      await expect(article.locator('ul li')).toHaveCount(3);
      await expect(article).toContainText(card.beside);
      await worded(page.locator('main').innerText());
      expect(await violations(page)).toEqual([]);
      await page.emulateMedia({ media: 'print' });
      await expect(page.getByRole('navigation').first()).toBeHidden();
      await expect(article).toBeVisible();
      await harmless(page);
    });
  }

for (const why of NEVER)
  test(`where full points are not possible (${why}) it says why`, async ({ page }) => {
    await fake(page, [], { list: { points: [], settings: { ...settings, on: false } }, ready: { provider: '', why, places: null, parts: null, risks: null, docker: { roots: null, mounts: null, risky: null } } });
    await start(page);
    await page.locator('section[aria-labelledby=rf-title]').getByRole('button').click();
    const dialog = page.locator('dialog[open]');
    await expect(dialog).toContainText('Not possible here');
    await expect(dialog.locator('button[type=submit]')).toHaveCount(0);
    await worded(dialog.innerText());
  });

test('snapper is installed through the usual question', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { ready: { provider: 'snapper', why: 'btrfs', missing: 'snapper' } });
  await start(page);
  await page.locator('section[aria-labelledby=rf-title] > .row').getByRole('button').last().click();
  await page.locator('dialog[open]').getByRole('button', { name: 'Install snapper' }).click();
  await page.locator('dialog[aria-labelledby=confirm-title]').getByRole('button', { name: 'Install snapper' }).click();
  await expect.poll(() => seen.filter((s) => s.path === '/actions/package/install').length).toBe(2);
  expect(JSON.parse(seen.filter((s) => s.path === '/actions/package/install')[1]?.body ?? '{}')).toMatchObject({ target: 'snapper', token: 'tok' });
  await expect.poll(() => seen.filter((s) => s.path === '/restore/full/ready').length).toBe(2);
});

for (const kind of REFUSED)
  test(`a point that cannot go back (${kind}) says why and cannot be started`, async ({ page }) => {
    await fake(page, [], { preview: { blocked: kind, detail: BAD } });
    await start(page);
    await page.locator('main .points > li').first().getByRole('button').first().click();
    const dialog = page.locator('dialog[open]');
    await expect(dialog.getByRole('alert')).toBeVisible();
    await expect(dialog.locator('button[type=submit]')).toBeDisabled();
    await worded(dialog.innerText());
    await harmless(page);
  });

test('a refusal at the last moment is said in words, and the preview is made anew', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { fail: 'changed' });
  await start(page);
  await page.locator('main .points > li').first().getByRole('button').first().click();
  const dialog = page.locator('dialog[open]');
  await dialog.locator('input[type=text]').fill('restore');
  await dialog.locator('button[type=submit]').click();
  await expect(dialog.getByRole('alert')).toContainText('The system changed since this was shown');
  await expect(dialog.locator('input[type=text]')).toHaveValue('');
  expect(seen.filter((s) => s.path.endsWith('/preview')).length).toBe(2);
});

test('a restore that was cut off comes first, here and on Home', async ({ page }) => {
  await fake(page, [], { list: { restoring: { point: ID, began: now } }, preview: { unfinished: true } });
  await start(page, 'en', 'dark', '');
  await expect(page.locator('main').getByText('Going back to a restore point was cut off', { exact: false })).toBeVisible();
  await start(page);
  await page.getByRole('button', { name: 'Finish it…' }).click();
  await expect(page.locator('dialog[open]')).toContainText('An earlier try was cut off');
});

test('after going back the restart is offered, and what failed is named', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { list: { restart: true, restored: { point: ID, time: now, files: 12, failed: [`usr/${BAD}`] } } });
  await start(page);
  await expect(page.locator('main .warn')).toContainText(`/usr/${BAD}`);
  await page.locator('main .warn').getByRole('button', { name: 'Restart…' }).click();
  await page.locator('dialog[open]').getByRole('button', { name: 'Restart…' }).click();
  await expect.poll(() => seen.filter((s) => s.path === '/actions/power/reboot').length).toBe(2);
  await harmless(page);
});

test('work that goes on is shown', async ({ page }) => {
  await fake(page, [], { list: { work: { kind: 'make', done: 1, total: 4 } } });
  await start(page);
  await expect(page.locator('main').getByRole('status').filter({ hasText: 'full point' })).toContainText('25%');
  await expect(page.locator('main .points button:enabled')).toHaveCount(0);
});
