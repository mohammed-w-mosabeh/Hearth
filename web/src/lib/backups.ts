// Backups of the user's files (docs/specs/plus.md C4; internal/filebackup).

import { api, ApiError } from './api';

export type Kind = 'folder' | 'disk' | 'sftp' | 's3' | 'b2' | 'rest' | 'rclone';
export type When = 'daily' | 'plugged' | 'hand';

export interface Target {
  kind: Kind;
  path?: string;
  uuid?: string;
  host?: string;
  port?: number;
  user?: string;
  url?: string;
  bucket?: string;
  region?: string;
  remote?: string;
}

export interface Plan {
  id: string;
  name: string;
  folders: string[];
  skip: string[];
  target: Target;
  when: When;
  hour: number;
  metered: boolean;
  leave_out: boolean;
  keep: { daily: number; weekly: number; monthly: number };
  weeks: number;
  same: boolean;
}

export interface Run {
  id: number;
  started: number;
  ended: number;
  result: 'ok' | 'partial' | 'failed';
  code: string;
  detail: string;
  files: number;
  new: number;
  changed: number;
  gone: number;
  bytes: number;
  added: number;
  unread: { path: string; why: string }[] | null;
  unread_count: number;
  pruned: boolean;
  unusual: boolean;
  mended?: boolean;
}

export interface Bad {
  path: string;
  what: 'missing' | 'differs' | 'mode' | 'unread' | 'content';
  run: number;
}

export interface Test {
  id: number;
  kind: 'structure' | 'data' | 'sample' | 'rehearsal';
  started: number;
  ended: number;
  result: 'ok' | 'failed' | 'not_run';
  code: string;
  detail: string;
  slice?: number;
  of?: number;
  run?: number;
  files: number;
  bytes: number;
  bad: Bad[] | null;
  bad_count: number;
  ill: Bad[] | null;
  dir?: string;
}

export interface Trouble {
  kind: 'failed' | 'unusual' | 'overdue' | 'kit_missing' | 'kit_inside' | 'broken' | 'unproven' | 'ill';
  severity: 'warn' | 'crit';
  code?: string;
  since?: number;
  test?: Test;
}

export interface Backup extends Plan {
  ready_at: number;
  kit_at: number;
  kit_where: string;
  runs: Run[];
  last_ok: number;
  next: number;
  waits: '' | 'disk' | 'battery' | 'metered';
  trouble: Trouble[];
  place: string;
  tests: Test[];
  proven: number;
  round: { done: number; of: number };
}

export interface StoredRun {
  snapshot: string;
  time: number;
  host: string;
  paths: string[] | null;
  files: number;
  bytes: number;
}

export interface Node {
  name?: string;
  path: string;
  type: string;
  size: number;
  mtime: string;
  snapshot?: string;
}

export interface Peek {
  kind: 'text' | 'picture' | 'other';
  text?: string;
  url?: string;
  more: boolean;
}

export interface Size {
  files: number;
  bytes: number;
  free: number;
  there: string[];
}

export interface Restored {
  dir: string;
  files: number;
  bytes: number;
  done: string[];
  trashed: string[];
  bad: Bad[];
  bad_count: number;
}

/** What the page wants from the stored runs. */
export interface Ask {
  snapshot?: string;
  path?: string;
  query?: string;
  paths?: string[];
  place?: boolean;
  to?: string;
  time?: number;
}

export interface Look {
  time: number;
  parts: { path: string; bytes: number; left: number; off: boolean }[];
  left: { why: string; bytes: number; count: number; examples: string[] }[];
  bytes: number;
  saved: number;
  remote: string[];
  kits: string[];
  unread: number;
}

export interface Place {
  exists: boolean;
  same: string[] | null;
  unknown: boolean;
  inside: boolean;
  network: boolean;
  free: number;
  fs: string;
  writable: boolean;
}

export interface Answer {
  code: string;
  detail: string;
  look?: Look;
  place?: Place;
  run?: Run;
  tests?: Test[];
  runs?: StoredRun[];
  found?: { nodes: Node[]; more: boolean };
  peek?: Peek;
  size?: Size;
  restored?: Restored;
}

export type Do = 'look' | 'place' | 'init' | 'run' | 'test' | 'runs' | 'list' | 'find' | 'peek' | 'size' | 'restore';

export interface Job {
  do: Do;
  backup: string;
  since: number;
  progress?: { phase: 'look' | 'open' | 'mend' | 'save' | 'hash' | 'tidy' | 'restore' | Test['kind']; files: number; percent: number; bytes: number; total: number; left: number };
  answer?: Answer;
  sized?: string;
}

export interface View {
  backups: Backup[];
  job?: Job;
  defaults: Plan;
  home: string;
  restic: boolean;
  rclone: boolean;
}

export interface Volume {
  uuid: string;
  label: string;
  model: string;
  fs: string;
  size: number;
  at: string;
  removable: boolean;
}

export interface Kit {
  name: string;
  where: string;
  password: string;
  commands: string[];
  also: string;
  text: string;
}

export interface Attention {
  items: (Trouble & { backup: string; name: string })[];
}

const post = <T>(path: string, body?: unknown): Promise<T> => api<T>(`/backups${path}`, { method: 'POST', ...(body === undefined ? {} : { body: JSON.stringify(body) }) });

export const view = (): Promise<View> => api<View>('/backups');
export const disks = (): Promise<Volume[]> => api<Volume[]>('/backups/disks');
export const remotes = (): Promise<string[]> => api<string[]>('/backups/remotes');
export const lookOf = (id: string): Promise<Partial<Look>> => api<Partial<Look>>(`/backups/plans/${id}/look`);
export const save = (plan: Plan, keys: { id: string; secret: string }, password: string): Promise<{ id: string }> => post('', { plan, keys, password });
export const kit = (id: string): Promise<Kit> => post(`/plans/${id}/kit`);
export const kitSaved = (id: string, tail: string, where: string): Promise<unknown> => post(`/plans/${id}/kit/saved`, { tail, where });

