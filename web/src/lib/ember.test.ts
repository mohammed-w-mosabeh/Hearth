import { describe, expect, it, vi } from 'vitest';
import { diskPages, isDisk, loadClosedGroups, loadRailCollapsed, railCurrent, railGroups, saveClosedGroups, saveRailCollapsed } from './ember';

// router.svelte.ts reads the page's location when it loads.
vi.stubGlobal('location', { hash: '' });
vi.stubGlobal('window', { addEventListener: () => {} });
const { pageOf, routes } = await import('./router.svelte');

describe('ember rail', () => {
  it('keeps every page in the rail, once, or as a tab of one', () => {
    const ids = railGroups.flatMap((g) => g.items.map((i) => i.id));
    expect(new Set(ids).size).toBe(ids.length);
    const pages = new Set([...ids, ...diskPages].map(pageOf));
    expect([...pages].sort()).toEqual(routes.map((r) => r.id).sort());
  });

  it('opens Apps and Modes as their own pages', () => {
    expect(pageOf('stacks')).toBe('stacks');
    expect(pageOf('modes')).toBe('modes');
    expect(pageOf('apps')).toBe('apps');
    expect(railCurrent('modes', 'modes')).toBe(true);
    expect(railCurrent('docker', 'stacks')).toBe(false);
  });

  it('has one item for Disks and Disk space', () => {
    expect(railGroups.flatMap((g) => g.items).filter((i) => isDisk(i.id)).map((i) => i.id)).toEqual(['disks']);
    expect(railCurrent('disks', 'disks')).toBe(true);
    expect(railCurrent('disks', 'fusha')).toBe(true);
    expect(railCurrent('disks', 'network')).toBe(false);
  });

  it('remembers folded groups and survives damaged storage', () => {
    const store = new Map<string, string>();
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) };
    expect(loadClosedGroups(storage)).toEqual([]);
    saveClosedGroups(['nav.groupSystem'], storage);
    expect(loadClosedGroups(storage)).toEqual(['nav.groupSystem']);
    expect(loadClosedGroups({ getItem: () => '{not json' })).toEqual([]);
    expect(loadClosedGroups({ getItem: () => '[1,"x"]' })).toEqual(['x']);
  });

  it('remembers a collapsed rail and survives blocked storage', () => {
    const store = new Map<string, string>();
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) };
    expect(loadRailCollapsed(storage)).toBe(false);
    saveRailCollapsed(true, storage);
    expect(loadRailCollapsed(storage)).toBe(true);
    const blocked = {
      getItem: () => {
        throw new Error('blocked');
      },
      setItem: () => {
        throw new Error('blocked');
      },
    };
    expect(loadRailCollapsed(blocked)).toBe(false);
    expect(() => saveRailCollapsed(true, blocked)).not.toThrow();
  });
});
