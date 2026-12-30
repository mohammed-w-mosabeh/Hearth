// Shared folders and Tailscale (docs/specs/plus.md C6, R12) on answers made
// here, so every string from Samba, the network or Tailscale can be hostile.
// Real shares and a real client are in test/itest/samba.sh.
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
test.use({ actionTimeout: 10_000 });

const share = (more: object): object => ({ name: 'Photos', path: '/home/sam/Photos', from: 'user', mine: true, kind: 'folder', guest: false, write: false, who: [{ name: 'sam', mode: 'full' }], readers: [], writers: [], problem: '', ...more });
const samba = (more: object = {}): object => ({
  installed: true, running: true, client: true, broker: '', conf: { host: 'BOX', smb1: false, protocol: 'SMB2_02', interfaces: [], guests: false, max_shares: 100 },
  me: { user: 'sam', member: true, active: true, password: true }, accounts: ['sam', 'lisa'], shares: [share({})], sessions: [], files: [], missed: [],
  firewall: { known: true, on: true, from: [], open: false, wide: false }, subnets: ['192.168.1.0/24'], hosts: ['BOX', '192.168.1.20'], folders: ['/home/sam/Photos', '/home/sam/Music'], ...more,
});
const hostile = samba({
  running: false, conf: { host: BAD, smb1: true, protocol: BAD, interfaces: [BAD], guests: true, max_shares: 100 }, accounts: ['sam', BAD],
  shares: [share({ name: BAD, path: `/${BAD}`, who: [{ name: BAD, mode: 'none' }], problem: 'gone', guest: true }), share({ name: 'homes', from: 'conf', mine: false, kind: 'homes', readers: [BAD], writers: [BAD], problem: 'unreadable' }), share({ name: 'x', mine: false, problem: 'no_folder' })],
  sessions: [{ user: BAD, machine: BAD, dialect: BAD, encrypted: false, shares: [BAD] }], files: [{ share: BAD, name: BAD, write: true }], missed: ['files'],
  firewall: { known: true, on: true, from: [BAD], open: false, wide: true }, hosts: [BAD, '192.168.1.20'], folders: [BAD],
});
const device = (name: string, more: object = {}): object => ({ name, dns: `${name}.ts.net`, ips: ['100.64.0.2'], os: 'linux', mine: true, user: '', tags: [], online: true, seen: 0, path: 'direct', relay: '', exit: false, exit_can: false, routes: [], expires: 0, expired: false, shared: false, nameless: false, ...more });
const tailnet = (more: object = {}): object => ({
  installed: true, state: 'running', word: 'Running', version: '1.106.8', tested: true, update: '', security: false, network: 'sam@example.com', suffix: 'ts.net', me: device('box', { ips: ['100.64.0.1'], expires: now + 3 * 864e5 }),
  devices: [device('phone'), device('', { dns: '', ips: ['100.64.0.4'], mine: false, nameless: true, online: false, seen: now - 1e7, path: '' })], exit: '', health: [], served: [], serve_unknown: false, others: 1, ...more,
});
const served = (more: object): object => ({ service: '', host: 'box.ts.net', port: 443, path: '/', kind: 'web', to: 'http://127.0.0.1:3000', what: 'proxy', public: false, brief: false, ...more });
const strange = tailnet({
  state: BAD, word: BAD, version: BAD, tested: false, update: BAD, security: true, network: BAD, exit: BAD, health: [BAD], me: device(BAD, { dns: BAD, ips: [BAD], routes: [BAD], expired: true }),
  devices: [device(BAD, { ips: [BAD], os: BAD, user: BAD, tags: [BAD], routes: [BAD], path: 'relay', relay: BAD, exit: true, shared: true, expired: true }), device('b', { path: 'peer_relay', exit_can: true, expires: now + 1000 })],
  served: ['proxy', 'files', 'text', 'redirect', 'tcp', 'other'].map((what, i) => served({ what, port: 1000 + i, service: BAD, host: BAD, path: `/${BAD}`, to: BAD, public: i === 0, brief: true, kind: i % 2 ? 'tcp' : 'web' })),
});

