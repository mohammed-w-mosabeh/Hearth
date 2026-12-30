import { locale, t, type MessageKey } from '../../lib/i18n';
import type { Finding, Problem } from '../../lib/updates';

export const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });

const problems = ['unreachable', 'not_found', 'expired', 'renamed', 'key', 'tampered', 'unsigned', 'component', 'denied', 'tls', 'malformed', 'mismatch'];

/** What is wrong with a source, and what to do. */
export function problemText(p: Problem): string {
  const kind = problems.includes(p.kind) ? p.kind : 'other';
  return t(`upd.problem.${kind}` as MessageKey, { value: p.value ?? '' });
}

/** The heading and the explanation of a finding about the whole system. */
export function findingText(f: Finding): { title: string; body: string } {
  const p = { n: f.count ?? f.items?.length ?? 0, time: f.time ? stamp(f.time) : '–', source: f.source ?? '' };
  return { title: t(`upd.find.${f.kind}` as MessageKey, p), body: f.kind === 'source' && f.problem ? problemText(f.problem) : t(`upd.findBody.${f.kind}` as MessageKey, p) };
}
