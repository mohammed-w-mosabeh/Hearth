import { describe, expect, it } from 'vitest';
import { rowsOf, type Recovery } from './recovery';

const now = Date.UTC(2026, 11, 24);
const day = 86_400_000;
const r = (v: Partial<Recovery>): Recovery => ({ light: 0, full: 0, backups: 0, stored: 0, proven: 0, changed: 0, more: false, unknown: [], ...v });
const words = (v: Partial<Recovery>) => rowsOf(r(v), now).map((x) => `${x.route}:${x.text}:${x.tone}`);

describe('what could be brought back', () => {
  it('says plainly that nothing could', () => {
    expect(words({})).toEqual(['backups:noBackup:warning', 'restore:noPoint:warning']);
  });

  it('counts only a restore that was proven, not a run', () => {
    expect(words({ backups: 1, stored: now })[0]).toBe('backups:unproven:warning');
    expect(words({ backups: 1 })[0]).toBe('backups:noRun:warning');
    expect(words({ backups: 1, stored: now, proven: now - 2 * day })[0]).toBe('backups:proven:ok');
    expect(words({ backups: 1, stored: now, proven: now - 15 * day })[0]).toBe('backups:old:warning');
  });

  it('names the point of the whole system before a light one', () => {
    expect(words({ light: now, full: now - day, changed: 3 }).slice(1)).toEqual(['restore:full:ok', 'config:changed:ok']);
    expect(words({ light: now }).slice(1)).toEqual(['restore:light:ok', 'config:unchanged:ok']);
    expect(words({ light: now, changed: 40, more: true })[2]).toBe('config:changedMore:ok');
  });

  it('does not take unread for missing', () => {
    expect(words({ unknown: ['restore', 'backups'] })).toEqual(['backups:unread:unknown', 'restore:unread:unknown']);
  });
});
