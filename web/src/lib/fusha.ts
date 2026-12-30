// Fusha, the disk space page (docs/specs/fusha.md): the shapes of its API,
// the geometry of the map, and what a selection adds up to.

import { data } from './format';
import { t, type MessageKey } from './i18n';
import type { StatusKind } from './status';

export const LABELS = ['rebuild', 'redownload', 'restorable', 'permanent'] as const;
export type Label = (typeof LABELS)[number];

export interface Scan {
  id: number;
  scope: 'user' | 'system';
  root: string;
  status: 'running' | 'done' | 'cancelled' | 'failed';
  files: number;
  dirs: number;
  bytes: number;
  errors: number;
  started: string;
  finished?: string;
  /** Why it failed. */
  reason?: Reason;
}

export type Reason = 'not_member' | 'no_broker' | 'refused' | 'failed';
export const reasonKey: Record<Reason, MessageKey> = {
  not_member: 'fusha.err.not_member',
  no_broker: 'fusha.err.no_broker',
  refused: 'fusha.err.refused',
  failed: 'fusha.failed',
};

export interface Mount {
  path: string;
  size: number;
  used: number;
  free: number;
  /** Days until it is full at the current pace. */
  full_days?: number;
  /** Under 5% free. */
  low: boolean;
  reclaim: Partial<Record<Label, number>>;
  /** The newest scan of the whole mount. */
  scan?: Scan;
  /** Where df's figure goes, once the whole mount was scanned. */
  gap?: { scanned: number; reserved: number; ghost: number; other: number; snapshots: boolean };
}

export interface Summary {
  mounts: Mount[];
  user?: Scan;
  running?: Scan;
  metered: boolean;
  held: { count: number; bytes: number };
  /** The user's trash folders, when they were last looked at. */
  trash?: { count: number; bytes: number; oldest?: string; old: number };
}

/** A package that the uninstall page removes with all around it. */
export interface Package {
  id: string;
  kind: 'kernel' | 'auto' | 'config';
  bytes: number;
}

export interface TreeNode {
  id: number;
  name: string;
  bytes: number;
  files: number;
  kind: string;
  label?: Label;
  /** When its newest file changed, in Unix seconds. */
  newest?: number;
  /** Set, if only as an empty list, when there is something to open. */
  children?: TreeNode[];
  /** Children too small to list. */
  more?: { n: number; bytes: number };
}

export interface Tree {
  scan: number;
  path: { id: number; name: string }[];
  /** The folder's whole path. */
  full: string;
  node: TreeNode;
}

export interface Finding {
  id: number;
  category: string;
  group: string;
  title: string;
  path?: string;
  project_id?: number;
  bytes: number;
  shared: number;
  /** The size is an upper bound: the tool keeps what is in use. */
  upto?: boolean;
  label: Label;
  confidence: 'exact' | 'heuristic';
  in_use_by?: string;
  last_activity?: string;
  /** Why it is listed: a code this page has words for. */
  why: string;
  command?: string;
  hint?: string;
  note?: string;
  preselect: boolean;
  low?: boolean;
  /** Hidden until asked for, on a metered network. */
  metered?: boolean;
  /** Shown, but Fusha has no way to remove it. */
  readonly?: boolean;
  /** A volume somebody named: it goes only by itself, its name typed. */
  alone?: boolean;
  /** The Hearth app it belongs to. */
  app?: string;
  /** The container a log is of. */
  container?: string;
}

export interface Project {
  id: number;
  path: string;
  types: string[];
  source: number;
  artifacts: number;
  last_activity?: string;
  git: 'clean' | 'dirty' | 'none';
  running: boolean;
  keep: boolean;
  /** Its own file says so; the page cannot change that. */
  keep_file?: boolean;
  rebuild?: string;
  build?: 'running' | 'done' | 'failed';
}

export interface PlanStep {
  finding: number;
  title: string;
  path?: string;
  bytes: number;
  label: Label;
  method: string;
  command?: string;
  status?: 'pending' | 'done' | 'skipped' | 'failed' | 'restored' | 'expired';
  error?: string;
}

export interface Plan {
  id: number;
  token: string;
  mode: 'hold' | 'emergency';
  now: number;
  later: number;
  steps: PlanStep[];
  refused: { title: string; reason: string; by?: string }[];
  confirm?: string;
  /** Btrfs snapshots may keep what goes. */
  snapshots?: boolean;
}

