// Invented answers for Fusha's screens. No path, name or size here comes
// from a real machine.
const now = Date.now();
const day = 86400000;
const MB = 1e6;
const GB = 1e9;
const ago = (d) => new Date(now - d * day).toISOString();
const H = '/home/alex';

const scan = { id: 7, scope: 'user', root: H, status: 'done', files: 412388, dirs: 58211, bytes: 187 * GB, errors: 2, started: ago(0.1), finished: ago(0.1) };

const summary = {
  trash: { count: 31, bytes: 1.7 * GB, oldest: ago(88), old: 12 },
  mounts: [
    {
      path: '/', size: 512 * GB, used: 466 * GB, free: 24 * GB, low: true, full_days: 19,
      reclaim: { rebuild: 9.1 * GB, redownload: 21.4 * GB, restorable: 14.8 * GB, permanent: 3.2 * GB },
      gap: { scanned: 431 * GB, ghost: 1.4 * GB, reserved: 22 * GB, other: 11.6 * GB, snapshots: false },
    },
    { path: '/data', size: 1000 * GB, used: 410 * GB, free: 590 * GB, low: false, reclaim: {} },
  ],
  user: scan,
  metered: true,
  held: { count: 2, bytes: 1.9 * GB },
};

const f = (id, group, category, title, bytes, label, more = {}) => ({
  id, category, group, title, bytes, shared: 0, label, confidence: 'exact', why: category, preselect: label === 'rebuild', low: group !== 'system' && (label === 'rebuild' || label === 'redownload'), ...more,
});
const findings = [
  f(1, 'projects', 'artifact', 'shop-web: .next', 1.9 * GB, 'rebuild', { path: `${H}/code/shop-web/.next`, last_activity: ago(94) }),
  f(2, 'projects', 'artifact', 'shop-web: node_modules', 1.4 * GB, 'redownload', { path: `${H}/code/shop-web/node_modules`, last_activity: ago(94), shared: 0.9 * GB, hint: 'pnpm install --frozen-lockfile', preselect: true }),
  f(3, 'projects', 'artifact', 'renderer: target', 5.2 * GB, 'rebuild', { path: `${H}/code/renderer/target`, last_activity: ago(41) }),
  f(4, 'projects', 'artifact', 'dashboard: node_modules', 780 * MB, 'redownload', { path: `${H}/code/dashboard/node_modules`, last_activity: ago(0), in_use_by: 'node', preselect: false }),
  f(5, 'projects', 'artifact', 'old-notes: build', 210 * MB, 'rebuild', { path: `${H}/code/old-notes/build`, last_activity: ago(300), confidence: 'heuristic', preselect: false }),
  f(10, 'tools', 'cache', 'npm', 2.3 * GB, 'redownload', { path: `${H}/.npm/_cacache`, command: 'npm cache clean --force', metered: true, preselect: false }),
  f(11, 'tools', 'cache', 'Go build cache', 2.0 * GB, 'rebuild', { path: `${H}/.cache/go-build`, command: 'go clean -cache' }),
  f(12, 'tools', 'cache', 'uv', 1.1 * GB, 'redownload', { path: `${H}/.cache/uv`, command: 'uv cache prune', upto: true, preselect: false }),
  f(13, 'tools', 'cache', 'Gradle', 3.4 * GB, 'redownload', { path: `${H}/.gradle/caches`, in_use_by: 'Gradle daemon', preselect: false }),
  f(14, 'ai', 'ai_model', 'Hugging Face: example/small-7b', 14.2 * GB, 'redownload', { path: `${H}/.cache/huggingface/hub/models--example--small-7b`, metered: true, preselect: false }),
  f(15, 'editors', 'editor', 'IDE 2025.1', 1.2 * GB, 'rebuild', { path: `${H}/.cache/JetBrains/IDE2025.1`, last_activity: ago(210) }),
  f(16, 'editors', 'workspace', 'Editor data of old-shop', 84 * MB, 'restorable', { path: `${H}/.config/Code/User/workspaceStorage/3f1c`, note: 'It can hold chat history.', preselect: false }),
  f(17, 'desktop', 'thumbnail', 'Thumbnails', 340 * MB, 'rebuild', { path: `${H}/.cache/thumbnails` }),
  f(18, 'desktop', 'browser_cache', 'Firefox', 910 * MB, 'redownload', { path: `${H}/.cache/mozilla/firefox`, in_use_by: 'firefox-esr', preselect: false }),
  f(20, 'files', 'large_file', 'holiday-raw.tar', 9.6 * GB, 'restorable', { path: `${H}/Videos/holiday-raw.tar`, last_activity: ago(420), preselect: false }),
  f(21, 'files', 'installer', 'debian-13-netinst.iso', 790 * MB, 'restorable', { path: `${H}/Downloads/debian-13-netinst.iso`, last_activity: ago(120), preselect: false }),
  f(30, 'system', 'apt', 'apt archives', 1.3 * GB, 'redownload', { command: 'apt-get clean', preselect: true }),
  f(31, 'system', 'journal', 'System journal', 2.1 * GB, 'permanent', { preselect: false }),
  f(32, 'system', 'flatpak', 'org.example.Platform 23.08', 640 * MB, 'redownload', { command: 'flatpak uninstall --unused', preselect: false }),
  f(33, 'docker', 'docker_volume', 'Volume 9f3a61c2', 410 * MB, 'permanent', { preselect: false }),
  f(34, 'docker', 'docker_volume', 'Volume shop_db', 1.8 * GB, 'permanent', { alone: true, why: 'docker_named', preselect: false }),
  f(35, 'docker', 'docker_build', 'BuildKit', 4.4 * GB, 'rebuild', { shared: 0.6 * GB, upto: true }),
  f(37, 'docker', 'docker_log', 'shop-web-1', 640 * MB, 'permanent', { readonly: true, preselect: false, container: 'c0ffee' }),
  f(38, 'docker', 'docker_volume', 'notes_db', 220 * MB, 'permanent', { readonly: true, preselect: false, app: 'notes' }),
  f(36, 'docker', 'docker_image', 'example/shop:1.2', 1.2 * GB, 'redownload', { last_activity: ago(60), preselect: false }),
];

