import { describe, expect, it } from 'vitest';
import {
  addGroup, addPage, did, dropGroup, freeName, groupOrder, layoutOf, newGroup, pageOfGroup, placeGroup, placeService, redo, sections, setGroup,
  setPages, startHistory, stepGroup, stepService, undo, type Layout,
} from './arrange';
import type { Service } from './launch';
import { emptyDraft } from './launcher';

const svc = (id: number, group = '', more: Partial<Service> = {}): Service => ({
  ...emptyDraft(), id, name: `S${id}`, url: `http://10.0.0.1:${id}/`, urls: [`http://10.0.0.1:${id}/`], position: id, host_id: 1, group, opens: 0, opened_at: 0, ...more,
});
const list = [svc(1), svc(2, 'A'), svc(3, 'A'), svc(4, 'B'), svc(5, 'A', { parent_id: 2 }), svc(6, 'C')];
const shown = new Set([1, 2, 3, 4, 6]);
const base = (): Layout => layoutOf(list, { pages: ['One', 'Two'], groups: [newGroup('A'), newGroup('B', 'Two')] });
const ids = (l: Layout, group: string): number[] => l.services.filter((p) => p.group === group).map((p) => p.id);
const names = (l: Layout): string[] => l.groups.map((g) => `${g.page}/${g.parent}/${g.name}`);

describe('a layout', () => {
  it('has every service and a group for each name', () => {
    expect(names(base())).toEqual(['//A', 'Two//B', '//C']);
    expect(layoutOf(list, { pages: ['One'], groups: [newGroup('A', 'Gone')] }).groups[0]?.page).toBe('');
  });
  it('shows one page, helpers under their app, hidden ones only while arranging', () => {
    const l = { ...base(), services: base().services.map((p) => (p.id === 3 ? { ...p, hidden: true } : p)) };
    const one = sections(list, l, 'One', '', false);
    expect(one.map((s) => [s.group?.name ?? '', s.services.map((x) => x.id)])).toEqual([['', [1]], ['A', [2]], ['C', [6]]]);
    expect(sections(list, l, 'Two', '', false).map((s) => s.services.length)).toEqual([1]);
    expect(sections(list, l, 'One', '', true)[1]?.services.map((x) => x.id)).toEqual([2, 3]);
  });
  it('shows a group inside a group, and no empty ones', () => {
    const l = addGroup(setGroup(base(), 'C', { parent: 'A' }), 'Empty', 'One');
    const one = sections(list, l, 'One', '', false);
    expect(one.map((s) => s.group?.name)).toEqual([undefined, 'A']);
    expect(one[1]?.inside[0]?.group?.name).toBe('C');
    expect(sections(list, l, 'One', '', true).map((s) => s.group?.name)).toContain('Empty');
  });
  it('sorts by name, use and time, but not while arranging', () => {
    const three = [svc(1, '', { name: 'b', opens: 1, opened_at: 9 }), svc(2, '', { name: 'a', opens: 5, opened_at: 1 })];
    const l = layoutOf(three, {});
    const order = (by: '' | 'name' | 'used' | 'recent', editing = false): number[] => sections(three, l, '', by, editing)[0]?.services.map((s) => s.id) ?? [];
    expect([order(''), order('name'), order('used'), order('recent'), order('name', true)]).toEqual([[1, 2], [2, 1], [2, 1], [1, 2], [1, 2]]);
  });
});

describe('moving a service', () => {
  it('goes before another one or to the end of a group', () => {
    expect(ids(placeService(base(), 1, 'A', 3), 'A')).toEqual([2, 1, 3, 5]);
    expect(ids(placeService(base(), 1, 'A', null), 'A').at(-1)).toBe(1);
    expect(placeService(base(), 99, 'A', null)).toEqual(base());
  });
  it('steps with the keyboard through its group and to the next ones', () => {
    let l = stepService(base(), 2, 'next', shown);
    expect(ids(l, 'A').filter((x) => shown.has(x))).toEqual([3, 2]);
    expect(stepService(l, 2, 'next', shown)).toBe(l);
    l = stepService(l, 2, 'prev', shown);
    expect(ids(l, 'A').filter((x) => shown.has(x))).toEqual([2, 3]);
    l = stepService(l, 2, 'down', shown);
    expect(ids(l, 'C')).toEqual([2, 6]);
    l = stepService(l, 2, 'down', shown);
    expect([ids(l, 'B'), pageOfGroup(l, 'B')]).toEqual([[2, 4], 'Two']);
    expect(stepService(l, 2, 'down', shown)).toBe(l);
    expect(ids(stepService(base(), 2, 'up', shown), '')).toEqual([1, 2]);
  });
  it('reaches every place by keyboard alone', () => {
    const seen = new Set<string>();
    const queue = [base()];
    for (let l = queue.shift(); l && seen.size < 500; l = queue.shift()) {
      const key = JSON.stringify(l.services.filter((p) => shown.has(p.id)).map((p) => [p.group, p.id]).sort((a, b) => String(a[0]).localeCompare(String(b[0]))));
      if (seen.has(key)) continue;
      seen.add(key);
      for (const to of ['prev', 'next', 'up', 'down'] as const) queue.push(stepService(l, 2, to, shown));
    }
    expect(seen.size).toBe(2 + 2 + 2 + 2); // before or after the one other service of each of the four groups
  });
});

