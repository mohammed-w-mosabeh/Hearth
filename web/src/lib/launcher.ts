// The Launcher page: states, search, groups, and the add form.

import { fold } from './fold';
import { addressOf, isWeb, safeLink, type Host, type Service, type State, type Status } from './launch';

/** What a tile shows: a server state, or why there is none. */
export type Shown = State | 'paused' | 'unchecked' | 'waiting';

export function shownState(s: Service, st: Status | undefined): Shown {
  if (s.paused) return 'paused';
  if (!s.health_check) return 'unchecked';
  return st?.state ?? 'waiting';
}

/** Never colour alone: every state has its shape. */
export const shapes: Record<Shown, string> = {
  up: '●', slow: '◐', login: '◆', warn: '▲', down: '■', offline: '▼', stopped: '□', paused: '‖', unchecked: '–', waiting: '○',
};

/** The states with something to explain. */
export const isBad = (s: Shown): boolean => s === 'down' || s === 'offline' || s === 'stopped' || s === 'warn';

/** "nas.local:5000" of an address. */
export function hostOf(u: string): string {
  try {
    return new URL(u).host || u;
  } catch {
    return u;
  }
}

/** A group's colour is a mark beside its name, at 3:1 on both themes. */
export const GROUP_COLOUR: Readonly<Record<string, string>> = {
  amber: '#b8740f', red: '#c9483f', green: '#3c8a4f', teal: '#2a8a8a', blue: '#3f7fc4', violet: '#8a63c9', pink: '#c2508f', grey: '#7d776e',
};

/** How many edits (a letter more, less, wrong, or two swapped) turn a into
 *  the start of b, or max + 1 when it takes more. */
function typos(a: string, b: string, max: number): number {
  let before: number[] = [];
  let row = Array.from({ length: b.length + 1 }, (_, j) => j);
  for (let i = 1; i <= a.length; i++) {
    const next = [i];
    for (let j = 1; j <= b.length; j++) {
      const same = a[i - 1] === b[j - 1];
      let v = Math.min((row[j] as number) + 1, (next[j - 1] as number) + 1, (row[j - 1] as number) + (same ? 0 : 1));
      if (i > 1 && j > 1 && a[i - 1] === b[j - 2] && a[i - 2] === b[j - 1]) v = Math.min(v, (before[j - 2] as number) + 1);
      next.push(v);
    }
    if (Math.min(...next) > max) return max + 1;
    before = row;
    row = next;
  }
  return Math.min(...row);
}

const words = (s: string): string[] => s.split(/[\s./:@_-]+/).filter(Boolean);

/** How well one word of the query fits (lower is better), or null. */
function fit(word: string, name: string, rest: string): number | null {
  if (name.startsWith(word)) return 0;
  if (words(name).some((w) => w.startsWith(word))) return 1;
  if (name.includes(word)) return 2;
  if (rest.includes(word)) return 3;
  const max = word.length >= 8 ? 2 : word.length >= 4 ? 1 : 0;
  return max > 0 && words(`${name} ${rest}`).some((w) => w[0] === word[0] && typos(word, w, max) <= max) ? 4 : null;
}

/** Services that match every word of query in name, short name, tags,
 *  group, host or address, best first. */
export function find(services: Service[], hosts: Host[], query: string): Service[] {
  const wanted = fold(query).split(/\s+/).filter(Boolean);
  const list = [...services].sort((a, b) => a.position - b.position || a.id - b.id);
  if (wanted.length === 0) return list;
  const names = new Map(hosts.map((h) => [h.id, h.name]));
  const hits: { s: Service; at: number }[] = [];
  for (const s of list) {
    const name = fold(s.name);
    const rest = fold([s.alias, s.group, ...s.tags, names.get(s.host_id) ?? '', ...s.urls, s.description].join(' '));
    let at = 0;
    for (const w of wanted) {
      const f = fit(w, name, rest);
      if (f === null) {
        at = -1;
        break;
      }
      at += f;
    }
    if (at >= 0) hits.push({ s, at });
  }
  return hits.sort((a, b) => a.at - b.at).map((h) => h.s);
}

