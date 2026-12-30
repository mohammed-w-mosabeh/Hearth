import { describe, expect, it } from 'vitest';
import { checkFailed, groups, idTime, leftKey, pairs, write, type Line, type Row } from './confhist';

const row = (id: string, cause: Row['cause']): Row => ({ id, path: id, kind: 'content', type: 'f', cause });

describe('config history', () => {
  it('groups by who made the change, own changes first', () => {
    const g = groups([
      row('a', { kind: 'package', names: ['x 1'] }),
      row('b', { kind: 'hand', uid: 1000 }),
      row('c', { kind: 'package', names: ['x 1'] }),
      row('d', { kind: 'package', names: ['y 2'] }),
    ]);
    expect(g.map((x) => x.rows.map((r) => r.id).join())).toEqual(['b', 'a,c', 'd']);
  });

  it('puts what came beside what went', () => {
    const l = (op: Line['op'], text: string): Line => ({ op, text });
    const p = pairs([l(' ', 'k'), l('-', '1'), l('-', '2'), l('+', 'one'), l(' ', 'm'), l('+', 'n'), l('+', 'o'), { op: ' ', text: '', gap: true }, l('-', 'z')]);
    expect(p.map((x) => (x.gap ? '…' : `${x.a?.text ?? ''}|${x.b?.text ?? ''}`))).toEqual(['k|k', '1|one', '2|', 'm|m', '|n', '|o', '…', 'z|']);
  });

  it('reads the time of a snapshot', () => {
    expect(idTime('20261223T101112.013')).toBe(Date.UTC(2026, 11, 23, 10, 11, 12, 13));
    expect(idTime('nonsense')).toBe(0);
  });

  it('knows a refused check from another error', () => {
    expect(checkFailed('check_failed\nvisudo -c\nline 3')).toEqual(['visudo -c', 'line 3']);
    expect(checkFailed('it changed meanwhile')).toBeNull();
  });

  it('names a reason, also one it does not know', () => {
    expect(leftKey('content', 'secret')).toBe('ch.why.secret');
    expect(leftKey('content', 'new')).toBe('ch.left.content');
    expect(leftKey('something')).toBe('ch.left.other');
  });

  it('sends ids and the hash, never a path', () => {
    expect(write({ snapshot: 's', entries: ['a', 'b'], side: 'old' }, 'h')).toEqual(['undo', 's', { side: 'old', entries: 'a,b', hash: 'h' }]);
    expect(write({ merge: 'm', keep: 'mine' }, 'h')).toEqual(['merge', 'm', { keep: 'mine', hash: 'h' }]);
  });
});