describe('groups', () => {
  it('stand in page order', () => expect(groupOrder(setGroup(base(), 'C', { parent: 'A' }))).toEqual(['', 'A', 'C', 'B']));
  it('move among their neighbours', () => {
    expect(names(stepGroup(base(), 'A', 1))).toEqual(['//C', 'Two//B', '//A']);
    expect(stepGroup(base(), 'B', 1)).toEqual(base());
    expect(names(placeGroup(base(), 'C', 'A'))).toEqual(['//C', '//A', 'Two//B']);
    expect(names(placeGroup(base(), 'A', 'B'))).toEqual(['Two//A', 'Two//B', '//C']);
  });
  it('nest one level only', () => {
    const l = setGroup(base(), 'C', { parent: 'A' });
    expect(setGroup(l, 'A', { parent: 'B' }).groups[0]?.parent).toBe('');
    expect(setGroup(l, 'B', { parent: 'C' }).groups[1]?.parent).toBe('');
    expect(names(setGroup(l, 'A', { page: 'Two' }))).toEqual(['Two//A', 'Two//B', 'Two/A/C']);
    expect(names(setGroup(l, 'C', { page: 'Two' }))[2]).toBe('Two//C');
    expect(names(placeGroup(l, 'A', 'C'))).toEqual(names(l));
    expect(names(placeGroup(l, 'B', 'C'))).toEqual(['//A', '/A/B', '/A/C']);
  });
  it('are renamed with their services, and never to a name in use', () => {
    const l = setGroup(setGroup(base(), 'C', { parent: 'A' }), 'A', { name: 'Z' });
    expect([ids(l, 'Z'), names(l)[2]]).toEqual([[2, 3, 5], '/Z/C']);
    expect(setGroup(base(), 'A', { name: 'B' }).groups[0]?.name).toBe('A');
  });
  it('leave their services behind when they go', () => {
    const l = dropGroup(setGroup(base(), 'C', { parent: 'A' }), 'A');
    expect([ids(l, ''), names(l)]).toEqual([[1, 2, 3, 5], ['Two//B', '//C']]);
    expect(ids(dropGroup(setGroup(base(), 'C', { parent: 'A' }), 'C'), 'A')).toEqual([2, 3, 5, 6]);
  });
  it('get a free name', () => expect(freeName('Group', ['Group', 'Group 2'])).toBe('Group 3'));
});

describe('pages', () => {
  it('name the first one with the second', () => {
    const l = addPage(layoutOf(list, {}), 'Media', 'Home');
    expect(l.pages).toEqual(['Home', 'Media']);
    expect(addPage(l, 'Media', 'Home')).toBe(l);
  });
  it('keep their groups when they are renamed or moved', () => {
    expect(names(setPages(base(), 'Two', { name: 'Zwei' }))[1]).toBe('Zwei//B');
    const l = setPages(base(), 'Two', { by: -1 });
    expect([l.pages, names(l)]).toEqual([['Two', 'One'], ['One//A', '//B', 'One//C']]);
    expect(setPages(base(), 'One', { by: -1 })).toEqual(base());
  });
  it('give their groups to the first one when they go', () => {
    expect([setPages(base(), 'Two', null).pages, names(setPages(base(), 'Two', null))]).toEqual([[], ['//A', '//B', '//C']]);
    expect(names(setPages(addPage(base(), 'Three', ''), 'One', null))).toEqual(['//A', '//B', '//C']);
  });
});

it('undo brings back the exact layout, and redo the change', () => {
  const start = base();
  let h = startHistory(start);
  h = did(h, placeService(h.now, 1, 'B', null));
  const one = h.now;
  h = did(h, dropGroup(h.now, 'A'));
  expect(did(h, h.now)).toBe(h);
  h = undo(undo(h));
  expect(h.now).toBe(start);
  expect(undo(h)).toBe(h);
  expect(redo(h).now).toBe(one);
});
