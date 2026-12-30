import { describe, expect, it } from 'vitest';
import checkGo from '../../../internal/homepage/check.go?raw';
import whyGo from '../../../internal/homepage/why.go?raw';
import en from './i18n/launcher.en.json';
import { fold } from './fold';
import { addressOf, safeLink, targetOf, type Host, type Service, type Status } from './launch';
import {
  builtinName, draftOf, emptyDraft, engines, fill, find, fingerprint, hostOf, initial, isBad, lines, otherAddresses, readSearch,
  searchLink, shapes, shownState, typedAddress, webSearch, type Found,
} from './launcher';

const svc = (id: number, part: Partial<Service> = {}): Service => {
  const url = part.url ?? `http://nas.lan:${8000 + id}/`;
  return { ...emptyDraft(), opens: 0, opened_at: 0, id, name: `s${id}`, position: id, host_id: 1, urls: [url, ...(part.more_urls ?? [])], ...part, url };
};
const st = (part: Partial<Status>): Status => ({ state: 'up', latency_ms: 1, since: 1, time: 1, ...part });
const hosts: Host[] = [{ id: 1, name: 'NAS', self: false, addresses: ['nas.lan'] }, { id: 2, name: 'جهازي', self: true, addresses: [] }];

describe('links', () => {
  it('opens only what the server would save', () => {
    for (const u of ['http://nas:1/', 'https://a.lan/x?y#z', 'ssh://nas', 'sftp://nas/x', 'smb://nas/share', 'vnc://nas:5900', 'rdp://nas']) expect(safeLink(u), u).toBe(u);
    for (const u of ['javascript:alert(1)', 'data:text/html,x', 'file:///etc/passwd', 'ftp://a/', 'http://', 'http://me:pw@nas/', 'http://me@nas/', 'nas', '//nas/', '', ' http://nas/', 'http://a b/', 'http://a\\@b/', 'java\nscript:alert(1)', 'blob:http://a/x'])
      expect(safeLink(u), u).toBeNull();
  });
  it('opens the address that answered, if it is still saved', () => {
    const s = svc(1, { url: 'http://a/', more_urls: ['http://b/'] });
    expect(addressOf(s)).toBe('http://a/');
    expect(addressOf(s, st({ url: 'http://b/' }))).toBe('http://b/');
    expect(addressOf(s, st({ url: 'http://evil/' }))).toBe('http://a/');
    expect(otherAddresses(s, st({ url: 'http://b/' }))).toEqual(['http://a/']);
  });
  it('opens a new tab for pages only', () => {
    expect(targetOf('http://a/', false)).toBe('_blank');
    expect(targetOf('http://a/', true)).toBeUndefined();
    expect(targetOf('ssh://a', false)).toBeUndefined();
  });
});

describe('states', () => {
  it('say paused and unchecked before what an old check said', () => {
    expect(shownState(svc(1, { paused: true }), st({ state: 'down' }))).toBe('paused');
    expect(shownState(svc(1, { health_check: false }), undefined)).toBe('unchecked');
    expect(shownState(svc(1), undefined)).toBe('waiting');
    expect(shownState(svc(1), st({ state: 'login' }))).toBe('login');
  });
  it('have a shape of their own and a word each', () => {
    expect(new Set(Object.values(shapes)).size).toBe(Object.keys(shapes).length);
    for (const s of Object.keys(shapes)) expect(Object.hasOwn(en, `launch.s.${s}`), s).toBe(true);
    expect(isBad('login')).toBe(false);
    expect(isBad('stopped')).toBe(true);
  });
});

describe('search', () => {
  const all = [
    svc(1, { name: 'Photos', alias: 'immich', group: 'Family', tags: ['pictures'] }),
    svc(2, { name: 'Jellyfin', url: 'http://127.0.0.1:8096/', host_id: 2 }),
    svc(3, { name: 'مكتبة الصور', group: 'المنزل' }),
    svc(4, { name: 'Phone book', description: 'who to call' }),
  ];
  const ids = (q: string): number[] => find(all, hosts, q).map((s) => s.id);
  it('looks in every field, names first', () => {
    expect(ids('pho')).toEqual([1, 4]);
    expect(ids('book')).toEqual([4]);
    expect(ids('immich')).toEqual([1]);
    expect(ids('pictures')).toEqual([1]);
    expect(ids('8096')).toEqual([2]);
    expect(ids('nas')).toEqual([1, 3, 4]);
    expect(ids('photos nas')).toEqual([1]);
    expect(ids('photos 8096')).toEqual([]);
    expect(ids('')).toEqual([1, 2, 3, 4]);
  });
  it('forgives small typos, not short words or other ones', () => {
    for (const q of ['jelyfin', 'jellyfn', 'jellfyin', 'jellyfim', 'JELLYFIN']) expect(ids(q), q).toEqual([2]);
    expect(ids('photso')).toEqual([1]);
    expect(ids('xyz')).toEqual([]);
    expect(ids('kellyfin')).toEqual([]);
  });
  it('treats Arabic letter forms as equal', () => {
    for (const q of ['مكتبه', 'مَكتبة', 'الصور', 'جهازى', 'جهازي'.replace('ج', 'ج')]) expect(ids(q).length, q).toBe(1);
    expect(fold('أإآٱ ؤ ئ ى ة ـ ٣')).toBe('اااا و ي ي ه  3');
    expect(fold('Café')).toBe('cafe');
  });
  it('stays quick with 200 services', () => {
    const many = Array.from({ length: 200 }, (_, i) => svc(i, { name: `Service number ${i}`, description: 'x'.repeat(200) }));
    const t0 = performance.now();
    for (const q of ['s', 'numbre', 'nothing here', '199']) find(many, hosts, q);
    expect(performance.now() - t0).toBeLessThan(400);
  });
});

