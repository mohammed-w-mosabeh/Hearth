// Tabib (laptop hardware diagnosis): types of internal/tabib and how to
// show them.

import { t, type MessageKey } from './i18n';
import en from './i18n/en.json';
import type { StatusKind } from './status';

export type ProbeStatus = 'pass' | 'fail' | 'partial' | 'skipped' | 'needs_user';
export type Level = 'info' | 'warn' | 'fail';

export interface Finding {
  code: string;
  level: Level;
  subject: string;
  package: string;
}

export interface Evidence {
  findings: Finding[];
  items: { name: string; facts: { key: string; value: string }[] }[];
  log: string[];
}

export interface ProbeResult {
  probe: string;
  status: ProbeStatus;
  evidence: Evidence;
}

export interface TabibRun {
  id: number;
  kernel: string;
  started_at: string;
  finished_at?: string;
  state: 'running' | 'finished' | 'interrupted';
  counts: Partial<Record<ProbeStatus, number>>;
  probes?: string[];
  results?: ProbeResult[];
}

export interface Fingerprint {
  sys_vendor: string;
  product_name: string;
  product_version: string;
  board_name: string;
  bios_version: string;
  bios_date: string;
  laptop: boolean;
  cpu: string;
  threads: number;
  gpus: { id: string; name: string; driver: string }[];
  kernel: string;
  os: string;
}

export interface MachineReply {
  available: boolean;
  unavailable?: string;
  machine: { id: number; captured_at: string; machine: Fingerprint } | null;
}

/** What topic "tabib" carries. */
export interface TabibLive {
  run?: TabibRun;
  guided?: boolean; // read /tabib/guided again
  fixes?: boolean; // read /tabib/fixes again
  kernel?: boolean; // read /tabib/kernel again
}

/** The last try of a check that needs the user. */
export interface GuidedProbe {
  probe: string;
  status?: ProbeStatus;
  kernel?: string;
  at?: string;
  evidence?: Evidence;
}

export interface GuidedReply {
  active: string;
  probes: GuidedProbe[];
  image?: string;
}

/** Checks hearthd runs itself: they work without hearth-fixd. */
export const LOCAL_PROBES = ['brightness_set', 'microphone', 'fingerprint_touch'];

/** Base64 and nothing else, as it goes into a data: address. */
export const isPicture = (s: string | undefined): boolean => s !== undefined && /^[A-Za-z0-9+/]+={0,2}$/.test(s);

/** key when the UI has words for it. Codes come from the helper, which can
 *  be newer than this page. */
const known = (key: string): MessageKey | null => (Object.hasOwn(en, key) ? (key as MessageKey) : null);

export const probeKey = (probe: string): MessageKey | null => known(`tabib.probe.${probe}`);
export const findingKey = (code: string): MessageKey | null => known(`tabib.finding.${code}`);
export const factKey = (key: string): MessageKey | null => known(`tabib.fact.${key}`);
/** What a guided check does, what to do now, what it asks. */
export const guidedKey = (kind: 'do' | 'now' | 'ask', probe: string): MessageKey | null => known(`tabib.${kind}.${probe}`);
export const statusKey = (s: string): MessageKey => known(`tabib.status.${s}`) ?? 'tabib.status.skipped';

const MARKS: Record<ProbeStatus, StatusKind> = {
  pass: 'ok',
  partial: 'warning',
  fail: 'failed',
  skipped: 'stopped',
  needs_user: 'stopped',
};
export const mark = (s: string): StatusKind => (Object.hasOwn(MARKS, s) ? MARKS[s as ProbeStatus] : 'stopped');

const RANK: Record<string, number> = { fail: 0, warn: 1 };
/** Findings with the worst first; the helper's order otherwise. */
export const worstFirst = (fs: readonly Finding[]): Finding[] =>
  [...fs].sort((a, b) => (RANK[a.level] ?? 2) - (RANK[b.level] ?? 2));

