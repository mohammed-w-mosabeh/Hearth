// Live cards of the Launcher (internal/homepage/card.go): what an app's data
// file says, the numbers read, and picking a number from an answer.

import { api } from './api';
import { bytes, duration, pct } from './format';
import { locale, ltr, t, type MessageKey } from './i18n';

export type Format = '' | 'number' | 'percent' | 'bytes' | 'bitrate' | 'duration' | 'date';

export interface CardField {
  label: string;
  path: string;
  op?: '' | 'count' | 'sum';
  scale?: number;
  format?: Format;
  warn?: number | undefined;
  bad?: number | undefined;
  lower?: boolean;
}

export interface CardApp {
  id: string;
  name: string;
  inputs?: { id: string; secret?: boolean; optional?: boolean }[];
  fields?: CardField[];
  help?: string;
  read_only: boolean;
  tested: string;
}

/** What a service saves about its card. */
export interface Card {
  app: string; // an app's id, "custom" or "container"
  url?: string;
  inputs?: Record<string, string>;
  path?: string;
  headers?: string[];
  fields?: CardField[];
  every?: number;
}

export interface CardState {
  values?: { n: number; none?: boolean }[];
  at?: number;
  reason?: string;
  code?: number;
  plain?: boolean;
}

/** What the page knows of a service's keys: never a key itself. */
export interface KeyInfo {
  names: string[];
  origin: string;
  moved: boolean;
  plain: boolean;
}

let apps: Promise<CardApp[]> | null = null;

/** The apps Hearth has a card for; asked once. */
export function cardApps(): Promise<CardApp[]> {
  apps ??= api<{ apps: CardApp[] }>('/launcher/cards').then((r) => r.apps, (err: unknown) => {
    apps = null;
    throw err;
  });
  return apps;
}

/** The name of a number: a word of Hearth's own for an app's data file, the
 *  user's own text in a custom card. */
export const labelOf = (f: CardField, custom: boolean): string => (custom ? f.label : t(`lc.n.${f.label}` as MessageKey));

const plain = (n: number): string => new Intl.NumberFormat(locale(), { maximumFractionDigits: Math.abs(n) < 100 ? 2 : 0 }).format(n);

/** 1500 -> "1.5 kbit/s". */
function bits(n: number): string {
  const units = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s', 'Tbit/s'];
  let u = 0;
  let v = Math.max(0, n);
  while (v >= 999.5 && u < units.length - 1) {
    v /= 1000;
    u++;
  }
  return ltr(`${u === 0 || v >= 99.95 ? Math.round(v) : v.toFixed(1)} ${units[u]}`);
}

export function shown(f: CardField, n: number): string {
  if (!Number.isFinite(n)) return '–';
  switch (f.format) {
    case 'percent':
      return pct(n, Math.abs(n) < 10 ? 1 : 0);
    case 'bytes':
      return bytes(n);
    case 'bitrate':
      return bits(n);
    case 'duration':
      return n > 0 && n < 60 ? ltr(n < 1 ? `${plain(n * 1000)} ms` : `${plain(n)} s`) : n === 0 ? ltr('0 s') : duration(n);
    case 'date': {
      const d = new Date(Math.abs(n) > 1e11 ? n : n * 1000); // milliseconds or seconds
      return Number.isNaN(d.getTime()) ? '–' : d.toLocaleDateString(locale(), { dateStyle: 'medium' });
    }
    default:
      return plain(n);
  }
}

export function tone(f: CardField, n: number): '' | 'warn' | 'bad' {
  const at = (x: number | undefined): boolean => x !== undefined && x !== null && (f.lower ? n <= x : n >= x);
  return at(f.bad) ? 'bad' : at(f.warn) ? 'warn' : '';
}

const REASONS = ['no_key', 'key_moved', 'unauthorized', 'not_json', 'no_field', 'too_big', 'redirect', 'no_url', 'refused', 'timeout', 'no_name'];

export function why(st: CardState): string {
  const r = st.reason ?? '';
  if (r === 'status') return t('lc.r.status', { code: st.code ?? 0 });
  if (r.startsWith('cert_')) return t('lc.r.cert');
  return t((REASONS.includes(r) ? `lc.r.${r}` : 'lc.r.other') as MessageKey);
}

/** A key goes unencrypted: http to another machine. */
export function plainHttp(url: string): boolean {
  try {
    const u = new URL(url);
    return u.protocol === 'http:' && !/^(localhost|.+\.localhost|127\.\d+\.\d+\.\d+|\[::1\])$/.test(u.hostname);
  } catch {
    return false;
  }
}

export function originOf(url: string): string {
  try {
    return new URL(url).origin;
  } catch {
    return '';
  }
}

export const isWebAddress = (url: string): boolean => /^https?:\/\//i.test(url) && originOf(url) !== '';

/** The path of a member, in the language of internal/homepage/pick.go. */
export function step(path: string, key: string | number): string {
  if (typeof key === 'number') return `${path}[${key}]`;
  if (/^[A-Za-z_][A-Za-z0-9_-]*$/.test(key)) return path === '' ? key : `${path}.${key}`;
  return `${path}["${key}"]`;
}

/** Keys the language has no way to write, such as one with a quote in it. */
export const reachable = (key: string): boolean => key !== '' && !/["\\\]\p{Cc}]/u.test(key) && !key.includes('•••');

const isDate = (v: unknown): boolean => typeof v === 'string' && /^\d{4}-\d\d-\d\dT[\d:.]+(Z|[+-]\d\d:\d\d)$/.test(v);
const isShare = (v: unknown): boolean => typeof v === 'string' && /^\s*-?[\d.]+%\s*$/.test(v);

/** Whether a value of an answer is, or reads as, a number (as number() in
 *  internal/homepage/pick.go). */
export const isNumber = (v: unknown): boolean =>
  typeof v === 'number' || typeof v === 'boolean' || (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v))) || isDate(v) || isShare(v);

/** A first guess at how a picked number is meant. */
export function guess(key: string, v: unknown): Format {
  const k = key.toLowerCase();
  const n = Number(v);
  if (isShare(v) || /percent|pct/.test(k)) return 'percent';
  if (isDate(v) || (/(time|date|_at|timestamp)$/.test(k) && n > 1e9)) return 'date';
  if (/bytes|size|disk|mem(ory)?$/.test(k) && n > 1024) return 'bytes';
  if (/uptime|duration|seconds|elapsed/.test(k)) return 'duration';
  return '';
}

/** A label from a key: "queue_size" -> "Queue size". */
export function nameOf(key: string): string {
  const s = key.replace(/([a-z])([A-Z])/g, '$1 $2').replace(/[_\-.]+/g, ' ').trim().toLowerCase();
  return (s.charAt(0).toUpperCase() + s.slice(1)).slice(0, 40) || '1';
}

/** A header's name as hearthd writes it: "x-api-key" -> "X-Api-Key". */
export const headerName = (s: string): string => s.trim().toLowerCase().replace(/(^|-)([a-z])/g, (_, dash: string, c: string) => dash + c.toUpperCase());

/** The app that a service most likely is, by its name and icon. */
export function appFor(all: CardApp[], name: string): CardApp | undefined {
  const flat = (s: string): string => s.toLowerCase().replace(/[^a-z0-9]/g, '');
  const n = flat(name);
  return all.find((a) => n === flat(a.name) || n === a.id) ?? all.find((a) => flat(a.name).length > 3 && n.includes(flat(a.name)));
}
