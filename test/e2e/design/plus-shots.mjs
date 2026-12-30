// The pages of the eight features on invented data (docs/specs/plus.md, R16):
// a screenshot of each in both themes and both directions for the guides, and
// axe-core on the same page. Fails on a serious violation, a page error, a
// request with no answer here or a page wider than the window.
//   cd web && npx vite --port 5199
//   cd test/e2e && BROWSER=/usr/bin/chromium node design/plus-shots.mjs <outdir> [page...]
import { chromium } from 'playwright-core';
import { mkdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { api as basic, sample, services as units, snapshot } from './fixtures.mjs';

const axeSource = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');
const base = process.env.DESIGN_URL ?? 'http://127.0.0.1:5199';
const [out, ...only] = process.argv.slice(2);
if (!out) throw new Error('usage: plus-shots.mjs <outdir> [page...]');
mkdirSync(out, { recursive: true });
const now = Date.now();
const DAY = 864e5;
const HOUR = 36e5;

// The Launcher.
const app = (id) => JSON.parse(readFileSync(new URL(`../../../internal/homepage/cards/${id}.json`, import.meta.url), 'utf8'));
const APPS = ['immich', 'jellyfin', 'pihole', 'paperless', 'homeassistant', 'gitea', 'syncthing', 'uptimekuma'].map((id) => {
  const { name, inputs, fields, help, read_only, tested } = app(id);
  return { id, name, inputs, fields, help, read_only, tested };
});
let next = 1;
const service = (name, url, group, icon, more = {}) => ({
  id: next, position: next++, name, url, urls: [url], description: '', icon: `builtin:${icon}`, group, container: '', health_check: true, check_port: 0, host_id: 2, more_urls: [], alias: '', tags: [], same_tab: false,
  pin: 0, parent_id: 0, paused: false, alert: false, check_path: '', check_method: '', check_codes: '', check_timeout: 0, login_down: false, cert_sha: '', size: '', favourite: false, hidden: false, card: null, opens: 0, opened_at: 0, ...more,
});
const list = [
  service('Jellyfin', 'http://nas.lan:8096/', 'Media', 'film', { pin: 1, favourite: true, card: { app: 'jellyfin' }, description: 'Films and series' }),
  service('Immich', 'http://nas.lan:2283/', 'Media', 'image', { pin: 2, favourite: true, card: { app: 'immich' }, description: 'Photos' }),
  service('Paperless', 'http://nas.lan:8000/', 'Work', 'file', { pin: 3, card: { app: 'paperless' }, description: 'Letters and bills', more_urls: ['http://100.64.0.2:8000/'] }),
  service('Gitea', 'http://127.0.0.1:3001/', 'Work', 'git', { host_id: 1, card: { app: 'gitea' }, container: 'gitea', description: 'Code' }),
  service('Home Assistant', 'http://192.168.1.12:8123/', 'Home', 'home', { host_id: 3, favourite: true, description: 'Lights and heating' }),
  service('Pi-hole', 'http://192.168.1.1/admin', 'Home', 'shield', { host_id: 3, card: { app: 'pihole' }, description: 'Name server' }),
  service('Grafana', 'http://127.0.0.1:3000/', 'Home', 'chart', { host_id: 1, container: 'grafana', description: 'Charts' }),
  service('Router', 'http://192.168.1.1/', 'Home', 'router', { host_id: 3, description: 'Network' }),
];
const status = (state, ms, more = {}) => ({ state, latency_ms: ms, since: now - 3 * HOUR, time: now, ...more });
const values = (...n) => ({ values: n.map((v) => ({ n: v })), at: now });
const launcher = {
  services: list, hosts: [{ id: 1, name: 'This machine', self: true, addresses: [] }, { id: 2, name: 'NAS', self: false, addresses: ['nas.lan', '100.64.0.2'] }, { id: 3, name: 'Router', self: false, addresses: ['192.168.1.1'] }],
  status: { 1: status('up', 14), 2: status('up', 31), 3: status('up', 22), 4: status('up', 3), 5: status('login', 18), 6: status('slow', 2100), 7: status('stopped', 0), 8: status('up', 4) },
  icons: {}, layout: { pages: [], groups: ['Media', 'Work', 'Home'].map((name) => ({ name, page: '', parent: '', colour: '', collapsed: false })) },
  cards: { 1: values(412, 38, 9120, 1), 2: values(48210, 1320, 3.1e11), 3: values(2140, 6), 4: values(17, 3, 2), 6: values(48211, 7403, 15.4, 131000) }, keys: {}, newer: [4], background: '',
};
const why = { reason: 'container_stopped', url: 'http://127.0.0.1:3000/', time: now, facts: [{ key: 'address', value: '127.0.0.1:3000' }, { key: 'container', value: 'grafana' }, { key: 'container_status', value: 'Exited (137) 3 hours ago' }, { key: 'neighbours', value: '1/1' }], fixes: [{ kind: 'start', arg: 'c1' }, { kind: 'logs', arg: 'c1' }] };

// Restore points.
const trouble = [{ kind: 'failed', unit: 'nginx.service', lines: ['nginx: [emerg] unknown directive "http3_hq" in /etc/nginx/sites-enabled/photos:4', 'nginx: configuration file /etc/nginx/nginx.conf test failed'] }];
const point = (n, trigger, names, more = {}) => ({ id: `2026122${n}T081500Z-a1b2c${n}`, time: now - (4 - n) * DAY - 2 * HOUR, level: 'light', trigger, count: 2143, changed: names.length + 6, saved: names.length + 6, not: 0, size: 6.1e7, pinned: false, kept: false, snapshot: 's', kernel: '6.12.122+deb13-amd64', after: { time: now, health: { time: now, ok: true, trouble: null } }, names: names.map((name) => ({ name, old: '1', new: '2' })), ...more });
const bad = point(4, 'update', ['nginx', 'openssl', 'curl'], { after: { time: now, health: { time: now, ok: false, trouble } } });
const points = [bad, point(3, 'hook', ['firefox-esr'], { kept: true }), point(1, 'manual', [], { pinned: true, changed: 0, saved: 0 })];
const fullPoint = (n, more) => ({ id: `2026122${n}T070000Z-f1f2f${n}`, time: now - (4 - n) * DAY, trigger: 'update', provider: 'copy', packages: 2143, kernel: '6.12.122+deb13-amd64', bytes: 9.4e9, written: 8.1e8, files: 312000, pinned: false, kept: false, after: { time: now, health: { time: now, ok: true, trouble: null } }, ...more });
const card = { system: 'Debian GNU/Linux 13 (trixie)', model: 'Demo laptop', uefi: true, hidden: true, seconds: 5, root_locked: true, beside: '/home/hearth-points/hearth-rescue' };
const full = { points: [fullPoint(4, { kept: true }), fullPoint(1, { trigger: 'manual', written: 9.4e9 })], settings: { on: true, auto: true, place: 'p1', keep: 5, provider: 'copy' }, menu: true, restart: false, card };

// Backups.
const run = (n, more = {}) => ({ id: 9 - n, started: now - n * DAY - HOUR, ended: now - n * DAY - HOUR + 95e3, result: 'ok', code: '', detail: '', files: 84210, new: 31 + n, changed: 12, gone: 4, bytes: 1.12e11, added: 2.1e8, unread: [], unread_count: 0, pruned: true, unusual: false, ...more });
const proof = (id, kind, days, more = {}) => ({ id, kind, started: now - days * DAY, ended: now - days * DAY + 41e3, result: 'ok', code: '', detail: '', files: kind === 'sample' ? 34 : 0, bytes: 6e7, bad: null, bad_count: 0, ill: null, ...more });
const plan = { id: 'b0123456789ab', name: 'Home', folders: ['/home/sam'], skip: ['/home/sam/VirtualBox VMs'], target: { kind: 'disk', uuid: 'ABCD-1234', path: 'hearth-backup' }, when: 'daily', hour: 12, metered: false, leave_out: true, keep: { daily: 7, weekly: 4, monthly: 12 }, weeks: 8, same: false };
const backups = { backups: [{ ...plan, ready_at: 1, kit_at: 1, kit_where: 'paper', last_ok: now - HOUR, next: now + 23 * HOUR, waits: '', place: 'Backup disk (ABCD-1234) hearth-backup', trouble: [], runs: [0, 1, 2, 3].map((n) => run(n)), tests: [proof(4, 'sample', 2), proof(3, 'data', 2, { slice: 12, of: 56 }), proof(2, 'structure', 2), proof(1, 'rehearsal', 21, { files: 84010, bytes: 1.1e11, ended: now - 21 * DAY + 31 * 6e4 })], proven: now - 2 * DAY, round: { done: 12, of: 56 } }], defaults: plan, home: '/home/sam', restic: true, rclone: false };

// Config history.
const change = (path, kind, cause, h) => ({ id: path.length.toString(16).padStart(16, 'a'), path, kind, type: 'f', when: now - h * HOUR, cause });

// Updates.
const update = (name, old, fresh, more = {}) => ({ name, arch: 'amd64', old, new: fresh, source: 'deb.debian.org trixie-security', size: 1.9e6, disk: 4096, security: false, major: false, reboot: false, automatic: true, services: [], ...more });
const reason = (name, kind, more) => ({ name, arch: 'amd64', installed: '1', newest: '2', kind, ...more });
const updates = {
  time: now, refreshed: now - HOUR, checked: now, packages: 2143, ready: true, stale: false, metered: false,
  updates: [update('openssl', '3.5.4-1', '3.5.4-1+deb13u1', { security: true, services: ['nginx.service', 'ssh.service'] }), update('linux-image-amd64', '6.12.111-1', '6.12.122-1', { reboot: true, size: 1.1e8, disk: 5.3e8, security: true }), update('firefox-esr', '140.5.0esr-1', '140.6.0esr-1', { size: 6.8e7, source: 'deb.debian.org trixie' })],
  reasons: [
    reason('nodejs', 'pinned', { installed: '20.19.2-1', newest: '22.14.0-1nodesource1', source: 'deb.nodesource.com', file: '/etc/apt/preferences.d/nodejs', line: 3, priority: 1001 }),
    reason('docker-ce', 'held', { installed: '5:28.1.1-1', newest: '5:28.5.0-1', source: 'download.docker.com', since: now - 40 * DAY }),
    reason('old-scanner', 'no_source', { installed: '2.4', newest: undefined }),
  ],
  findings: [{ kind: 'source', severity: 'warn', file: '/etc/apt/sources.list.d/example.list', line: 1, source: 'apt.example.org stable', problem: { kind: 'expired', detail: 'Release file is not valid any more', value: '' } }],
  sources: [], unattended: { installed: true, on: true, last: { time: now - 6 * HOUR, failed: false, lines: [], finished: true } },
  summary: { updates: 3, security: 2, services: 2, reboot: 1, major: 0, size: 1.8e8, disk: 5.3e8 },
};

// App permissions.
const right = (kind, key, group, more = {}) => ({ id: `${kind}:${key}`, kind, key, group, mode: 'on', from: 'app', ...more });
const net = right('shared', 'network', 'network', { breaks: 'net' });
const flat = (id, name, verdict, more = {}) => ({ id: `user/${id}`, app: id, install: 'user', name, running: false, verdict, doors: [], reach: {}, rights: [net], changed: false, gained: [], ...more });
const door = (rule, r) => ({ rule, right: r });
const permissions = {
  available: true, portal: true, changes: [], out_rules: ['files-write'], some_rules: ['x11', 'all-devices'], more: [], reaches: ['camera', 'microphone', 'files', 'ssh', 'location', 'network', 'screen'],
  apps: [
    flat('org.example.Notes', 'Notes', 'well', { rights: [right('sockets', 'wayland', 'system')] }),
    flat('org.example.Player', 'Music player', 'some', { doors: [door('x11', 'sockets:x11')], rights: [net, right('sockets', 'x11', 'system', { breaks: 'window' }), right('sockets', 'pulseaudio', 'media', { breaks: 'sound' })], reach: { screen: [door('x11', 'sockets:x11')], microphone: [door('sound', 'sockets:pulseaudio')] } }),
    flat('org.example.Chat', 'Chat', 'files', { running: true, rights: [net, right('filesystems', 'home', 'files', { mode: 'ro', breaks: 'files' }), right('portal', 'camera', 'media', { from: 'dialog', breaks: 'camera' })], reach: { files: [door('files-read', 'filesystems:home')], camera: [door('dialog', 'portal:camera')], ssh: [door('all-files', 'filesystems:home')] } }),
    flat('org.example.Editor', 'Code editor', 'none', { doors: [door('files-write', 'filesystems:host')], rights: [net, right('filesystems', 'host', 'files', { mode: 'rw', breaks: 'files' }), right('devices', 'all', 'devices', { breaks: 'devices' })], reach: { files: [door('all-files', 'filesystems:host')], camera: [door('all-devices', 'devices:all')] } }),
  ],
};

// Shares, Tailscale and AI clients.
const share = (more) => ({ name: 'Photos', path: '/home/sam/Photos', from: 'user', mine: true, kind: 'folder', guest: false, write: false, who: [{ name: 'sam', mode: 'full' }], readers: [], writers: [], problem: '', ...more });
const samba = {
  installed: true, running: true, client: true, broker: '', conf: { host: 'HEARTH-DEMO', smb1: false, protocol: 'SMB2_02', interfaces: [], guests: false, max_shares: 100 }, me: { user: 'sam', member: true, active: true, password: true }, accounts: ['sam', 'lee'],
  shares: [share({}), share({ name: 'Music', path: '/home/sam/Music', write: true, who: [{ name: 'sam', mode: 'full' }, { name: 'lee', mode: 'full' }] })], sessions: [{ user: 'sam', machine: '192.168.1.31', dialect: 'SMB3_11', encrypted: true, shares: ['Photos'] }], files: [], missed: [],
  firewall: { known: true, on: true, from: ['192.168.1.0/24'], open: true, wide: false }, subnets: ['192.168.1.0/24'], hosts: ['HEARTH-DEMO', '192.168.1.20'], folders: ['/home/sam/Photos', '/home/sam/Music'],
};
const device = (name, more = {}) => ({ name, dns: `${name}.demo.ts.net`, ips: ['100.64.0.2'], os: 'linux', mine: true, user: '', tags: [], online: true, seen: 0, path: 'direct', relay: '', exit: false, exit_can: false, routes: [], expires: 0, expired: false, shared: false, nameless: false, ...more });
const tailnet = {
  installed: true, state: 'running', word: 'Running', version: '1.106.8', tested: true, update: '', security: false, network: 'demo.ts.net', suffix: 'demo.ts.net', me: device('desk', { ips: ['100.64.0.1'], expires: now + 61 * DAY }), exit: '', health: [], serve_unknown: false, others: 1,
  devices: [device('nas', { exit_can: true, routes: ['192.168.1.0/24'] }), device('phone', { os: 'android', ips: ['100.64.0.3'], path: 'relay', relay: 'fra' }), device('', { dns: '', ips: ['100.64.0.9'], mine: false, nameless: true, online: false, seen: now - 5 * HOUR, path: '' })],
  served: [{ service: '', host: 'desk.demo.ts.net', port: 443, path: '/', kind: 'web', to: 'http://127.0.0.1:3000', what: 'proxy', public: false, brief: false }],
};
const client = (id, name, kind, goes, more = {}) => ({ id, name, kind, groups: ['system', 'services', 'updates'], local: goes === 'stays', real: false, made: now - 4 * DAY, expires: now + 86 * DAY, used: now - 6e5, goes, company: '', expired: false, file: `/home/sam/.config/hearth/mcp/${id}`, broken: false, ...more });
const mcp = {
  on: true, paused: false, port: 7380, command: '/usr/bin/hearth', max_days: 366, groups: ['system', 'services', 'containers', 'network', 'updates', 'security', 'history', 'protection', 'launcher', 'alerts', 'logs'], tools: [{ name: 'system_overview', title: 'System', group: 'system' }, { name: 'disks', title: 'Disks', group: 'system' }],
  kinds: [{ id: 'claude-code', goes: 'leaves', company: 'Anthropic', tested: true }, { id: 'lm-studio', goes: 'stays', tested: false }, { id: 'other', goes: 'depends', tested: false }],
  clients: [client('claude-code', 'Claude Code', 'claude-code', 'leaves', { company: 'Anthropic' }), client('lm-studio', 'LM Studio', 'lm-studio', 'stays')],
};
const call = (id, tool, who, min) => ({ id, time: now - min * 6e4, client: who, tool, args: '{}', bytes: 1400 + id * 211, ms: 4 + id, result: 'ok', sent: true });

const answers = {
  '/launcher': launcher, '/launcher/new': { suggestions: [] }, '/launcher/cards': { apps: APPS }, '/launcher/search': { search: '', prefixes: [] }, '/launcher/services/7/why': why,
  '/recovery': { light: now - 2 * HOUR, full: now, backups: 1, stored: now - HOUR, proven: now - 2 * DAY, changed: 3, more: false, unknown: [] },
  '/restore': { points, settings: { hook: true, keep: 20 }, used: 4.1e8, free: 6.2e10, total: 1e11, open: false }, '/restore/attention': { point: bad.id, trouble }, '/restore/full': full,
  '/backups': backups, '/backups/disks': [], '/backups/system': { plan: null, place: '', runs: [], tests: [], last_ok: 0, proven: 0, round: { done: 0, of: 0 }, busy: false, stored: [], trouble: [] }, '/backups/attention': { items: [] },
  '/config/timeline': { points: [
    { id: 's3', time: now - 2 * HOUR, since: now - 3 * HOUR, entries: 2310, total: 2, changes: [change('nginx/nginx.conf', 'content', { kind: 'package', names: ['nginx'] }, 2), change('ssl/openssl.cnf', 'content', { kind: 'package', names: ['openssl'] }, 2)] },
    { id: 's2', time: now - 26 * HOUR, since: now - 27 * HOUR, entries: 2310, total: 2, changes: [change('ssh/sshd_config', 'content', { kind: 'hand', uid: 1000 }, 26), change('systemd/system/photos.service', 'added', { kind: 'hand', uid: 1000 }, 26)] },
    { id: 's1', time: now - 70 * HOUR, since: now - 71 * HOUR, entries: 2309, total: 1, changes: [change('fstab', 'content', { kind: 'hearth' }, 70)] },
  ], commits: [] }, '/config/status': { count: 42, first: 's0', last: 's3', looked: now - HOUR, bytes: 3.1e6, max_bytes: 2e8, etckeeper: false },
  '/config/mine': { rows: [], more: false }, '/config/merges': [],
  '/hissa/status': { available: false, unavailable: 'not_installed', state: 'off', paused: false, network: { connected: false } },
  '/updates': updates, '/updates/look': updates, '/flatpak/rights': permissions, '/flatpak/attention': { items: [] }, '/apps': [], '/samba': samba, '/tailnet': tailnet, '/tailnet/attention': { items: [] }, '/mcp': mcp, '/mcp/calls': { calls: [call(3, 'system_overview', 'claude-code', 4), call(2, 'disks', 'claude-code', 5), call(1, 'journal', 'lm-studio', 90)], more: false },
};

const screens = [
  ['launcher'],
  ['why', 'launcher', async (page) => {
    await page.locator('[data-service="7"] button').first().click();
    await page.locator('dialog[open]').waitFor();
  }],
  ['restore'], ['rescue-card', 'restore?q=card'], ['backups'], ['config'], ['updates'], ['permissions'], ['shares'], ['tailscale'], ['ai'],
].filter(([name]) => only.length === 0 || only.includes(name));

const browser = await chromium.launch({ ...(process.env.BROWSER && { executablePath: process.env.BROWSER }), args: ['--no-sandbox'] });
const wrong = [];

async function shoot([name, route = name, act], scheme, lang) {
  const id = `${name}.${scheme}.${lang === 'ar' ? 'rtl' : 'ltr'}`;
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 }, colorScheme: scheme, reducedMotion: 'reduce' });
  await ctx.addInitScript(([l, t]) => {
    localStorage.setItem('hearth.session', 'a'.repeat(43));
    localStorage.setItem('hearth.lang', l);
    localStorage.setItem('hearth.theme', t);
  }, [lang, scheme]);
  const page = await ctx.newPage();
  page.setDefaultTimeout(15_000);
  page.on('pageerror', (e) => wrong.push(`${id}: ${e.message}`));
  await page.route('**/api/v1/**', (r) => {
    const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
    const hit = answers[path] ?? basic[path];
    if (hit) return r.fulfill({ json: hit });
    wrong.push(`${id}: no answer for ${path}`);
    return r.fulfill({ status: 404, json: { error: 'no answer here' } });
  });
  await page.routeWebSocket(/\/api\/v1\/ws$/, (ws) => {
    ws.onMessage((raw) => {
      const m = JSON.parse(String(raw));
      const data = m.op === 'sub' && { metrics: sample, services: units, docker: snapshot }[m.topic];
      if (data) ws.send(JSON.stringify({ topic: m.topic, data }));
    });
  });
  try {
    await page.goto(`${base}/#/${route}`);
    await page.locator('main h1').first().waitFor();
    await page.waitForLoadState('networkidle');
    if (act) await act(page);
    await page.waitForTimeout(250);
    if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) wrong.push(`${id}: wider than the window`);
    await page.evaluate(axeSource);
    const found = await page.evaluate(() => window.axe.run(document, { resultTypes: ['violations'] }));
    for (const v of found.violations) if (v.impact === 'serious' || v.impact === 'critical') wrong.push(`${id}: ${v.id}: ${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')}`);
  } catch (e) {
    wrong.push(`${id}: ${String(e).split('\n')[0]}`);
  }
  await page.screenshot({ path: join(out, `${id}.jpg`), type: 'jpeg', quality: 78 });
  await ctx.close();
}

const jobs = screens.flatMap((s) => ['dark', 'light'].flatMap((c) => ['en', 'ar'].map((l) => () => shoot(s, c, l))));
const count = jobs.length;
await Promise.all(Array.from({ length: 3 }, async () => {
  for (let job = jobs.shift(); job; job = jobs.shift()) await job();
}));
await browser.close();
if (wrong.length > 0) {
  console.error([...new Set(wrong)].join('\n'));
  process.exit(1);
}
console.log(`plus: ${count} pictures, no serious or critical violations`);