describe('what was typed', () => {
  it('is an address or not', () => {
    const good: Record<string, string> = {
      '192.168.1.20:3000': 'http://192.168.1.20:3000', 'nas.local': 'http://nas.local', 'nas:8080/x': 'http://nas:8080/x', localhost: 'http://localhost',
      'example.org/a?b=c': 'https://example.org/a?b=c', 'example.org:443': 'https://example.org:443', '[fd00::1]:80': 'http://[fd00::1]:80', ' https://a.lan/ ': 'https://a.lan/', 'ssh://nas': 'ssh://nas',
    };
    for (const [k, v] of Object.entries(good)) expect(typedAddress(k), k).toBe(v);
    for (const v of ['', 'jellyfin', 'two words', 'javascript:alert(1)', 'javascript://x/%0aalert(1)', 'file:///etc', 'me@nas.local', 'v1.2', '/x', '?q', 'nas:99999']) expect(typedAddress(v), v).toBeNull();
  });
  it('searches only with an engine the user chose', () => {
    expect(webSearch('some words', readSearch(null))).toEqual({ byPrefix: null, plain: null });
    const set = readSearch({ search: engines[0]?.url, prefixes: [{ prefix: 'W', url: 'https://w.example/%s/x' }, 3] });
    expect(set.prefixes.length).toBe(1);
    expect(webSearch('w a/b&c', set).byPrefix).toEqual({ url: 'https://w.example/a%2Fb%26c/x', engine: 'w.example', text: 'a/b&c' });
    expect(webSearch('w', set).byPrefix).toBeNull();
    expect(webSearch("$& $'", set).plain?.url).toBe("https://duckduckgo.com/?q=%24%26%20%24'");
  });
  it('never searches through something else than a web page', () => {
    for (const u of ['javascript:%s', 'ssh://%s', 'x%s', '']) expect(searchLink(u, 'a'), u).toBeNull();
    for (const e of engines) expect(searchLink(e.url, 'a'), e.name).toContain('a');
  });
});

describe('the form', () => {
  const found: Found = { url: 'http://nas:1/', name: 'Recipes', icon: 'builtin:book', status: st({}), host_name: 'nas' };
  it('fills what the user left alone', () => {
    expect(fill(emptyDraft(), found, null)).toMatchObject({ url: 'http://nas:1/', name: 'Recipes', icon: 'builtin:book' });
    expect(fill({ ...emptyDraft(), name: 'Mine' }, found, null).name).toBe('Mine');
    expect(fill({ ...emptyDraft(), name: 'Recipes' }, { ...found, name: 'Other' }, found).name).toBe('Other');
    expect(fill(emptyDraft(), { ...found, name: 'x'.repeat(200) }, null).name.length).toBe(80);
  });
  it('sends only what the server takes', () => {
    const d = draftOf(svc(3, { pin: 4, icon_data: 'data:x' }));
    expect(d.pin).toBe(4);
    for (const k of ['id', 'position', 'host_id', 'urls', 'icon_data']) expect(k in d, k).toBe(false);
  });
  it('reads lists, icons and fingerprints', () => {
    expect(lines(' a, b\n\nb، c ')).toEqual(['a', 'b', 'c']);
    expect(builtinName('builtin:globe')).toBe('globe');
    expect(builtinName('builtin:nope')).toBeNull();
    expect(builtinName('upload:abc')).toBeNull();
    expect(fingerprint('abcdef0123')).toBe('abcd ef01 23');
    expect(hostOf('http://nas.local:5000/x')).toBe('nas.local:5000');
    expect(hostOf('nope')).toBe('nope');
    expect([initial(' éa'), initial(''), initial('🎬x')]).toEqual(['É', '?', '🎬']);
  });
});

// Every answer the server can give has its words (internal/homepage/why.go).
it('explains every reason, fact and fix', () => {
  const go = whyGo + checkGo;
  const reasons = [...go.matchAll(/^\tWhy\w+\s+=\s+"(\w+)"/gm)].map((m) => m[1]);
  const facts = [...go.matchAll(/\bfact\("(\w+)"/g)].map((m) => m[1]).filter((k) => k !== 'where');
  const fixes = [...go.matchAll(/\bfix\("(\w+)"/g)].map((m) => m[1]);
  expect(reasons.length).toBeGreaterThan(12);
  for (const r of reasons) expect([`launch.w.${r}`, r === 'firewall' ? 'launch.w.firewall.here' : `launch.w.${r}.do`].filter((k) => !Object.hasOwn(en, k)), r).toEqual([]);
  for (const f of facts) expect(Object.hasOwn(en, `launch.k.${f}`), f).toBe(true);
  for (const f of fixes) expect(Object.hasOwn(en, `launch.x.${f}`), f).toBe(true);
});