interface Seen { method: string; path: string; body: { target?: string; params?: Record<string, string>; preview?: boolean; token?: string; password?: string; url?: string; name?: string; addresses?: string[]; check_port?: number } }
async function fake(page: Page, seen: Seen[], opts: { samba?: () => object; tailnet?: object; fail?: string } = {}): Promise<void> {
  await page.route(/\/api\/v1\/(samba|tailnet|launcher$|launcher\/(services|hosts)|actions\/(samba|firewall)\/)/, (r) => {
    const u = new URL(r.request().url());
    const path = u.pathname.replace('/api/v1', '');
    const method = r.request().method();
    if (path === '/samba') return r.fulfill({ json: (opts.samba ?? samba)() });
    if (path === '/tailnet/attention') return r.fulfill({ json: { items: [] } });
    if (path === '/tailnet') {
      seen.push({ method, path: path + u.search, body: {} });
      return r.fulfill({ json: opts.tailnet ?? tailnet() });
    }
    if (path === '/launcher') return r.fulfill({ json: { services: [], hosts: [{ id: 1, name: 'Here', self: true, addresses: [] }, { id: 7, name: 'NAS', self: false, addresses: ['nas.lan'] }], status: {}, icons: {}, layout: { pages: [], groups: [] }, cards: {}, keys: {}, background: '' } });
    const body = (r.request().postDataJSON() ?? {}) as Seen['body'];
    seen.push({ method, path, body });
    if (opts.fail) return r.fulfill({ status: 409, json: { error: opts.fail } });
    if (path === '/tailnet/netcheck') return r.fulfill({ json: { udp: false, ipv4: true, ipv6: false, varies: 'yes', mapping: ['UPnP'], captive: true, relay: 4, relay_ms: 12.5, relays_up: 3 } });
    if (path === '/samba/test') return r.fulfill({ json: { ok: true, code: '', host: '192.168.1.20', closed: true } });
    if (path.startsWith('/launcher/')) return r.fulfill({ json: { id: 9 } });
    if (body.preview) return r.fulfill({ json: { summary: BAD, items: [{ id: body.target, name: BAD, detail: BAD }], blocked: [], risk: 'destructive', token: 'tok' } });
    return r.fulfill({ json: { done: 1, failed: [], blocked: [], ok: true } });
  });
}
async function open(page: Page, route: string, lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, th]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', th as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/${route}`);
  await page.reload();
  await expect(page.locator('main h1')).toBeVisible();
}
const harmless = async (page: Page): Promise<void> => {
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  await expect(page.locator('main img')).toHaveCount(0);
  await expect(page.locator('main')).not.toContainText(/\b(sh|tn)\.[a-z]+[.\w]*/); // a string that is missing
};

test('a folder is shared, opened to the network, tested and put in the Launcher', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen);
  await open(page, 'shares');
  await page.getByLabel('Folder', { exact: true }).fill('/home/sam/Music');
  await expect(page.getByLabel('Name that other devices see')).toHaveValue('Music');
  await page.getByLabel('sam may also change files').check();
  await page.getByLabel('lisa').selectOption('read');
  await page.getByRole('button', { name: 'Share it', exact: true }).click();
  const box = page.getByRole('dialog');
  await expect(box).toContainText('Everything in /home/sam/Music');
  await box.getByRole('button', { name: 'Share it' }).click();
  await expect(page.getByText('The folder is shared.')).toBeVisible();
  expect(seen.at(-1)).toMatchObject({ path: '/actions/samba/share', body: { target: 'Music', token: 'tok', params: { path: '/home/sam/Music', write: 'yes', others: 'lisa:read' } } });

  await page.getByRole('button', { name: 'Let 192.168.1.0/24 in' }).click();
  await expect(box).toContainText('TCP port 445');
  await box.getByRole('button', { name: 'Open it' }).click();
  await expect(page.getByText('The firewall lets your network in.')).toBeVisible();
  expect(seen.at(-1)).toMatchObject({ path: '/actions/firewall/rule-add', body: { target: 'ufw', params: { action: 'allow', proto: 'tcp', port: '445', source: '192.168.1.0/24' } } });

  await page.getByText('How to open it').click();
  await expect(page.locator('main')).toContainText('\\\\192.168.1.20\\Photos');
  await expect(page.getByRole('img', { name: 'QR code with the address of Photos' })).toBeVisible();
  await page.getByLabel('Address of this computer').selectOption('BOX');
  await expect(page.locator('main')).toContainText('smb://BOX/Photos');
  await page.getByText('Test it').click();
  await page.getByLabel('Your Samba password').fill('correct horse');
  await page.getByRole('button', { name: 'Run the test' }).click();
  await expect(page.getByText('It opens at 192.168.1.20 with your password.')).toBeVisible();
  await expect(page.getByText('Without a password it stays closed.')).toBeVisible();
  await expect(page.getByLabel('Your Samba password')).toHaveValue('');
  await page.getByRole('button', { name: 'Add to the Launcher: Photos' }).click();
  await expect(page.getByText('Photos is in the Launcher.')).toBeVisible();
  expect(seen.at(-1)).toMatchObject({ method: 'POST', path: '/launcher/services', body: { name: 'Photos', url: 'smb://BOX/Photos', check_port: 445 } });
  await page.getByRole('button', { name: 'Stop sharing: Photos' }).click();
  await box.getByRole('button', { name: 'Stop sharing' }).click();
  await expect(page.getByText('It is not shared any more.')).toBeVisible();
  expect(seen.at(-1)).toMatchObject({ path: '/actions/samba/unshare', body: { target: 'Photos', token: 'tok' } });
  await harmless(page);
});

