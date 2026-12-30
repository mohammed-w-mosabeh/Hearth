// Permissions of Flatpak apps (docs/specs/plus.md C5, R11) on answers made
// here, so every string that comes from an app can be hostile. Real apps are
// in test/itest/flatpak.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const OUT = ['files-write', 'session-bus', 'flatpak-bus', 'systemd-bus', 'start-files', 'docker'];
const SOME = ['x11', 'all-devices', 'ssh-agent', 'ssh-files', 'gpg', 'system-bus', 'other-apps'];
const REACHES = ['camera', 'microphone', 'files', 'ssh', 'location', 'network', 'screen'];
const BREAKS = ['net', 'speed', 'window', 'sound', 'desktop', 'keys', 'cards', 'print', 'devices', 'vm', 'input', 'debug', 'games', 'bluetooth', 'files', 'camera', 'mic', 'location', 'background', 'notify'];
const FROM = ['app', 'system', 'all', 'me', 'dialog'];

test.use({ actionTimeout: 10_000 });

interface R { id: string; kind: string; key: string; group: string; mode: string; own?: string; from: string; breaks?: string; fixed?: boolean; name?: string; if?: string[] }
const right = (kind: string, k: string, group: string, more: Partial<R> = {}): R => ({ id: `${kind}:${k}`, kind, key: k, group, mode: 'on', from: 'app', ...more });
const KNOWN: Record<string, string[]> = {
  shared: ['network', 'ipc'], sockets: ['x11', 'wayland', 'fallback-x11', 'inherit-wayland-socket', 'pulseaudio', 'session-bus', 'system-bus', 'ssh-auth', 'gpg-agent', 'pcsc', 'cups'],
  devices: ['dri', 'all', 'kvm', 'shm', 'input', 'usb'], features: ['devel', 'multiarch', 'bluetooth', 'canbus', 'per-app-dev-shm'], portal: ['camera', 'microphone', 'location', 'background', 'notifications'],
};
const FOLDERS = ['home', 'host', 'host-etc', 'host-os', 'xdg-desktop', 'xdg-documents', 'xdg-download', 'xdg-music', 'xdg-pictures', 'xdg-public-share', 'xdg-templates', 'xdg-videos', 'xdg-config', 'xdg-cache', 'xdg-data', 'xdg-run', 'xdg-config/x', `~/${BAD}`];
const GROUPS = ['media', 'network', 'devices', 'apps', 'system'];
const every: R[] = [
  ...Object.entries(KNOWN).flatMap(([kind, keys]) => keys.map((k, i) => right(kind, k, GROUPS[i % GROUPS.length] ?? 'system', { from: kind === 'portal' ? 'dialog' : (FROM[i % 4] ?? 'app'), own: 'on', breaks: BREAKS[(i * 7) % BREAKS.length] }))),
  ...FOLDERS.map((k, i) => right('filesystems', k, 'files', { mode: ['off', 'ro', 'rw', 'create'][i % 4], own: 'rw', from: i % 2 ? 'app' : 'me', breaks: 'files' })),
  ...['off', 'see', 'talk', 'own'].map((mode) => right('session', `org.x.${mode}`, 'apps', { mode, breaks: 'desktop' })),
  right('system', BAD, 'system', { mode: 'talk' }), right('usb', BAD, 'devices', { fixed: true }), right('other', BAD, 'system', { fixed: true, if: [BAD] }),
  right('document', 'abc1', 'files', { mode: 'rw', from: 'dialog', name: `/home/me/${BAD}.pdf` }),
];
const rules = ['own', 'sound', 'dialog', 'given', 'folder', 'all-files', 'pipewire', 'fallback-x11', 'outside', ...OUT, ...SOME, 'files-read'].map((rule) => ({ rule, right: rule === 'given' ? 'document:abc1' : `system:${BAD}` }));
const app = (id: string, more: object = {}): object => ({ id: `user/${id}`, app: id, install: 'user', name: id, running: false, verdict: 'well', doors: [], reach: {}, rights: [right('shared', 'network', 'network', { breaks: 'net' })], changed: false, gained: [], ...more });
const apps = (): object[] => [
  app('org.x.Tame'), app('org.x.Some', { verdict: 'some', doors: [{ rule: 'x11', right: 'sockets:x11' }] }), app('org.x.Reads', { verdict: 'files' }), app('org.x.Broken', { verdict: '', broken: true, rights: [] }),
  app('org.x.Bad', { id: 'system/org.x.Bad', install: 'system', name: BAD, running: true, verdict: 'none', changed: true, broken: true, doors: rules, reach: Object.fromEntries(REACHES.map((r) => [r, rules])), rights: every, gained: [right('session', BAD, 'apps'), right('filesystems', 'home', 'files', { mode: 'ro' })] }),
];
const changes = [
  { id: 3, app: 'org.x.Bad', at: now, what: { do: 'set', right: right('session', BAD, 'apps'), want: 'off' }, undo: true },
  { id: 2, app: BAD, at: now - 1e6, what: { do: 'reset' }, undo: false },
  { id: 1, app: 'org.x.Tame', at: now - 2e6, what: { do: 'set', right: right('shared', 'network', 'network'), want: 'off' }, undone: now, undo: false },
];
const MORE = [right('filesystems', '/media', 'files', { mode: 'off' }), right('devices', 'usb', 'devices', { mode: 'off' })];