const p = (id, name, types, source, artifacts, last, git, more = {}) => ({ id, path: `${H}/code/${name}`, types, source: source * MB, artifacts: artifacts * GB, last_activity: ago(last), git, running: false, keep: false, ...more });
const projects = [
  p(1, 'renderer', ['rust'], 48, 5.2, 41, 'clean', { rebuild: 'cargo build' }),
  p(2, 'shop-web', ['node'], 31, 3.3, 94, 'clean', { rebuild: 'pnpm install --frozen-lockfile' }),
  p(3, 'dashboard', ['node', 'php'], 22, 0.78, 0, 'dirty', { running: true, rebuild: 'npm ci' }),
  p(4, 'old-notes', ['python'], 4, 0.21, 300, 'none', { keep: true }),
];

let next = 100;
const n = (name, bytes, kind, children, more = {}) => ({ id: next++, name, bytes: bytes * GB, files: 100, kind, ...(children && { children }), ...more });
const root = {
  ...n('alex', 187, 'folder', [
    n('code', 58, 'folder', [
      n('renderer', 21, 'project', [n('target', 15, 'artifact', [n('debug', 9, 'artifact', null, { label: 'rebuild' })], { label: 'rebuild' }), n('.git', 5, 'git')]),
      n('shop-web', 18, 'project', [n('node_modules', 9, 'artifact', null, { label: 'redownload' }), n('.next', 7, 'artifact', null, { label: 'rebuild' })]),
      n('dashboard', 12, 'project', [n('node_modules', 8, 'artifact', null, { label: 'redownload' })]),
    ]),
    n('.cache', 41, 'cache', [
      n('huggingface', 22, 'cache', [n('hub', 22, 'cache', null, { label: 'redownload' })], { label: 'redownload' }),
      n('go-build', 9, 'cache', null, { label: 'rebuild' }),
      n('uv', 6, 'cache', null, { label: 'redownload' }),
    ]),
    n('Videos', 38, 'media', [n('holiday-raw.tar', 24, 'archive', null, { label: 'restorable' }), n('clips', 12, 'media')]),
    n('.local', 22, 'app', [n('share', 21, 'app', [n('Steam', 14, 'app'), n('Trash', 4, 'trash')])]),
    n('Pictures', 14, 'media'),
    n('Downloads', 9, 'folder', [n('debian-13-netinst.iso', 4, 'archive', null, { label: 'restorable' })]),
    n('Documents', 3, 'folder'),
  ], { more: { n: 38, bytes: 2 * GB } }),
  id: 0,
};

