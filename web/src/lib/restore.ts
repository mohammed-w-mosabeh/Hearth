// Restore points (docs/specs/plus.md C3; internal/points, internal/restore).
// The page names a point by its ID and never sends a file or a path.

import { api } from './api';

export interface File {
  sha: string;
  size: number;
  from: 'earlier' | 'cache' | 'source' | 'snapshot' | 'files';
}

export interface Change {
  name: string;
  arch: string;
  old?: string;
  new?: string;
  file?: File;
  not?: 'space' | 'time' | 'failed' | 'unplanned';
}

export interface Trouble {
  kind: 'failed' | 'stopped' | 'port' | 'names' | 'audit' | 'display';
  unit?: string;
  port?: number;
  lines?: string[];
}

export interface After {
  time: number;
  snapshot?: string;
  health: { time: number; ok: boolean; trouble: Trouble[] | null };
}

export type Trigger = 'update' | 'hook' | 'manual' | 'rollback';

export interface Brief {
  id: string;
  time: number;
  level: string;
  trigger: Trigger;
  count: number;
  changed: number;
  saved: number;
  not: number;
  size: number;
  pinned: boolean;
  kept: boolean;
  snapshot: string;
  kernel: string;
  after?: After;
  names: { name: string; old: string; new: string }[];
}

export interface Settings {
  hook: boolean;
  keep: number;
}

export interface List {
  points: Brief[];
  settings: Settings;
  used: number;
  free: number;
  total: number;
  open: boolean;
}

export interface Point {
  id: string;
  time: number;
  trigger: Trigger;
  count: number;
  changes: Change[];
  state: { kernel: string; kernels: string[]; failed: string[]; active: string[] };
  snapshot?: string;
  pinned?: boolean;
  after?: After;
}

export interface Item {
  name: string;
  arch: string;
  now?: string;
  then?: string;
  why?: string;
}

export interface Plan {
  point: string;
  back: Item[];
  remove: Item[];
  stay: Item[];
  blocked: string[];
  hash: string;
}

export interface Made {
  id?: string;
  saved: number;
  not: number;
  need?: { packages: number; bytes: number };
  metered: boolean;
}

export interface Attention {
  point?: string;
  trouble: Trouble[];
  cut?: boolean;
}

const post = <T>(path: string, body: object): Promise<T> => api<T>(path, { method: 'POST', body: JSON.stringify(body) });

export const list = (): Promise<List> => api<List>('/restore');
export const point = (id: string): Promise<Point> => api<Point>(`/restore/points/${encodeURIComponent(id)}`);
export const plan = (id: string, include: string[]): Promise<Plan> => post(`/restore/points/${encodeURIComponent(id)}/preview`, { include });
export const check = (): Promise<unknown> => post('/restore/check', {});

export type Download = 'ask' | 'yes' | 'no';

/** Makes a point before the update op on target, or for its own sake. */
export const make = (download: Download, op = '', target = ''): Promise<Made> => post('/restore/points', { op, target, download });

export const itemId = (i: { name: string; arch: string }): string => `${i.name}:${i.arch}`;

/** What stopped working, each unit or service once. */
export function names(l: readonly Trouble[]): string[] {
  return [...new Set(l.map((t) => t.unit ?? '').filter((u) => u !== ''))];
}

/** The lines of a failed rollback: what went wrong, then apt's words. */
export function rollbackError(message: string): { kind: string; lines: string[] } | null {
  const [first = '', ...lines] = message.split('\n');
  const m = /^rollback_(changed|busy|blocked|failed)$/.exec(first);
  return m ? { kind: m[1] ?? '', lines } : null;
}

/** Whether a package of a preview may go back only because the user says so. */
export const mayChoose = (i: Item): boolean => i.why === 'data';

const WAIT = 180_000;

/** Waits for the look at the system after an update, null when none came. */
export async function health(id: string, sleep = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms)), now = Date.now): Promise<After | null> {
  await check().catch(() => undefined); // usually apt's hook has started it
  const end = now() + WAIT;
  while (now() < end) {
    const p = await point(id).catch(() => null); // hearthd itself may just restart
    if (p?.after) return p.after;
    await sleep(3000);
  }
  return null;
}