/** "Lenovo IdeaPad 5": the vendor and the name a person would use. Lenovo
 *  keeps that name in the version field and a code in the name field. */
export function modelName(m: Fingerprint): string {
  const model = m.product_version.includes(' ') ? m.product_version : m.product_name;
  const both = model.toLowerCase().startsWith(m.sys_vendor.toLowerCase()) ? model : `${m.sys_vendor} ${model}`;
  return both.trim() || m.board_name;
}

/** Probes of a run that have not answered yet. */
export const pending = (r: TabibRun): string[] => {
  const done = new Set((r.results ?? []).map((x) => x.probe));
  return (r.probes ?? []).filter((p) => !done.has(p));
};

// --- fixes -------------------------------------------------------------------

export type Takes = 'now' | 'login' | 'reboot';

export interface Recipe {
  id: string;
  version: number;
  title: string;
  risk: 'user' | 'system' | 'boot';
  takes: Takes;
  verify: string;
  steps: string[];
  sources: string[];
  local: boolean;
  fix: number; // the fix that has it in place, or 0
  needed: 'yes' | 'no' | 'unknown';
}

export type FixState = 'applying' | 'trial' | 'applied' | 'verified' | 'reverted' | 'reverting' | 'failed';

export interface Fix {
  id: number;
  recipe: string;
  title: string;
  risk: Recipe['risk'];
  takes: Takes;
  verify: string;
  state: FixState;
  created_at: string;
  reverted_at: string;
  paths: string[];
  packages: string[];
  rebooted: boolean;
  error: string;
}

export interface FixesReply {
  available: boolean;
  unavailable?: string;
  recipes: Recipe[];
  bad: string[];
  fixes: Fix[];
  going?: { op: 'apply' | 'revert' | 'verify'; recipe?: string; fix?: number };
  last?: { op: string; error?: string; detail?: string; found?: string[] };
}

export interface DryRun {
  recipe: Recipe;
  changes: { kind: 'file' | 'section' | 'setting' | 'package' | 'command' | 'kept'; target: string; content: string; before: string }[];
  plan: string;
  blocked: string;
  detail: string;
}

/** Shipped recipes have translated titles; an administrator's own do not. */
export const recipeTitle = (r: { id: string; title: string; local?: boolean }): string => {
  const k = r.local ? null : known(`tabib.recipe.${r.id}`);
  return k ? t(k) : r.title;
};
export const takesKey = (takes: Takes): MessageKey => known(`tabib.takes.${takes}`) ?? 'tabib.takes.now';
export const stateKey = (s: FixState): MessageKey => known(`tabib.state.${s}`) ?? 'tabib.state.failed';
export const kindKey = (k: string): MessageKey => known(`tabib.change.${k}`) ?? 'tabib.change.command';
export const blockedKey = (code: string): MessageKey => known(`tabib.blocked.${code}`) ?? 'tabib.blocked.other';

const FIX_MARKS: Record<FixState, StatusKind> = {
  applying: 'warning',
  reverting: 'warning',
  trial: 'warning',
  applied: 'warning',
  verified: 'ok',
  reverted: 'stopped',
  failed: 'failed',
};
export const fixMark = (f: Fix): StatusKind => (Object.hasOwn(FIX_MARKS, f.state) ? FIX_MARKS[f.state] : 'stopped');
/** Something of it is on the system. A failed undo can be tried again. */
export const canUndo = (f: Fix): boolean =>
  ['trial', 'applied', 'verified'].includes(f.state) || (f.state === 'failed' && f.reverted_at === '' && f.recipe !== 'unknown');
export const canVerify = (f: Fix): boolean =>
  ['trial', 'applied', 'verified'].includes(f.state) && (f.takes !== 'reboot' || f.rebooted);

/** What a new kernel broke, compared with the one before it. */
export interface KernelWatch {
  kernel: string;
  previous: string;
  worse: { probe: string; code: string; subject?: string }[];
  installed: boolean;
}
