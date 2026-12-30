import { describe, expect, it } from 'vitest';
import en from './i18n/en.json';
import { byGroup, byLabel, daysSince, preselected, quickWins, returning, sunburst, toggled, treemap, weight, type Finding, type TreeNode } from './fusha';

const f = (id: number, more: Partial<Finding> = {}): Finding => ({
  id, category: 'cache', group: 'tools', title: `f${id}`, bytes: 100, shared: 0, label: 'rebuild', confidence: 'exact', why: 'cache', preselect: true, ...more,
});
const node = (id: number, bytes: number, children?: TreeNode[]): TreeNode => ({ id, name: `n${id}`, bytes, files: 1, kind: 'folder', ...(children && { children }) });

describe('selection', () => {
  it('never ticks what is locked, read-only or permanent, whatever the server says', () => {
    expect([...preselected([f(1), f(2, { in_use_by: 'node' }), f(3, { readonly: true }), f(4, { label: 'permanent' }), f(5, { preselect: false })])]).toEqual([1]);
  });

  it('adds up without the shared part', () => {
    const all = [f(1, { bytes: 100, shared: 60 }), f(2, { bytes: 10, shared: 50 }), f(3)];
    expect(weight(all, new Set([1, 2]))).toBe(40);
  });

  it('toggles without changing the old set', () => {
    const a = new Set([1]);
    expect([...toggled(a, 2)]).toEqual([1, 2]);
    expect([...toggled(a, 1)]).toEqual([]);
    expect([...a]).toEqual([1]);
  });

  it('groups by label, safest first, and by source', () => {
    const all = [f(1, { label: 'permanent', group: 'docker' }), f(2, { bytes: 5 }), f(3, { bytes: 50 })];
    expect(byLabel(all).map((g) => [g.label, g.items.map((x) => x.id), g.bytes])).toEqual([['rebuild', [3, 2], 55], ['permanent', [1], 100]]);
    expect(byGroup(all).map((g) => [g.key, g.label, g.bytes])).toEqual([['docker', undefined, 100], ['tools', undefined, 55]]);
  });

  it('has words for every label', () => {
    for (const l of ['rebuild', 'redownload', 'restorable', 'permanent']) for (const k of ['label', 'about']) expect(en).toHaveProperty([`fusha.${k}.${l}`]);
  });
});

it('counts whole days and refuses no date', () => {
  const now = Date.parse('2026-12-22T12:00:00Z');
  expect([daysSince('2026-12-20T13:00:00Z', now), daysSince('2027-01-01T00:00:00Z', now), daysSince(undefined, now), daysSince('x', now)]).toEqual([1, 0, null, null]);
});

describe('map', () => {
  const tree = node(1, 100, [node(2, 60, [node(3, 60)]), node(4, 39.99), node(5, 0.01)]);

  it('draws each ring and leaves out slivers', () => {
    expect(sunburst(tree, 2, 10, 10).map((a) => [a.node.id, a.ring])).toEqual([[2, 1], [3, 2], [4, 1]]);
    expect(sunburst(tree, 1, 10, 10)).toHaveLength(2);
  });

  it('draws a single child as a full ring', () => {
    const d = sunburst(node(1, 5, [node(2, 5)]), 1, 10, 10)[0]?.d ?? '';
    expect(d).toMatch(/^M0\.0 -10\.0L/);
    expect(d).not.toMatch(/NaN/);
    for (const bytes of [5, 4.9999]) {
      const [, from, to] = /^M\S+ \S+L(\S+) \S+A.*? 1 1 (\S+) \S+?L/.exec(sunburst(node(1, 5, [node(2, bytes)]), 1, 64, 50)[0]?.d ?? '') ?? [];
      expect(Math.abs(Number(from) - Number(to))).toBeGreaterThan(0.2);
    }
  });

  it('fills the box with areas true to size, and none overlap', () => {
    const kids = [50, 20, 12, 9, 5, 3, 1].map((b, i) => node(i + 2, b));
    const boxes = treemap(node(1, 100, kids), 300, 200);
    expect(boxes).toHaveLength(7);
    for (const b of boxes) {
      expect(b.w * b.h).toBeCloseTo(b.node.bytes * 600, 3);
      expect(b.x + b.w).toBeLessThanOrEqual(300.001);
      expect(b.y + b.h).toBeLessThanOrEqual(200.001);
      for (const o of boxes)
        if (o !== b) expect(Math.min(b.x + b.w, o.x + o.w) - Math.max(b.x, o.x) > 1e-6 && Math.min(b.y + b.h, o.y + o.h) - Math.max(b.y, o.y) > 1e-6).toBe(false);
    }
  });

  it('puts children inside their folder', () => {
    const boxes = treemap(node(1, 10, [node(2, 10, [node(3, 6), node(4, 4)])]), 200, 200, 2);
    expect(boxes.map((b) => b.node.id)).toEqual([2, 3, 4]);
    for (const b of boxes.slice(1)) expect(b.x >= 3 && b.y >= 19 && b.x + b.w <= 197 && b.y + b.h <= 197).toBe(true);
  });

  it('is empty for an empty folder', () => {
    expect(treemap(node(1, 0), 10, 10)).toEqual([]);
    expect(sunburst(node(1, 0), 3, 1, 1)).toEqual([]);
  });
});

describe('a disk nearly full', () => {
  it('lists what comes back on that disk, largest first', () => {
    const all = [f(1, { low: true }), f(2, { low: true, bytes: 900, shared: 100, label: 'redownload' }), f(3), f(4, { low: true, label: 'restorable' }), f(5, { low: true, in_use_by: 'node' }), f(6, { low: true, preselect: false })];
    expect(quickWins(all).map((x) => x.id)).toEqual([2, 1]);
  });
  it('adds up what comes back on a mount', () => {
    expect(returning({ path: '/', size: 1, used: 1, free: 0, reclaim: { rebuild: 2, redownload: 3, restorable: 5, permanent: 7 } } as never)).toBe(5);
  });
});