test('the steps before the first share, one at a time', async ({ page }) => {
  const seen: Seen[] = [];
  let me = { user: 'sam', member: false, active: false, password: false };
  let installed = false;
  await fake(page, seen, { samba: () => samba({ installed, me, shares: [] }) });
  await open(page, 'shares');
  await expect(page.locator('[aria-current=step]')).toContainText('sudo apt install samba smbclient');
  await expect(page.getByRole('heading', { name: 'Share a folder', exact: true })).toHaveCount(0);
  installed = true;
  await page.reload();
  await page.getByRole('button', { name: 'Join the group' }).click();
  me = { ...me, member: true };
  await page.getByRole('dialog').getByRole('button', { name: 'Join the group' }).click();
  await expect(page.locator('[aria-current=step]')).toContainText('Log out and in again');
  me = { ...me, active: true };
  await page.getByRole('button', { name: 'Look again' }).click();
  const set = page.getByRole('button', { name: 'Set the password' });
  await page.getByLabel('New Samba password').fill('correct horse');
  await page.getByLabel('The same again').fill('wrong');
  await expect(page.getByText('The two are not the same.')).toBeVisible();
  await expect(set).toBeDisabled();
  await page.getByLabel('The same again').fill('correct horse');
  me = { ...me, password: true };
  await set.click();
  await expect(page.getByRole('heading', { name: 'Share a folder', exact: true })).toBeVisible();
  expect(seen.at(-1)).toEqual({ method: 'POST', path: '/samba/password', body: { password: 'correct horse' } });
});

test('a refusal is in words, with the file it is about', async ({ page }) => {
  await fake(page, [], { fail: `keys|/home/sam/Music/${BAD}.kdbx` });
  await open(page, 'shares');
  await page.getByLabel('Folder', { exact: true }).fill('/home/sam/Music');
  await page.getByRole('button', { name: 'Share it', exact: true }).click();
  await expect(page.getByText(`It holds a key or a password file: /home/sam/Music/${BAD}.kdbx`)).toBeVisible();
  await harmless(page);
});

test('Tailscale: a name is asked for, an address goes to a host, nothing is changed', async ({ page }) => {
  const seen: Seen[] = [];
  await fake(page, seen, { tailnet: tailnet({ served: [served({ public: true }), served({ port: 8443 })] }) });
  await open(page, 'tailscale');
  await expect(page.locator('main')).toContainText("Somebody else's device");
  await expect(page.locator('main')).toContainText('sudo tailscale up --force-reauth');
  await expect(page.locator('main')).toContainText('tailscale funnel reset');
  await expect(page.getByText('Anybody on the internet')).toHaveCount(1);
  await page.getByLabel(/Show the names of other people/).check();
  await expect.poll(() => seen.at(-1)?.path).toBe('/tailnet?names=1');
  await page.getByText('Use its address in the Launcher').first().click();
  await page.getByLabel('Host').first().selectOption('NAS');
  await page.getByRole('button', { name: 'Add the address: phone' }).click();
  await expect(page.getByText('The Launcher tries this address for NAS too.')).toBeVisible();
  expect(seen.at(-1)).toEqual({ method: 'PUT', path: '/launcher/hosts/7', body: { name: 'NAS', addresses: ['nas.lan', '100.64.0.2'] } });
  await page.getByRole('button', { name: 'Check now' }).click();
  await expect(page.locator('main')).toContainText('12.5 ms away, 3 answered');
  expect(seen.filter((s) => s.method !== 'GET').map((s) => s.path)).toEqual(['/launcher/hosts/7', '/tailnet/netcheck']);
  await harmless(page);
});

for (const [name, state] of [['not installed', { installed: false, state: 'no_daemon' }], ['stopped', { state: 'no_daemon', me: null, devices: [], version: '' }], ['signed out', { state: 'login', devices: [] }], ['unreadable', { state: 'other', me: null, devices: [], version: '', serve_unknown: true }]] as const) {
  test(`Tailscale ${name}`, async ({ page }) => {
    await fake(page, [], { tailnet: tailnet(state) });
    await open(page, 'tailscale');
    await expect(page.getByRole('heading', { level: 2 }).first()).toBeVisible();
    await harmless(page);
  });
}

for (const lang of ['en', 'ar'] as const) for (const theme of ['light', 'dark'] as const) {
  test(`hostile names are text, ${lang}, ${theme}`, async ({ page }) => {
    await fake(page, [], { samba: () => hostile, tailnet: strange });
    for (const route of ['shares', 'tailscale']) {
      await open(page, route, lang, theme);
      await expect(page.locator('main')).toContainText(BAD);
      for (const s of await page.locator('main summary').all()) await s.click();
      await harmless(page);
      expect(await violations(page)).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
    }
  });
}
