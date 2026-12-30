import { describe, expect, it } from 'vitest';
import { cves, groups, place, target, wantsRefresh, type Reason } from './updates';

const r = (name: string, kind: Reason['kind'], security = false): Reason => ({ name, arch: 'amd64', installed: '1', kind, security });

describe('groups', () => {
  const rows = [r('zed', 'held'), r('b', 'no_source'), r('a', 'held'), r('safe', 'held', true), r('c', 'changes')];
  it('puts what can be acted on first, and security first within a kind', () => {
    expect(groups(rows).map((g) => [g.kind, g.rows.map((x) => x.name)])).toEqual([
      ['changes', ['c']],
      ['held', ['safe', 'a', 'zed']],
      ['no_source', ['b']],
    ]);
  });
  it('searches by name', () => {
    expect(groups(rows, ' ZE ')).toHaveLength(1);
    expect(groups(rows, 'nothing')).toEqual([]);
  });
});

describe('small helpers', () => {
  it('names each CVE once', () => {
    const e = (c: string[] | null) => ({ version: '1', suite: '', text: '', cves: c });
    expect(cves([e(['CVE-2', 'CVE-1']), e(['CVE-1']), e(null)])).toEqual(['CVE-1', 'CVE-2']);
  });
  it('writes places and targets', () => {
    expect(place({ file: '/etc/a', line: 3 })).toBe('/etc/a:3');
    expect(place({ file: '/etc/a' })).toBe('/etc/a');
    expect(place({})).toBe('');
    expect(target({ name: 'a', arch: 'all' })).toBe('a');
    expect(target({ name: 'a', arch: 'i386' })).toBe('a:i386');
  });
  it('fetches old lists, but not on a network that counts', () => {
    expect(wantsRefresh({ refreshed: 0, metered: false }, 4_000_000)).toBe(true);
    expect(wantsRefresh({ refreshed: 3_000_000, metered: false }, 4_000_000)).toBe(false);
    expect(wantsRefresh({ refreshed: 0, metered: true }, 4_000_000)).toBe(false);
  });
});