/** The backup of root's part (internal/sysbackup). */
export interface SystemPlan {
  target: Target;
  when: 'daily' | 'weekly' | 'hand';
  metered: boolean;
  same: boolean;
  host: string;
  ready_at: number;
  kit_at: number;
}

export interface Archive {
  app: string;
  file: string;
  size: number;
}

export interface SystemTrouble {
  kind: 'failed' | 'unusual' | 'overdue' | 'kit_missing' | 'broken' | 'unproven';
  severity: 'warn' | 'crit';
  code?: string;
  since?: number;
  test?: Test;
}

export interface SystemAnswer {
  do: string;
  at: number;
  code: string;
  detail: string;
  put?: Archive[];
  kept?: Archive[];
}

export interface SystemView {
  plan: SystemPlan | null;
  place: string;
  runs: Run[];
  tests: Test[];
  stored: { snapshot: string; time: number; host: string; archives: Archive[] }[];
  last_ok: number;
  proven: number;
  round: { done: number; of: number };
  trouble: SystemTrouble[];
  busy: boolean;
  progress?: NonNullable<Job['progress']>;
  answer?: SystemAnswer;
}

export const systemView = (): Promise<SystemView> => api<SystemView>('/backups/system');
export const systemSetup = (q: { target: Target; when: string; metered: boolean; same: boolean; keys: { id: string; secret: string }; password: string }): Promise<SystemAnswer> => post('/system', q);
export const systemKit = (): Promise<Kit> => post('/system/kit');
export const systemKitSaved = (tail: string): Promise<unknown> => post('/system/kit/saved', { tail });

const wait = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));

/** Starts a job and waits for its answer. tick gets the job while it runs. */
export async function job(what: Do, id: string, body: unknown, tick: (j: Job | undefined) => void, alive: () => boolean): Promise<Answer & { sized?: string }> {
  await post(what === 'look' ? '/look' : `/plans/${id}/${what}`, body);
  return ended(what, id, tick, alive);
}

/** Waits for the answer of a job that was started. */
export async function ended(what: Do, id: string, tick: (j: Job | undefined) => void, alive: () => boolean): Promise<Answer & { sized?: string }> {
  const since = Date.now();
  for (;;) {
    await wait(500);
    if (!alive()) throw new ApiError(409, 'stopped');
    const v = await view();
    if (v.job?.do === what && v.job.backup === id) {
      tick(v.job);
      continue;
    }
    const e = await api<Partial<Job>>(`/backups/ended/${what}?backup=${id}`);
    if (e.answer) return { ...e.answer, ...(e.sized ? { sized: e.sized } : {}) };
    if (Date.now() - since > 15_000 && !v.job) throw new ApiError(500, 'no answer');
  }
}

/** The fields of a target of a kind, without those of another one. */
export function targetOf(kind: Kind, f: Record<string, string>): Target {
  const s = (k: string): string => (f[k] ?? '').trim();
  switch (kind) {
    case 'folder':
      return { kind, path: s('path') };
    case 'disk':
      return { kind, uuid: s('uuid'), path: s('path') };
    case 'sftp': {
      const port = Number(s('port')) || 0;
      return { kind, host: s('host'), user: s('user'), path: s('path'), ...(port ? { port } : {}) };
    }
    case 's3':
      return { kind, url: s('url'), bucket: s('bucket'), region: s('region'), path: s('path') };
    case 'b2':
      return { kind, bucket: s('bucket'), path: s('path') };
    case 'rest':
      return { kind, url: s('url') };
    default:
      return { kind, remote: s('remote'), path: s('path') };
  }
}

const needs: Record<Kind, readonly string[]> = {
  folder: ['path'],
  disk: ['uuid', 'path'],
  sftp: ['host', 'user', 'path'],
  s3: ['url', 'bucket'],
  b2: ['bucket'],
  rest: ['url'],
  rclone: ['remote', 'path'],
};
/** The field of a target that is still empty, or ''. */
export const missing = (kind: Kind, f: Record<string, string>): string => needs[kind].find((k) => !(f[k] ?? '').trim()) ?? '';

/** http sends the keys in the clear; what is stored is encrypted anyway. */
export const plainHttp = (kind: Kind, f: Record<string, string>): boolean => (kind === 's3' || kind === 'rest') && /^http:/i.test((f.url ?? '').trim());

/** Codes that have words of their own; all others get those of "failed". */
export const codes = [
  'inside', 'source', 'empty', 'disk', 'unopened', 'cut', 'same', 'no_place', 'busy', 'keys', 'tail', 'tidy', 'many', 'gone', 'bad',
  'no_repo', 'locked', 'password', 'partial', 'full', 'host_key', 'denied', 'offline', 'damaged', 'missing', 'stopped',
  'files', 'no_sample', 'no_room', 'not_there', 'too_wide', 'outside', 'trash', 'ask', 'mend', 'sample', 'none', 'not_ready',
  'mounted', 'not_member', 'no_broker', 'refused',
] as const;

/** The parts of a path with the path up to each, for the way back up. */
export function crumbs(path: string): { name: string; path: string }[] {
  const parts = path.split('/').filter(Boolean);
  return [{ name: '/', path: '/' }, ...parts.map((name, i) => ({ name, path: '/' + parts.slice(0, i + 1).join('/') }))];
}
export const codeKey = (code: string): string => (code.startsWith('target_') ? 'fb.code.target' : `fb.code.${(codes as readonly string[]).includes(code) ? code : 'failed'}`);
