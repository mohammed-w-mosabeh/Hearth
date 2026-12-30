// "If this machine broke now, what could you get back?" (GET /recovery,
// docs/specs/plus.md B). Times are Unix ms, 0 for never.
export interface Recovery {
  light: number;
  full: number;
  backups: number;
  stored: number;
  proven: number;
  changed: number;
  more: boolean;
  unknown: ('restore' | 'backups' | 'config')[];
}

/** A proven restore counts for this long. */
export const PROOF_DAYS = 14;

export interface Row {
  route: 'restore' | 'backups' | 'config';
  tone: 'ok' | 'warning' | 'unknown';
  text: 'full' | 'light' | 'noPoint' | 'proven' | 'old' | 'unproven' | 'noRun' | 'noBackup' | 'changed' | 'changedMore' | 'unchanged' | 'unread';
  at?: number;
  n?: number;
}

/** The three answers, in the order they matter. */
export function rowsOf(r: Recovery, now: number): Row[] {
  const out: Row[] = [];
  const point = Math.max(r.light, r.full);
  if (r.unknown.includes('backups')) out.push({ route: 'backups', tone: 'unknown', text: 'unread' });
  else if (r.backups === 0) out.push({ route: 'backups', tone: 'warning', text: 'noBackup' });
  else if (r.proven > 0) {
    const fresh = now - r.proven <= PROOF_DAYS * 86_400_000;
    out.push({ route: 'backups', tone: fresh ? 'ok' : 'warning', text: fresh ? 'proven' : 'old', at: r.proven });
  } else out.push({ route: 'backups', tone: 'warning', text: r.stored > 0 ? 'unproven' : 'noRun' });

  if (r.unknown.includes('restore')) out.push({ route: 'restore', tone: 'unknown', text: 'unread' });
  else if (r.full > 0) out.push({ route: 'restore', tone: 'ok', text: 'full', at: r.full });
  else if (r.light > 0) out.push({ route: 'restore', tone: 'ok', text: 'light', at: r.light });
  else out.push({ route: 'restore', tone: 'warning', text: 'noPoint' });

  if (r.unknown.includes('config')) out.push({ route: 'config', tone: 'unknown', text: 'unread' });
  else if (point > 0) out.push({ route: 'config', tone: 'ok', text: r.changed === 0 ? 'unchanged' : r.more ? 'changedMore' : 'changed', n: r.changed });
  return out;
}
