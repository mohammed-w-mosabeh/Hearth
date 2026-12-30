import { tr } from './tr';

// Invented data for the prototypes of docs/specs/plus.md. No real service,
// address, path or secret; addresses are from private or documentation ranges.
export type State = 'up' | 'slow' | 'login' | 'down' | 'stopped' | 'paused' | 'unchecked';
export const tone: Record<State, string> = { up: 'd-ok', slow: 'd-warn', login: 'd-ok', down: 'd-crit', stopped: 'd-crit', paused: 'd-muted', unchecked: 'd-muted' };
export const word = (s: State): string =>
  ({
    up: tr('● Up', '● تعمل'),
    slow: tr('◐ Slow', '◐ بطيئة'),
    login: tr('◆ Asks for login', '◆ تطلب الدخول'),
    down: tr('▲ Down', '▲ لا ترد'),
    stopped: tr('■ Container stopped', '■ الحاوية متوقفة'),
    paused: tr('‖ Paused', '‖ الفحص موقوف'),
    unchecked: tr('○ Not checked', '○ لم تُفحص'),
  })[s];

export interface Tile { name: string; state: State; icon?: string; ms?: number; pin?: number; card?: [string, string, string][] }
export const groups: { en: string; ar: string; tiles: Tile[] }[] = [
  { en: 'Everyday', ar: 'يومي', tiles: [
    { name: 'Photos', state: 'stopped', icon: 'photo', pin: 1 },
    { name: 'Notes', state: 'up', icon: 'book', ms: 24, pin: 2 },
    { name: 'Feeds', state: 'up', ms: 31, card: [['128', 'unread', 'غير مقروء'], ['42', 'feeds', 'مصدرًا']] },
    { name: 'Recipes', state: 'login', ms: 18 },
  ] },
  { en: 'Media', ar: 'وسائط', tiles: [
    { name: 'Films', state: 'up', icon: 'film', ms: 40, pin: 3, card: [['2', 'streams', 'بث'], ['614', 'films', 'فيلمًا']] },
    { name: 'Music', state: 'slow', icon: 'music', ms: 2140 },
  ] },
  { en: 'Machines', ar: 'أجهزة', tiles: [
    { name: 'NAS', state: 'up', icon: 'server', ms: 6, card: [['71%', 'full', 'ممتلئ'], ['34 °C', 'disks', 'الأقراص']] },
    { name: 'Router', state: 'unchecked', icon: 'network' },
    { name: 'Printer', state: 'paused' },
  ] },
];
export const hosts = [
  { en: 'This machine', ar: 'هذا الجهاز', addr: '127.0.0.1', n: 5 },
  { en: 'NAS', ar: 'خادم التخزين', addr: '192.168.1.20, 100.64.0.7', n: 3 },
  { en: 'Router', ar: 'الموجّه', addr: '192.168.1.1', n: 1 },
];
export const imported = [
  { name: 'Films', addr: 'http://192.168.1.20:8096', ok: true, en: 'Key found: goes to the secret store, ••••', ar: 'وُجد مفتاح: يُحفظ مع الأسرار، ••••' },
  { name: 'Feeds', addr: 'http://192.168.1.20:8081', ok: true, en: '', ar: '' },
  { name: 'Wiki', addr: 'http://wiki.example', ok: true, en: 'Icon not found, a letter is used', ar: 'لم توجد الأيقونة، ويُستخدم الحرف الأول' },
  { name: 'Shell', addr: 'javascript:…', ok: false, en: 'Refused: this kind of link is not allowed', ar: 'مرفوض: هذا النوع من الروابط غير مسموح' },
];
export const points = [
  { when: '2026-12-22 18:04', full: false, en: 'Before 14 updates', ar: 'قبل 14 تحديثًا', size: '86 MB', ok: true },
  { when: '2026-12-20 09:30', full: true, en: 'Before a new kernel', ar: 'قبل نواة جديدة', size: '9.4 GB', ok: true, pin: true },
  { when: '2026-12-18 21:11', full: false, en: 'Update made in a terminal', ar: 'تحديث من الطرفية', size: '12 MB', ok: false },
];
export const runs = [
  { when: '2026-12-23 02:10', files: 312, size: '418 MB', ok: true },
  { when: '2026-12-22 02:10', files: 95, size: '61 MB', ok: true },
  { when: '2026-12-21 02:14', files: 0, size: '—', ok: false },
];
export const changes = [
  { en: 'openssh-server was updated', ar: 'حُدّث openssh-server', kind: 'pkg', when: '18:04', files: ['/etc/ssh/sshd_config'] },
  { en: 'Hearth: undid a change', ar: '‏Hearth: تراجع عن تغيير', kind: 'hearth', when: '14:20', files: ['/etc/hosts'] },
  { en: 'Changed by hand', ar: 'تغيير يدوي', kind: 'hand', when: '11:47', files: ['/etc/fstab', '/etc/shadow'] },
];
export const updates = [
  { name: 'firefox-esr', now: '140.5', next: '140.6', en: 'Security update, ready', ar: 'تحديث أمني جاهز', tone: 'd-ok', fix: null },
  { name: 'nginx', now: '1.26.3', next: '1.28.0', en: 'You are holding it since 2026-11-02', ar: 'أنت تثبّته منذ ⁨2026-11-02⁩', tone: 'd-warn', fix: ['Unhold', 'إلغاء التثبيت'] },
  { name: 'libreoffice', now: '25.2.3', next: '25.2.6', en: 'Needs 2 new packages, so a plain upgrade keeps it back', ar: 'يحتاج حزمتين جديدتين، لذلك تؤجله الترقية العادية', tone: 'd-warn', fix: ['See the full upgrade', 'عرض الترقية الكاملة'] },
  { name: 'example-tool', now: '2.1', next: '—', en: 'Installed by hand from a .deb: no updates will come', ar: 'ثُبّت يدويًا من ملف ‎.deb ولن تصله تحديثات', tone: 'd-muted', fix: null },
] as const;
export const devices = [
  { name: 'laptop', ip: '100.64.0.2', en: '● Online, direct', ar: '● متصل مباشرة', tone: 'd-ok' },
  { name: 'nas', ip: '100.64.0.7', en: '◐ Online, through a relay', ar: '◐ متصل عبر وسيط', tone: 'd-warn' },
  { name: 'phone', ip: '100.64.0.9', en: '○ Last seen 3 days ago', ar: '○ آخر ظهور قبل 3 أيام', tone: 'd-muted' },
];
export const clients = [
  { name: 'Claude Code', leaves: true, used: '09:41', exp: '2027-03-23' },
  { name: 'ollmcp', leaves: false, used: '—', exp: '2027-01-23' },
];