interface Seen { path: string; body: { target: string; params: Record<string, string>; preview?: boolean; token?: string } }
async function fake(page: Page, seen: Seen[], opts: { apps?: object[]; out?: string; fail?: string; available?: boolean } = {}): Promise<void> {
  await page.route(/\/api\/v1\/(flatpak\/|actions\/(flatperm|app)\/|apps(\?|$))/, (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    if (path === '/apps') return r.fulfill({ json: [{ id: 'a.desktop', name: BAD, source: 'system', categories: [], path: '/x', has_icon: false }, { id: 'b.desktop', name: 'b', source: 'flatpak', categories: [], path: '/x', has_icon: false }] });
    if (path === '/flatpak/attention') return r.fulfill({ json: { items: [{ app: 'system/org.x.Bad', name: BAD, n: 2 }] } });
    if (path === '/flatpak/rights') return r.fulfill({ json: { available: opts.available ?? true, portal: false, apps: opts.apps ?? apps(), changes: opts.apps ? [] : changes, reaches: REACHES, out_rules: OUT, some_rules: SOME, more: MORE } });
    const body = r.request().postDataJSON() as Seen['body'];
    seen.push({ path, body });
    if (opts.fail) return r.fulfill({ status: 409, json: { error: opts.fail } });
    if (body.preview) {
      const hard = !path.endsWith('/set') || opts.out;
      return r.fulfill({ json: { summary: BAD, items: [{ id: body.target, name: BAD, detail: opts.out }], blocked: [], risk: hard ? 'destructive' : 'reversible', ...(hard ? { token: 'tok' } : {}) } });
    }
    return r.fulfill({ json: { done: 1, failed: [], blocked: [] } });
  });
}
async function start(page: Page, lang = 'en', theme = 'dark', at = 'permissions'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, t]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', t as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/${at}`);
  await page.reload();
}
const clean = async (page: Page): Promise<void> => {
  expect(await page.locator('main').innerText()).not.toMatch(/\bfr\.[a-z]/); // every text has its string
  expect(await violations(page)).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(await page.locator('main img[src="x"], dialog img[src="x"]').count()).toBe(0);
};

for (const theme of ['dark', 'light'])
  for (const lang of ['en', 'ar'])
    test(`every right, reason and change is shown as text, ${theme}, ${lang}`, async ({ page }) => {
      await fake(page, []);
      await start(page, lang, theme);
      const main = page.locator('main');
      await expect(main.locator('.list > li')).toHaveCount(5);
      await expect(main.locator('.list > li').first()).toContainText(BAD); // new rights come first
      await main.locator('details summary').click();
      await expect(main.locator('details li')).toHaveCount(OUT.length + SOME.length + 2);
      await clean(page);

      const tabs = main.locator('.tabs').first().locator('button');
      await tabs.nth(1).click();
      for (let i = 0; i < REACHES.length; i++) {
        await main.locator('.tabs').nth(1).locator('button').nth(i).click();
        await expect(main.locator('.how li')).toHaveCount(rules.length);
      }
      await main.locator('details summary').click();
      await expect(main.locator('details li')).toHaveText([BAD]);
      await clean(page);

      await tabs.nth(2).click();
      await expect(main.locator('.list > li')).toHaveCount(3);
      await expect(main.locator('.list button')).toHaveCount(1);
      await clean(page);

      await tabs.nth(0).click();
      await main.getByRole('button', { name: BAD }).click();
      await expect(main.locator('h1')).toHaveText(BAD);
      await expect(main.locator('.rights > li')).toHaveCount(every.length);
      await clean(page);
    });

