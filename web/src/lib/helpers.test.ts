import { describe, expect, it } from 'vitest';
import { binaryName, HELPERS, outcome, reasonKey } from './helpers';
import en from './i18n/en.json';

describe('helpers', () => {
  it('names the binaries', () => {
    expect(HELPERS.map(binaryName)).toEqual(['hearth-netd', 'hearth-fixd']);
  });
  it('has a message for every reason, and one for the rest', () => {
    for (const r of ['unavailable', 'not_permitted', 'timeout', 'bad_reply', 'internal', undefined]) {
      expect(en).toHaveProperty([reasonKey(r)]);
    }
    expect(reasonKey('internal')).toBe('helpers.reason.other');
    expect(reasonKey('__proto__')).toBe('helpers.reason.other');
  });
  it('words an outcome', () => {
    const base = {
      ts: '',
      helper: 'netd' as const,
      peer_uid: 1000,
      peer_pid: 1,
      cmd: 'Ping',
    };
    expect(outcome({ ...base, ok: true })).toBe('ok');
    expect(outcome({ ...base, ok: false, error_code: 'unknown_command' })).toBe('unknown_command');
    expect(outcome({ ...base, ok: false })).toBe('error');
  });
});