/** The link typed in the filter box, or null when it is not an address. */
export function typedAddress(typed: string): string | null {
  const v = typed.trim();
  if (v === '' || /\s/.test(v)) return null;
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(v)) return safeLink(v);
  const m = /^(\[[0-9a-f:.]+\]|[^/:?#@[\]]+)(:\d{1,5})?([/?#].*)?$/i.exec(v);
  const host = m?.[1];
  if (!host) return null;
  const ip = host.startsWith('[') || /^\d{1,3}(\.\d{1,3}){3}$/.test(host);
  const local = ip || m[2] !== undefined || host === 'localhost' || /\.(local|lan|home|internal|localdomain|arpa)$/i.test(host);
  if (!local && !/[^.]\.[a-z\u0080-\uffff][^.]+$/i.test(host)) return null;
  return safeLink(`${m[2] === ':443' || !local ? 'https' : 'http'}://${v}`);
}

/** The setting "launcher" (internal/api validateLauncher). */
export interface SearchSettings {
  search: string; // "" for none, else an address with %s for the words
  prefixes: { prefix: string; url: string }[];
}

export const noSearch: SearchSettings = { search: '', prefixes: [] };

export function readSearch(v: unknown): SearchSettings {
  const o = (v ?? {}) as Partial<SearchSettings>;
  return {
    search: typeof o.search === 'string' ? o.search : '',
    prefixes: Array.isArray(o.prefixes) ? o.prefixes.filter((p) => typeof p?.prefix === 'string' && typeof p.url === 'string') : [],
  };
}

export const engines: { name: string; url: string }[] = [
  { name: 'DuckDuckGo', url: 'https://duckduckgo.com/?q=%s' },
  { name: 'Startpage', url: 'https://www.startpage.com/sp/search?query=%s' },
  { name: 'Google', url: 'https://www.google.com/search?q=%s' },
  { name: 'Bing', url: 'https://www.bing.com/search?q=%s' },
];

/** The address of a web search, or null when none is chosen. */
export function searchLink(template: string, text: string): string | null {
  if (template === '' || text === '') return null;
  const u = safeLink(template.replace('%s', () => encodeURIComponent(text)));
  return u !== null && isWeb(u) ? u : null;
}

export interface Search {
  url: string;
  engine: string; // the site it goes to
  text: string;
}

/** What "gh words" or plain words would search for. byPrefix: one of the
 *  user's own prefixes was typed. */
export function webSearch(typed: string, set: SearchSettings): { byPrefix: Search | null; plain: Search | null } {
  const v = typed.trim();
  const m = /^(\S+)\s+(.+)$/.exec(v);
  const own = m ? set.prefixes.find((p) => fold(p.prefix) === fold(m[1] as string)) : undefined;
  const make = (template: string, text: string): Search | null => {
    const url = searchLink(template, text);
    return url === null ? null : { url, engine: hostOf(url), text };
  };
  return { byPrefix: own && m ? make(own.url, m[2] as string) : null, plain: make(set.search, v) };
}

/** What POST and PUT /launcher/services take. */
export type Draft = Omit<Service, 'id' | 'position' | 'host_id' | 'urls' | 'icon_data' | 'opens' | 'opened_at'>;

export const emptyDraft = (): Draft => ({
  name: '', url: '', description: '', icon: '', group: '', container: '', health_check: true, check_port: 0, more_urls: [], alias: '', tags: [],
  same_tab: false, pin: 0, parent_id: 0, paused: false, alert: false, check_path: '', check_method: '', check_codes: '', check_timeout: 0,
  login_down: false, cert_sha: '', size: '', favourite: false, hidden: false, card: null,
});

export function draftOf(s: Service): Draft {
  const out = emptyDraft();
  for (const k of Object.keys(out) as (keyof Draft)[]) (out as Record<string, unknown>)[k] = s[k];
  return out;
}

/** The answer of POST /launcher/look. */
export interface Found {
  url: string;
  name: string;
  title?: string;
  app?: string;
  icon: string;
  icon_data?: string; // the app's own picture
  status: Status;
  host_id?: number;
  host_name: string;
  existing?: string;
  cert_for?: string;
  cert_sha?: string;
}

/** draft with what the look found, except what the user wrote already. */
export function fill(draft: Draft, f: Found, before: Found | null): Draft {
  const free = <K extends 'name' | 'icon'>(k: K): boolean => draft[k] === '' || draft[k] === before?.[k];
  return { ...draft, url: f.url, name: free('name') ? f.name.slice(0, 80) : draft.name, icon: free('icon') ? f.icon : draft.icon };
}

/** A service hearthd found on this machine; never saved by itself. */
export interface Suggestion {
  name: string;
  url: string;
  source: 'label' | 'container' | 'listener';
  container?: string;
  process?: string;
  title?: string;
  port?: number;
  tool?: string; // whose label names the address
  project?: string;
  description?: string;
  group?: string;
  icon?: string;
  icon_name?: string; // in the public collection
  parent?: string; // the container of the app this one helps
}

/** Built-in icons (components/Icon.svelte names) offered in the form. */
export const BUILTIN_ICONS = [
  'globe', 'server', 'database', 'cloud', 'home', 'chart', 'code', 'terminal', 'box', 'shield', 'mail', 'book',
  'film', 'music', 'photo', 'camera', 'download', 'chat', 'calendar', 'wrench', 'bolt', 'link',
] as const;

/** The Icon.svelte name of a built-in icon, or null. */
export function builtinName(icon: string): string | null {
  const name = icon.startsWith('builtin:') ? icon.slice(8) : '';
  return (BUILTIN_ICONS as readonly string[]).includes(name) ? name : null;
}

/** One entry a line, or between commas. */
export const lines = (s: string): string[] => [...new Set(s.split(/[\n,،]+/).map((x) => x.trim()).filter(Boolean))];

/** The answer of POST /launcher/services/{id}/why. */
export interface Why {
  reason: string;
  url: string;
  facts: { key: string; value: string }[];
  fixes: { kind: string; arg?: string }[];
  time: number;
}

/** A fingerprint in groups of four, which people can compare. */
export const fingerprint = (sha: string): string => (sha.match(/.{1,4}/g) ?? []).join(' ');

/** The addresses a tile's menu offers besides the one a click opens. */
export const otherAddresses = (s: Service, st: Status | undefined): string[] => s.urls.filter((u) => u !== addressOf(s, st) && safeLink(u) !== null);

/** The first letter of a name, for a tile without an icon. */
export const initial = (name: string): string => ([...name.trim()][0] ?? '?').toUpperCase();