test('a switch is sent as IDs, and a way out of the sandbox is asked about', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { apps: [app('org.x.Tame', { running: true, verdict: 'well' })] });
  await start(page);
  const main = page.locator('main');
  await main.getByRole('button', { name: 'org.x.Tame' }).click();
  await main.getByRole('switch', { name: 'The network and the internet' }).click();
  await expect(main.getByRole('status')).toContainText('once the app was restarted');
  const params = { right: 'shared:network', want: 'off' };
  expect(seen.map((s) => [s.path, s.body.target, s.body.params])).toEqual([['/actions/flatperm/set', 'user/org.x.Tame', params], ['/actions/flatperm/set', 'user/org.x.Tame', params]]);
  // Restarting is offered, asked about, and starts the app again.
  seen.length = 0;
  await main.getByRole('button', { name: 'Restart the app' }).click();
  const dialog = page.locator('dialog[open]');
  await expect(dialog).toContainText('What is not saved in it is lost');
  await expect(dialog.locator('ul')).toContainText(BAD);
  await clean(page);
  await dialog.locator('button[type=submit]').click();
  await expect.poll(() => seen.map((s) => [s.path, s.body.target, s.body.token ?? ''])).toEqual([['/actions/flatperm/stop', 'user/org.x.Tame', ''], ['/actions/flatperm/stop', 'user/org.x.Tame', 'tok'], ['/actions/app/launch', 'org.x.Tame', '']]);
});

test('giving more, going back and undoing', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { out: 'files-write' });
  await start(page, 'en', 'dark', 'permissions?q=system%2Forg.x.Bad');
  const main = page.locator('main');
  await expect(main.locator('h1')).toHaveText(BAD); // Home leads to the app
  await main.getByLabel('Give it another right').selectOption('filesystems:/media');
  await main.getByRole('button', { name: 'Give it', exact: true }).click();
  const dialog = page.locator('dialog[open]');
  await expect(dialog).toContainText('Let it out of the sandbox?');
  await expect(dialog).toContainText('The folder /media');
  await dialog.locator('button[type=submit]').click();
  await expect.poll(() => seen.at(-1)?.body).toEqual({ target: 'system/org.x.Bad', params: { right: 'filesystems:/media', want: 'ro' }, token: 'tok' });
  await main.getByRole('button', { name: 'I have seen it' }).click();
  await expect.poll(() => seen.at(-1)?.path).toBe('/actions/flatperm/seen');
  await main.getByRole('button', { name: "Back to the app's defaults" }).click();
  await expect(dialog).toContainText('Flatseal');
  await dialog.locator('button[type=submit]').click();
  await expect.poll(() => [seen.at(-1)?.path, seen.at(-1)?.body.token]).toEqual(['/actions/flatperm/reset', 'tok']);
  await main.getByRole('button', { name: 'Back to all apps' }).click();
  await main.getByRole('button', { name: 'Changes', exact: true }).click();
  await main.locator('.list button').click();
  await expect.poll(() => [seen.at(-1)?.path, seen.at(-1)?.body.target]).toEqual(['/actions/flatperm/undo', '3']);
});

for (const code of ['no_app', 'no_right', 'same', 'changed', 'link', 'no_store', 'write', 'file'])
  test(`the refusal "${code}" has words`, async ({ page }) => {
    await fake(page, [], { apps: [app('org.x.Tame')], fail: code });
    await start(page);
    await page.locator('main').getByRole('button', { name: 'org.x.Tame' }).click();
    await page.locator('main').getByRole('switch').click();
    const toast = page.locator('[role=alert], [role=status]').filter({ hasText: /\w/ }).last();
    await expect(toast).toBeVisible();
    expect(await page.locator('body').innerText()).not.toMatch(code.includes('_') ? new RegExp(`${code}|fr\\.e\\.`) : /fr\.e\./);
    await expect(page.locator('main').getByRole('switch')).toBeChecked(); // still as it was
  });

test('without Flatpak the page says so', async ({ page }) => {
  await fake(page, [], { apps: [], available: false });
  await start(page);
  await expect(page.locator('main')).toContainText('Flatpak is not installed');
  await clean(page);
});