export interface Held {
  id: number;
  title: string;
  path: string;
  bytes: number;
  until: string;
}

export interface PastPlan {
  id: number;
  at: string;
  status: string;
  freed: number;
  steps: PlanStep[];
}

export interface Ghost {
  pid: number;
  name: string;
  unit?: string;
  user_unit?: boolean;
  container?: string;
  path: string;
  bytes: number;
}

export interface Growth {
  mount: string;
  days: { day: string; bytes: number }[];
  grew: { category: string; bytes: number; now: number }[];
  events: { at: string; source: string; n: number; title: string }[];
}

const NAMED = ['apt', 'journald', 'systemd-coredump', 'Trash', 'BuildKit'];
/** The title of a finding or a step; the system's own have words here. */
export const titled = (x: { title: string; group?: string; method?: string }): string =>
  NAMED.includes(x.title) && (x.group === 'system' || x.method === 'broker' || x.method === 'trash' || x.title === 'BuildKit') ? t(`fusha.sys.${x.title}` as MessageKey) : x.title;

export const labelKind: Record<Label, StatusKind> = { rebuild: 'ok', redownload: 'degraded', restorable: 'warning', permanent: 'failed' };
export const labelKey: Record<Label, MessageKey> = {
  rebuild: 'fusha.label.rebuild',
  redownload: 'fusha.label.redownload',
  restorable: 'fusha.label.restorable',
  permanent: 'fusha.label.permanent',
};

/** Whether the box next to a finding can be ticked. */
export const selectable = (f: Finding): boolean => !f.in_use_by && !f.readonly;

/** The boxes ticked when the list first shows. The server decides; a locked
 *  or permanent item is never ticked, whatever it says. */
export const preselected = (all: readonly Finding[]): Set<number> =>
  new Set(all.filter((f) => f.preselect && selectable(f) && f.label !== 'permanent').map((f) => f.id));

/** What frees space at once on a disk nearly full and comes back, largest first. */
export const quickWins = (all: readonly Finding[]): Finding[] => {
  const safe = preselected(all);
  return all.filter((f) => safe.has(f.id) && f.low && (f.label === 'rebuild' || f.label === 'redownload')).sort((a, b) => b.bytes - b.shared - (a.bytes - a.shared));
};

/** What of a mount comes back, by a command or a download. */
export const returning = (m: Mount): number => (m.reclaim.rebuild ?? 0) + (m.reclaim.redownload ?? 0);

export function toggled(set: ReadonlySet<number>, id: number): Set<number> {
  const next = new Set(set);
  if (!next.delete(id)) next.add(id);
  return next;
}

/** What the ticked findings weigh, without what they share with a store. */
export const weight = (all: readonly Finding[], chosen: ReadonlySet<number>): number =>
  all.reduce((n, f) => (chosen.has(f.id) ? n + Math.max(0, f.bytes - f.shared) : n), 0);

/** Findings by label in the order of LABELS, largest first, empty ones left out. */
export const byLabel = (all: readonly Finding[]): Group[] => LABELS.map((l) => group(l, all.filter((f) => f.label === l), l)).filter((g) => g.items.length > 0);

/** Findings by where they come from, in the order they first show. */
export const byGroup = (all: readonly Finding[]): Group[] => [...new Set(all.map((f) => f.group))].map((k) => group(k, all.filter((f) => f.group === k)));

export interface Group {
  key: string;
  /** Set when the group is one label. */
  label?: Label;
  items: Finding[];
  /** Without what is locked or only shown. */
  bytes: number;
}

const group = (key: string, items: Finding[], label?: Label): Group => ({
  key,
  ...(label && { label }),
  items: items.sort((a, b) => b.bytes - a.bytes),
  bytes: items.reduce((n, f) => (selectable(f) ? n + Math.max(0, f.bytes - f.shared) : n), 0),
});

/** Whole days from then to now; null for no date. */
export function daysSince(iso: string | undefined, now: number): number | null {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isNaN(t) ? null : Math.max(0, Math.floor((now - t) / 86_400_000));
}

export interface Arc {
  node: TreeNode;
  ring: number;
  d: string;
}

/** The rings of the sunburst: node's children on ring 1, theirs on ring 2 and
 *  so on, clockwise from the top. Slices under half a degree are left out. */