const step = (id, method, status) => {
  const x = findings.find((v) => v.id === id);
  return { finding: id, title: x.title, path: x.path, bytes: x.bytes - x.shared, label: x.label, method, ...(status && { status }) };
};

const get = {
  '/hissa/status': { available: false, unavailable: 'not_installed', state: 'off', paused: false, network: { connected: false } },
  '/fusha/summary': summary,
  '/fusha/findings': { items: findings },
  '/fusha/projects': { items: projects },
  '/fusha/ghost': {
    items: [
      { pid: 4120, name: 'example-db', container: 'c3'.repeat(32), path: '/var/lib/example/log.3 (deleted)', bytes: 1.1 * GB },
      { pid: 1313, name: 'exampled', unit: 'exampled.service', path: '/var/log/exampled.log (deleted)', bytes: 290 * MB },
      { pid: 9001, name: 'player', path: `${H}/.cache/player/stream.tmp (deleted)`, bytes: 64 * MB },
    ],
  },
  '/fusha/growth': {
    mount: '/home',
    days: Array.from({ length: 30 }, (_, i) => ({ day: ago(29 - i).slice(0, 10), bytes: (158 + i + 3 * Math.sin(i / 2)) * GB })),
    grew: [
      { category: 'cache', bytes: 6.3 * GB, now: 41 * GB },
      { category: 'artifact', bytes: 3.1 * GB, now: 39 * GB },
      { category: 'trash', bytes: -1.2 * GB, now: 4 * GB },
    ],
    events: [{ at: ago(3), source: 'packages', n: 41, title: 'example-ide' }, { at: ago(5), source: 'containers', n: 2, title: 'example-db' }],
  },
  '/fusha/ops': {
    held: [
      { id: 51, title: 'blog: node_modules', path: `${H}/code/blog/node_modules`, bytes: 620 * MB, until: ago(-2.2) },
      { id: 52, title: 'talk-recording.mkv', path: `${H}/Videos/talk-recording.mkv`, bytes: 1.3 * GB, until: ago(-0.4) },
    ],
    past: [
      { id: 12, at: ago(0.8), status: 'failed', freed: 2.0 * GB, steps: [step(11, 'command', 'done'), { ...step(3, 'hold', 'failed'), error: 'changed' }, step(30, 'broker', 'pending')] },
      { id: 11, at: ago(9), status: 'done', freed: 1.9 * GB, steps: [step(1, 'hold', 'done')] },
    ],
  },
  '/fusha/settings': {
    hold_days: 3, project_days: 14, large_mb: 500, nightly: false, auto_hold: false, show_metered: false,
    apt_mode: 'clean', journal_mb: 500, journal_days: 0, core_days: 7, docker_days: 30, trash_days: 30, exclude: [`${H}/VMs`],
  },
  '/fusha/keep': { items: [{ id: 1, path: `${H}/code/old-notes` }] },
  '/fusha/packages': { items: [{ id: 'linux-image-6.12.9-amd64', kind: 'kernel', bytes: 540 * MB }, { id: 'example-tools', kind: 'config', bytes: 2 * MB }] },
};

const plan = {
  id: 13, token: 'x', mode: 'hold', now: 6.7 * GB, later: 8.3 * GB, confirm: 'Volume 9f3a61c2',
  steps: [step(11, 'command'), step(35, 'docker'), step(1, 'hold'), step(3, 'hold'), step(2, 'hold'), step(30, 'broker'), step(33, 'docker')],
  refused: [{ title: 'dashboard: node_modules', reason: 'in_use' }],
};

/** The answer to a request, or undefined when it is not one of Fusha's. */
export function fusha(method, path) {
  if (path === '/fusha/tree') return { scan: 7, path: [{ id: 0, name: H }], node: root };
  if (method === 'POST' && path === '/fusha/plans') return plan;
  return method === 'GET' ? get[path] : undefined;
}
