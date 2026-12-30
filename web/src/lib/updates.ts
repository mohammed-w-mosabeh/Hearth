// "Updates explained" (docs/specs/plus.md C2): what the server found, and how
// the page sorts it.

import { api } from './api';

export interface Update {
  name: string;
  arch: string;
  old: string;
  new: string;
  source: string;
  size: number; // -1 unknown
  disk: number;
  security: boolean;
  major: boolean;
  reboot: boolean;
  automatic: boolean;
  homepage?: string;
  services: string[];
}

export interface Step {
  name: string;
  old?: string;
  new?: string;
}

export const WHYS = ['changes', 'blocked', 'held', 'pinned', 'phased', 'restart', 'other_source', 'disabled_source', 'no_source'] as const;
export type Why = (typeof WHYS)[number];

export interface Reason {
  name: string;
  arch: string;
  installed: string;
  newest?: string;
  kind: Why;
  security?: boolean;
  source?: string;
  file?: string;
  line?: number;
  priority?: number;
  percent?: number;
  since?: number;
  add?: Step[];
  remove?: Step[];
  chain?: string[];
  detail?: string[];
  services?: string[];
}

export interface Problem {
  kind: string;
  detail: string;
  value?: string;
}

export interface Finding {
  kind: string;
  severity: 'crit' | 'warn' | 'info';
  file?: string;
  line?: number;
  source?: string;
  problem?: Problem;
  time?: number;
  count?: number;
  items?: string[];
  groups?: Record<string, string[]>;
}

export interface Source {
  file: string;
  line: number;
  enabled: boolean;
  uri: string;
  suite: string;
  components: string[] | null;
  problem?: Problem;
  updates: number;
  security: boolean;
}

export interface Summary {
  updates: number;
  security: number;
  services: number;
  reboot: number;
  major: number;
  size: number;
  disk: number;
}

export interface Unattended {
  installed: boolean;
  on: boolean;
  last?: { time: number; failed: boolean; lines: string[]; finished: boolean };
}

export interface View {
  time: number;
  updates: Update[];
  reasons: Reason[];
  findings: Finding[];
  sources: Source[];
  refreshed: number;
  checked: number;
  unattended: Unattended;
  packages: number;
  ready: boolean;
  unreadable: boolean;
  stale: boolean;
  metered: boolean;
  summary: Summary;
}

export interface Entry {
  version: string;
  suite: string;
  urgency?: string;
  date?: string;
  text: string;
  cves: string[] | null;
}

export interface News {
  name: string;
  version: string;
  entries: Entry[];
  news: Entry[];
  more: boolean;
  from: '' | 'source' | 'package';
  skipped?: 'metered' | 'offline';
  homepage?: string;
  size: number;
}

const post = <T>(path: string, body: object): Promise<T> => api<T>(path, { method: 'POST', body: JSON.stringify(body) });

export const cached = (): Promise<View> => api<View>('/updates');
export const look = (force: boolean): Promise<View> => post('/updates/look', { force });
export const check = (disabled: boolean, anyway: boolean): Promise<View> => post('/updates/check', { disabled, anyway });
export const news = (name: string, arch: string, opts: { anyway?: boolean; package?: boolean } = {}): Promise<News> => post('/updates/news', { name, arch, ...opts });

/** The target of a package action. */
export const target = (p: { name: string; arch: string }): string => (p.arch && p.arch !== 'all' ? `${p.name}:${p.arch}` : p.name);

export interface Group {
  kind: Why;
  rows: Reason[];
}

/** The reasons by kind, those one can do something about first, and within a
 *  kind the security updates first. */
export function groups(rows: readonly Reason[], search = ''): Group[] {
  const q = search.trim().toLowerCase();
  const hit = rows.filter((r) => !q || r.name.includes(q));
  return WHYS.map((kind) => ({
    kind,
    rows: hit.filter((r) => r.kind === kind).sort((a, b) => Number(b.security ?? false) - Number(a.security ?? false) || a.name.localeCompare(b.name)),
  })).filter((g) => g.rows.length > 0);
}

/** The CVE numbers of some entries, each once. */
export const cves = (entries: readonly Entry[]): string[] => [...new Set(entries.flatMap((e) => e.cves ?? []))].sort();

/** Where a source or a rule is written. */
export const place = (f: { file?: string; line?: number }): string => (f.file ? (f.line ? `${f.file}:${f.line}` : f.file) : '');

const HOUR = 3_600_000;

/** Whether the update dialog should fetch the lists first. */
export const wantsRefresh = (v: Pick<View, 'refreshed' | 'metered'>, now: number): boolean => !v.metered && now - v.refreshed > HOUR;