export function sunburst(root: TreeNode, rings: number, r0: number, dr: number): Arc[] {
  const out: Arc[] = [];
  const walk = (n: TreeNode, a: number, b: number, ring: number): void => {
    if (ring > rings || n.bytes <= 0) return;
    let at = a;
    for (const c of n.children ?? []) {
      const w = ((b - a) * c.bytes) / n.bytes;
      if (w >= Math.PI / 360) {
        out.push({ node: c, ring, d: slice(at, Math.min(at + w, b), r0 + dr * (ring - 1), r0 + dr * ring - 1) });
        walk(c, at, Math.min(at + w, b), ring + 1);
      }
      at += w;
    }
  };
  walk(root, 0, 2 * Math.PI, 1);
  return out;
}

function slice(a: number, b: number, r1: number, r2: number): string {
  // A full circle has no arc: it starts where it ends. The gap left must
  // survive the rounding below.
  const end = Math.min(b, a + 2 * Math.PI - 5e-3);
  const big = end - a > Math.PI ? 1 : 0;
  const p = (r: number, t: number): string => `${(r * Math.sin(t)).toFixed(1)} ${(-r * Math.cos(t)).toFixed(1)}`;
  return `M${p(r1, a)}L${p(r2, a)}A${r2} ${r2} 0 ${big} 1 ${p(r2, end)}L${p(r1, end)}A${r1} ${r1} 0 ${big} 0 ${p(r1, a)}Z`;
}

export interface Box {
  node: TreeNode;
  x: number;
  y: number;
  w: number;
  h: number;
}

/** A squarified treemap of node's children in a w by h box: rows are filled
 *  along the shorter side while that makes their boxes squarer. With a depth,
 *  folders hold their own children, parents first. */
export function treemap(root: TreeNode, w: number, h: number, depth = 1): Box[] {
  const top = layout(root, w, h);
  if (depth <= 1) return top;
  return top.flatMap((b) => {
    // Room for the name above, and an edge that still belongs to the folder.
    const [iw, ih] = [b.w - 7, b.h - 23];
    if (!b.node.children || iw < 40 || ih < 20) return [b];
    return [b, ...treemap(b.node, iw, ih, depth - 1).map((c) => ({ ...c, x: c.x + b.x + 3, y: c.y + b.y + 19 }))];
  });
}

function layout(root: TreeNode, w: number, h: number): Box[] {
  const items = (root.children ?? []).filter((c) => c.bytes > 0).sort((a, b) => b.bytes - a.bytes);
  const total = items.reduce((n, c) => n + c.bytes, 0) + (root.more?.bytes ?? 0);
  const out: Box[] = [];
  if (total <= 0) return out;
  const scale = (w * h) / total;
  let x = 0;
  let y = 0;
  let i = 0;
  while (i < items.length) {
    const side = Math.min(w - x, h - y);
    if (side <= 0) break;
    const row: TreeNode[] = [];
    let sum = 0;
    let worst = Infinity;
    for (; i < items.length; i++) {
      const c = items[i] as TreeNode;
      const area = sum + c.bytes * scale;
      const big = (row[0] ?? c).bytes * scale;
      const ratio = Math.max((side * side * big) / (area * area), (area * area) / (side * side * c.bytes * scale));
      if (ratio > worst) break;
      worst = ratio;
      sum = area;
      row.push(c);
    }
    const thick = sum / side;
    let at = 0;
    for (const c of row) {
      const long = (c.bytes * scale) / thick;
      out.push(w - x >= h - y ? { node: c, x, y: y + at, w: thick, h: long } : { node: c, x: x + at, y, w: long, h: thick });
      at += long;
    }
    if (w - x >= h - y) x += thick;
    else y += thick;
  }
  return out;
}

/** The size to the byte, for a tooltip. */
export const exact = (bytes: number): string => t('fusha.exact', { n: bytes.toLocaleString('en') });

/** Why a finding is listed, in words. */
export function reasons(f: Finding, now: number): string {
  const parts = [t(`fusha.why.${f.why}` as MessageKey)];
  const d = daysSince(f.last_activity, now);
  if (d !== null) parts.push(d === 0 ? t('fusha.today') : t('fusha.ago', { n: d }));
  if (f.confidence === 'heuristic') parts.push(t('fusha.byname'));
  if (f.shared > 0) parts.push(t('fusha.shared', { size: data(f.shared) }));
  return parts.join(' · ');
}
