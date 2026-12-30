// Full restore points (docs/specs/plus.md C3 level 2; internal/fullpoint).

import { api } from './api';
import type { After, Trigger } from './restore';

export interface Part {
  path: string;
  bind: boolean;
  include: boolean;
  from?: string;
  size: number;
  files: number;
}

export interface Place {
  id: string;
  at: string;
  fs: string;
  free: number;
  total: number;
  root: boolean;
}

export interface Risk {
  kind: string;
  path?: string;
  size?: number;
}

export interface Settings {
  on: boolean;
  auto: boolean;
  place: string;
  keep: number;
  binds?: Record<string, boolean>;
  provider: '' | 'copy' | 'snapper';
}

export interface Ready {
  provider: '' | 'copy' | 'snapper';
  why: string;
  missing: string;
  places: Place[] | null;
  place: string;
  parts: Part[] | null;
  left: string[] | null;
  skip: string[] | null;
  docker: { roots: string[] | null; mounts: string[] | null; risky: string[] | null };
  first: number;
  later: number;
  after: number;
  fits: boolean;
  risks: Risk[] | null;
  rescue: boolean;
  settings: Settings;
}

export interface Point {
  id: string;
  time: number;
  trigger: Trigger;
  provider: 'copy' | 'snapper';
  adopted?: boolean;
  note?: string;
  packages: number;
  kernel: string;
  bytes: number;
  written: number;
  light?: string;
  pinned: boolean;
  kept: boolean;
  after?: After;
}

export interface Card {
  system: string;
  model: string;
  uefi: boolean;
  hidden: boolean;
  seconds: number;
  root_locked: boolean;
  beside: string;
}

export interface List {
  points: Point[] | null;
  settings: Settings;
  work?: { kind: string; done: number; total: number };
  restoring?: { point: string; began: number };
  restored?: { point: string; time: number; files: number; failed: string[] | null };
  card?: Card;
  menu: boolean;
  restart: boolean;
}

export interface Preview {
  blocked: string;
  detail: string;
  packages: { name: string; now: string; then: string }[] | null;
  config: { path: string; do: 'write' | 'rights' | 'delete' }[] | null;
  folders: string[] | null;
  write: number;
  delete: number;
  bytes: number;
  accounts: boolean;
  kernel: string;
  running: string;
  boot_stays: boolean;
  unfinished: boolean;
  hash: string;
}

const post = <T>(path: string, body: object = {}): Promise<T> => api<T>(path, { method: 'POST', body: JSON.stringify(body) });

export const full = (): Promise<List> => api<List>('/restore/full');
export const ready = (place = '', binds: Record<string, boolean> = {}): Promise<Ready> => post('/restore/full/ready', { place, binds });
export const look = (id: string): Promise<Preview> => post(`/restore/full/points/${encodeURIComponent(id)}/preview`);

/** A full point before the update op on target, if the user turned that on
 *  and it goes deep enough. The answer names none when there is no need. */
export const before = (op: string, target: string, light: string): Promise<{ id: string }> => post('/restore/full/auto', { op, target, light });

/** The choices as the action takes them. */
export function setupParams(s: { on: boolean; auto: boolean; keep: number; place: string; binds: Record<string, boolean> }): Record<string, string> {
  const binds = Object.keys(s.binds).sort().map((b) => `${s.binds[b] ? '+' : '-'}${b}`).join('\n');
  return { on: String(s.on), auto: String(s.auto), keep: String(s.keep), place: s.place, binds };
}

/** The first word of a refused restore, and what it is about. */
export function fullError(message: string): { kind: string; detail: string } | null {
  const [first = '', ...rest] = message.split('\n');
  const m = /^full_([a-z_]+)$/.exec(first);
  return m ? { kind: m[1] ?? '', detail: rest.join('\n') } : null;
}

export const percent = (w: { done: number; total: number }): number => (w.total > 0 ? Math.min(100, Math.floor((w.done / w.total) * 100)) : 0);

/** What to type for a point: hearth-rescue takes a number out of its list. */
export const number = (l: readonly Point[], id: string): number => l.findIndex((p) => p.id === id) + 1;

// What of the rescue card stands on paper. Kept in this browser, which is
// where it was printed from.
const PRINTED = 'hearth.rescueCard';
type OnPaper = 'model' | 'menu' | 'root_locked' | 'beside';

function onPaper(c: Card, menu: boolean): Record<OnPaper, string> {
  return { model: c.model, menu: [c.uefi, c.hidden, c.seconds, menu].join(), root_locked: String(c.root_locked), beside: c.beside };
}

export function cardPrinted(v: List): void {
  if (v.card) localStorage.setItem(PRINTED, JSON.stringify(onPaper(v.card, !!v.menu)));
}

/** What is no longer as on the card that was printed; empty when none was. */
export function cardDiffers(v: List): OnPaper[] {
  try {
    const old = JSON.parse(localStorage.getItem(PRINTED) ?? 'null') as Partial<Record<OnPaper, string>> | null;
    if (!old || !v.card) return [];
    const now = onPaper(v.card, !!v.menu);
    return (Object.keys(now) as OnPaper[]).filter((k) => old[k] !== now[k]);
  } catch {
    return [];
  }
}
