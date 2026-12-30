import { afterEach, describe, expect, it, vi } from 'vitest';
import { health, names, rollbackError } from './restore';

describe('restore points', () => {
  afterEach(() => void vi.unstubAllGlobals());

  it('names each unit once', () => {
    expect(names([{ kind: 'failed', unit: 'a.service' }, { kind: 'port', unit: 'a.service', port: 80 }, { kind: 'names' }])).toEqual(['a.service']);
  });

  it('reads what went wrong in a rollback', () => {
    expect(rollbackError('rollback_failed\na:amd64\nE: no')).toEqual({ kind: 'failed', lines: ['a:amd64', 'E: no'] });
    expect(rollbackError('something else')).toBeNull();
  });

  it('waits for the look after an update, through a restart of hearthd', async () => {
    let n = 0;
    vi.stubGlobal('fetch', (url: string) => {
      if (url.endsWith('/check')) return Promise.resolve(new Response('{}'));
      n++;
      if (n === 1) return Promise.reject(new TypeError('down'));
      return Promise.resolve(new Response(JSON.stringify(n < 4 ? { id: 'x' } : { id: 'x', after: { time: 1, health: { ok: true } } })));
    });
    let time = 0;
    const got = await health('x', (ms) => ((time += ms), Promise.resolve()), () => time);
    expect(got?.health.ok).toBe(true);
    expect(time).toBe(9000);
  });

  it('gives up after three minutes', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(new Response('{"id":"x"}')));
    let time = 0;
    expect(await health('x', (ms) => ((time += ms), Promise.resolve()), () => time)).toBeNull();
    expect(time).toBe(180_000);
  });
});
