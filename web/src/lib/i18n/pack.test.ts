import { describe, expect, it } from 'vitest';
import en from './en.json';
import { packKeys, renameKeys, shortKeys, unpackKeys, zip } from './pack';

describe('packed strings', () => {
  it('come back as they were', () => {
    const keys = Object.keys(en);
    expect(zip(unpackKeys(packKeys(keys)), Object.values(en))).toEqual(en);
    expect(packKeys(keys).length).toBeLessThan(keys.join('\n').length * 0.8);
  });

  it('handles keys that extend, repeat or leave the one before', () => {
    const keys = ['a', 'a.b', 'a.b.c', 'a.b.d.e', 'x', 'a.b', 'a', 'a.b.c', 'q.b.c'];
    expect(unpackKeys(packKeys(keys))).toEqual(keys);
  });
});

describe('renamed keys', () => {
  const keys = ['a.one', 'a.two', 'a.three', 'b.one', 'b.two', 'c.only', 'd.x', 'd.y'];
  const sources = [
    `t('a.one'); t( 'a.one', { n: 1 }); const k = 'a.two'; t('a.two');`,
    "t(`b.${x}`); t('b.one'); t('c.only'); t(ok ? 'd.x' : 'd.y'); t('d.x');",
    `t('a.three'); t('d.' + v)`,
  ];

  it('are only those written as a direct call everywhere', () => {
    expect([...shortKeys(keys, sources)]).toEqual([['a.one', '0'], ['a.three', '1'], ['c.only', '2']]);
  });

  it('are written short in the code, and nothing else is', () => {
    const short = shortKeys(keys, sources);
    expect(renameKeys(sources[0] ?? '', short)).toBe(`t('0'); t( '0', { n: 1 }); const k = 'a.two'; t('a.two');`);
    expect(renameKeys(`x = 'a.one'; print('a.one')`, short)).toBe(`x = 'a.one'; print('a.one')`);
  });

  it('come first and are named by their place', () => {
    expect(unpackKeys(packKeys(['a.two', 'b.one']), 2)).toEqual(['0', '1', 'a.two', 'b.one']);
  });
});
