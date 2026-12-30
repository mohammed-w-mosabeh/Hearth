// "Find services": what runs on this machine, on one typed address, or in
// another dashboard's files (internal/homepage suggest.go, ports.go, importer.go).

import { t, type MessageKey } from './i18n';
import { emptyDraft, hostOf, type Draft, type Suggestion } from './launcher';

export interface OpenPort {
  port: number;
  url: string;
  name: string;
  title?: string;
  app?: string;
  icon?: string;
  login?: boolean;
  have: boolean;
}

export interface ImportItem {
  name: string;
  url: string;
  description?: string;
  group?: string;
  icon_name?: string;
  card?: { app: string };
  keys?: string[];
  exists?: boolean;
}

export interface ImportNote {
  where: string;
  what: string;
  name?: string;
}

export interface ImportPlan {
  id: string;
  source: string;
  items: ImportItem[];
  look: { search?: string; clock?: boolean; weather?: { name: string; lat: number; lon: number; fahrenheit: boolean } };
  notes: ImportNote[];
}

export function suggestionDraft(x: Suggestion): Draft {
  return { ...emptyDraft(), name: (x.name || x.title || hostOf(x.url)).slice(0, 80), url: x.url, container: x.container ?? '', description: x.description ?? '', group: x.group ?? '', icon: x.icon ?? '' };
}

/** Why something is suggested, in a few words each. */
export function reasons(x: Suggestion): string[] {
  const out: string[] = [];
  if (x.source === 'label') out.push(t('lc.d.byLabel', { tool: x.tool ?? '', name: x.container ?? '' }));
  else if (x.container) out.push(t('lc.d.byPort', { name: x.container, port: x.port ?? '' }));
  else out.push(x.process ? t('lc.d.byProgram', { name: x.process }) : t('lc.d.byListener'));
  if (x.project) out.push(t('lc.d.stack', { name: x.project }));
  if (x.parent) out.push(t('lc.d.helps', { name: x.parent }));
  if (x.group) out.push(t('lc.d.group', { name: x.group }));
  return out;
}

const NOTES = ['widget', 'extra', 'key_env', 'key_other', 'no_url', 'bad_url', 'env_url', 'link_key', 'deep', 'option', 'remote', 'icon', 'file', 'field', 'many'];

export const noteText = (n: ImportNote): string => (NOTES.includes(n.what) ? t(`lc.o.${n.what}` as MessageKey, { name: n.name ?? '' }) : n.what);

/** The notes of one place together, in the file's order. */
export function byPlace(notes: ImportNote[]): { where: string; notes: ImportNote[] }[] {
  const m = new Map<string, ImportNote[]>();
  for (const n of notes) m.set(n.where, [...(m.get(n.where) ?? []), n]);
  return [...m].map(([where, list]) => ({ where, notes: list }));
}
