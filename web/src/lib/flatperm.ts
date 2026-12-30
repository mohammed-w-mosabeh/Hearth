import { api, ApiError } from './api';
import type { MessageKey } from './i18n';

// What Flatpak apps may reach (internal/flatperm, docs/specs/plus.md C5).

export type Verdict = 'well' | 'some' | 'files' | 'none';
export interface Door { rule: string; right: string }
export interface Right {
  id: string;
  kind: string;
  key: string;
  group: string;
  mode: string;
  own?: string;
  from: string;
  if?: string[];
  breaks?: string;
  fixed?: boolean;
  /** A file that was given to the app. */
  name?: string;
}
export interface App {
  id: string;
  app: string;
  install: string;
  name: string;
  runtime?: string;
  running: boolean;
  verdict: Verdict | '';
  doors: Door[];
  reach: Record<string, Door[] | undefined>;
  rights: Right[];
  changed: boolean;
  gained: Right[];
  broken?: boolean;
}
export interface Change {
  id: number;
  app: string;
  at: number;
  what: { do: string; right?: Right; want?: string };
  undone?: number;
  undo: boolean;
}
export interface View {
  available: boolean;
  portal: boolean;
  apps: App[];
  changes: Change[];
  reaches: string[];
  out_rules: string[];
  some_rules: string[];
  more: Right[];
}
export interface Attention { items: { app: string; name: string; n: number }[] }

export const view = (): Promise<View> => api<View>('/flatpak/rights');

export const GROUPS = ['files', 'media', 'network', 'devices', 'apps', 'system'];

const WORST = ['none', 'files', 'some', 'well', ''];
/** The apps to look at first come first. */
export const sorted = (apps: App[], locale?: string): App[] =>
  [...apps].sort((a, b) => Number(b.gained.length > 0) - Number(a.gained.length > 0) || WORST.indexOf(a.verdict) - WORST.indexOf(b.verdict) || a.name.localeCompare(b.name, locale));

export const isOn = (mode: string): boolean => mode !== 'off' && mode !== 'ask';

/** What a right can be switched to. */
export function choices(r: Right): string[] {
  if (r.fixed) return [];
  if (r.kind === 'filesystems') return ['off', 'ro', 'rw'];
  if (r.kind === 'session' || r.kind === 'system') return ['off', 'see', 'talk', 'own'];
  if (r.kind === 'document') return ['off'];
  return ['off', 'on'];
}
/** The choice that stands for a mode: a folder that is made when missing is
 *  one that can be written. */
export const chosen = (mode: string): string => (mode === 'create' ? 'rw' : mode === 'ask' ? '' : mode);

/** A right that is off and still changes nothing, because another one
 *  gives the same: all files include home. */
export function through(a: App, r: Right): Right | undefined {
  if (isOn(r.mode)) return undefined;
  const on = (id: string): Right | undefined => a.rights.find((x) => x.id === id && isOn(x.mode));
  if (r.id === 'filesystems:home') return on('filesystems:host');
  if (r.kind === 'devices' && r.key !== 'all' && r.key !== 'shm') return on('devices:all');
  return undefined;
}

const CODES: Record<string, MessageKey> = {
  no_app: 'fr.e.noApp', no_right: 'fr.e.noRight', same: 'fr.e.same', changed: 'fr.e.changed', link: 'fr.e.link',
  no_store: 'fr.e.noStore', write: 'fr.e.write', file: 'fr.e.file',
};
export const codeOf = (err: unknown): MessageKey | undefined => (err instanceof ApiError ? CODES[err.message] : undefined);
