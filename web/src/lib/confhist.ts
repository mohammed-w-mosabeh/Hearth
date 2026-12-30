// The history of /etc (internal/confhist, internal/etchist). Every text here
// was masked by the broker; a masked line says so itself.

import { api } from './api';
import type { MessageKey } from './i18n';

export interface Cause {
  kind: 'package' | 'hand' | 'unknown' | 'hearth';
  names?: string[];
  owner?: boolean;
  uid?: number;
}

export interface Row {
  id: string;
  path: string;
  kind: 'added' | 'removed' | 'content' | 'meta';
  type: string;
  when?: number;
  cause: Cause;
  why?: string;
  made?: boolean;
}

export interface Point {
  id: string;
  time: number;
  since: number;
  entries: number;
  total: number;
  merged?: number;
  changes: Row[];
}

export interface Commit {
  hash: string;
  time: number;
  subject: string;
}

export interface Timeline {
  points: Point[];
  commits: Commit[];
  next?: string;
}

export interface List extends Point {
  next?: number;
}

export interface Status {
  count: number;
  first?: string;
  last?: string;
  looked?: number;
  bytes: number;
  max_bytes: number;
  etckeeper: boolean;
}

export interface Side {
  type: string;
  mode: string;
  user: string;
  group: string;
  size: number;
  mtime: number;
  link?: string;
  acl?: string[];
  attrs?: string[];
  why?: string;
}

export interface Line {
  op: ' ' | '+' | '-';
  a?: number;
  b?: number;
  text: string;
  masked?: boolean;
  gap?: boolean;
}

export interface Diff {
  lines: Line[];
  truncated?: boolean;
  binary?: boolean;
  same?: boolean;
}

export interface Detail {
  id: string;
  path: string;
  old?: Side;
  new?: Side;
  diff?: Diff;
  cause?: Cause;
  when?: number;
  refused?: string;
}

export interface Version {
  snapshot: string;
  time: number;
  kind: Row['kind'];
  cause: Cause;
}

export interface Hit {
  id: string;
  path: string;
  text: string;
  from: string;
  since?: boolean;
  to?: string;
  cause: Cause;
}

export interface MineRow {
  id: string;
  path: string;
  state: 'changed' | 'deleted' | 'own' | 'unread';
  type: string;
  package?: string;
  mtime?: number;
  made?: boolean;
}

export interface Mine {
  snapshot: string;
  rows: MineRow[];
  more?: boolean;
}

export interface Merge {
  id: string;
  path: string;
  target: string;
  holds: 'mine' | 'package';
  mtime: number;
  gone?: boolean;
  package?: string;
  detail?: Detail;
}

export interface Shipped {
  package: string;
  version: string;
  downloaded: boolean;
  diff: Diff;
  masked: number;
}

export interface Left {
  id: string;
  path: string;
  reason: string;
  why?: string;
}

export interface Preview {
  hash: string;
  steps: (Detail & { op: 'write' | 'meta' | 'remove' })[];
  left: Left[];
  checks: string[];
  units: { name: string }[];
}

/** What a dialog is asked to do: undo entries of a snapshot, or settle a
 *  waiting file. */
export type Ask = { snapshot: string; entries: string[]; side: 'old' | 'new' } | { merge: string; keep: 'mine' | 'package' };

export function read<T>(view: string, q: Record<string, string> = {}): Promise<T> {
  const s = new URLSearchParams(q).toString();
  return api<T>(`/config/${view}${s ? `?${s}` : ''}`);
}

export const plan = (a: Ask): Promise<Preview> =>
  'merge' in a ? read('merge-plan', { entry: a.merge, keep: a.keep }) : read('undo', { snapshot: a.snapshot, side: a.side, entries: a.entries.join(',') });

/** The action, target and params that carry out what plan() showed. */
export function write(a: Ask, hash: string): [string, string, Record<string, string>] {
  return 'merge' in a ? ['merge', a.merge, { keep: a.keep, hash }] : ['undo', a.snapshot, { side: a.side, entries: a.entries.join(','), hash }];
}

export interface Group {
  key: string;
  cause: Cause;
  rows: Row[];
}

const order = { hand: 0, unknown: 1, hearth: 2, package: 3 };

/** One snapshot's changes by who made them, the user's own first. */
export function groups(rows: Row[]): Group[] {
  const by = new Map<string, Group>();
  for (const r of rows) {
    const key = `${r.cause.kind} ${r.cause.uid ?? ''} ${(r.cause.names ?? []).join(' ')}`;
    const g = by.get(key);
    if (g) g.rows.push(r);
    else by.set(key, { key, cause: r.cause, rows: [r] });
  }
  return [...by.values()].sort((a, b) => order[a.cause.kind] - order[b.cause.kind]);
}

export interface Pair {
  a?: Line;
  b?: Line;
  gap?: boolean;
}

/** A diff's lines in two columns: what went beside what came. */
export function pairs(lines: Line[]): Pair[] {
  const out: Pair[] = [];
  let free = 0; // the first row of this run whose right side is empty
  for (const l of lines) {
    if (l.gap) out.push({ gap: true });
    else if (l.op === '-') {
      out.push({ a: l });
      continue;
    } else if (l.op === '+') {
      const p = out[free];
      if (p) p.b = l;
      else out.push({ b: l });
      free++;
      continue;
    } else out.push({ a: l, b: l });
    free = out.length;
  }
  return out;
}

/** The time in a snapshot's ID, which is UTC. */
export function idTime(id: string): number {
  const m = /^(\d{4})(\d\d)(\d\d)T(\d\d)(\d\d)(\d\d)\.(\d{3})$/.exec(id);
  if (!m) return 0;
  const [y = 0, mo = 0, d = 0, h = 0, mi = 0, s = 0, ms = 0] = m.slice(1).map(Number);
  return Date.UTC(y, mo - 1, d, h, mi, s, ms);
}

/** The lines of a refused check: the program, then its words. */
export function checkFailed(message: string): string[] | null {
  const l = message.split('\n');
  return l[0] === 'check_failed' ? l.slice(1) : null;
}

const reasons = new Set(['protected', 'content', 'folder', 'type', 'other', 'not_empty', 'same']);
const whys = new Set(['name', 'private', 'secret', 'large', 'read']);

/** Why a path is left alone. */
export function leftKey(reason: string, why?: string): MessageKey {
  if (reason === 'content' && why && whys.has(why)) return `ch.why.${why}` as MessageKey;
  return (reasons.has(reason) ? `ch.left.${reason}` : 'ch.left.other') as MessageKey;
}

export const whyKey = (why: string): MessageKey => (whys.has(why) ? `ch.why.${why}` : 'ch.why.read') as MessageKey;
