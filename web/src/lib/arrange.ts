// The Launcher's layout: pages, groups (one level deep) and where each
// service stands. Every change returns a new layout, so undo is the old one.

import type { Service } from './launch';

export type Size = '' | 'icon' | 'compact' | 'card';

export interface GroupInfo {
  name: string;
  page: string; // "" is the first
  parent: string;
  colour: string;
  collapsed: boolean;
}

export interface Place {
  id: number;
  group: string;
  size: Size;
  favourite: boolean;
  hidden: boolean;
}

export interface Layout {
  pages: string[];
  groups: GroupInfo[];
  services: Place[];
}

/** internal/api GroupColours. */
export const COLOURS = ['', 'amber', 'red', 'green', 'teal', 'blue', 'violet', 'pink', 'grey'] as const;

export const MAX_PAGES = 20;
export const MAX_GROUPS = 100;

export const newGroup = (name: string, page = ''): GroupInfo => ({ name, page, parent: '', colour: '', collapsed: false });

/** The saved layout with every service, and with a group for each name a
 *  service has. A group on a page that is gone is on the first one. */
export function layoutOf(services: Service[], saved: { pages?: string[]; groups?: GroupInfo[] }): Layout {
  const pages = saved.pages ?? [];
  const groups = (saved.groups ?? []).map((g) => ({ ...g, page: pages.indexOf(g.page) > 0 ? g.page : '' }));
  const list = [...services].sort((a, b) => a.position - b.position || a.id - b.id);
  for (const s of list) if (s.group !== '' && !groups.some((g) => g.name === s.group)) groups.push(newGroup(s.group));
  return { pages, groups, services: list.map(({ id, group, size, favourite, hidden }) => ({ id, group, size, favourite, hidden })) };
}

/** What PUT /launcher/layout takes. */
export const layoutBody = (l: Layout): string => JSON.stringify(l);

export interface Section {
  group: GroupInfo | null; // null: services without a group
  services: Service[];
  inside: Section[];
}

export type Sort = '' | 'name' | 'used' | 'recent';

function sorted(list: Service[], by: Sort): Service[] {
  if (by === 'name') return [...list].sort((a, b) => a.name.localeCompare(b.name));
  if (by === 'used') return [...list].sort((a, b) => b.opens - a.opens);
  if (by === 'recent') return [...list].sort((a, b) => b.opened_at - a.opened_at);
  return list;
}

/** One page as it is shown. Helpers of an app stand under it; hidden
 *  services and empty groups show only while arranging. */
export function sections(services: Service[], l: Layout, page: string, by: Sort, editing: boolean): Section[] {
  const byID = new Map(services.map((s) => [s.id, s]));
  const members = new Map<string, Service[]>();
  for (const p of l.services) {
    const s = byID.get(p.id);
    if (!s || byID.has(s.parent_id) || (p.hidden && !editing)) continue;
    const list = members.get(p.group);
    if (list) list.push(s);
    else members.set(p.group, [s]);
  }
  const make = (g: GroupInfo): Section => ({
    group: g,
    services: sorted(members.get(g.name) ?? [], editing ? '' : by),
    inside: l.groups.filter((x) => x.parent === g.name).map(make).filter(full),
  });
  const full = (s: Section): boolean => editing || s.services.length > 0 || s.inside.length > 0;
  const here = page === l.pages[0] ? '' : page;
  const out = l.groups.filter((g) => g.parent === '' && g.page === here).map(make).filter(full);
  if (here !== '') return out;
  const loose: Section = { group: null, services: sorted(members.get('') ?? [], editing ? '' : by), inside: [] };
  return full(loose) ? [loose, ...out] : out;
}

/** Puts service id into group, before service `before`, or last. */
export function placeService(l: Layout, id: number, group: string, before: number | null): Layout {
  const it = l.services.find((p) => p.id === id);
  if (!it || before === id) return l;
  const rest = l.services.filter((p) => p.id !== id);
  const at = before === null ? -1 : rest.findIndex((p) => p.id === before);
  const last = rest.reduce((n, p, i) => (p.group === group ? i + 1 : n), rest.length);
  rest.splice(at < 0 ? last : at, 0, { ...it, group });
  return { ...l, services: rest };
}

export const setPlace = (l: Layout, id: number, part: Partial<Place>): Layout => ({
  ...l,
  services: l.services.map((p) => (p.id === id ? { ...p, ...part, id } : p)),
});

/** The groups in the order they stand on all pages; "" is no group. */
export function groupOrder(l: Layout): string[] {
  const out = [''];
  l.pages.concat(l.pages.length ? [] : ['']).forEach((name, i) => {
    for (const g of l.groups) {
      if (g.parent !== '' || g.page !== (i === 0 ? '' : name)) continue;
      out.push(g.name, ...l.groups.filter((x) => x.parent === g.name).map((x) => x.name));
    }
  });
  return out;
}

/** The page a group stands on, by its name. */
export const pageOfGroup = (l: Layout, group: string): string => l.groups.find((g) => g.name === group)?.page || (l.pages[0] ?? '');

/** One step with the keyboard: before or after the neighbour in the group,
 *  or to the group before or after. shown: the services that have a tile of
 *  their own. Unchanged at an end. */
export function stepService(l: Layout, id: number, to: 'prev' | 'next' | 'up' | 'down', shown: ReadonlySet<number>): Layout {
  const it = l.services.find((p) => p.id === id);
  if (!it) return l;
  if (to === 'up' || to === 'down') {
    const order = groupOrder(l);
    const group = order[order.indexOf(it.group) + (to === 'up' ? -1 : 1)];
    if (group === undefined) return l;
    const first = l.services.find((p) => p.group === group && shown.has(p.id));
    return placeService(l, id, group, to === 'down' && first ? first.id : null);
  }
  const mates = l.services.filter((p) => p.group === it.group && shown.has(p.id));
  const i = mates.findIndex((p) => p.id === id);
  if (to === 'prev') return i > 0 ? placeService(l, id, it.group, (mates[i - 1] as Place).id) : l;
  if (i < 0 || i === mates.length - 1) return l;
  return placeService(l, id, it.group, mates[i + 2]?.id ?? null);
}

/** Moves a group one step among those of its page (or of its parent). */
export function stepGroup(l: Layout, name: string, by: -1 | 1): Layout {
  const g = l.groups.find((x) => x.name === name);
  if (!g) return l;
  const mates = l.groups.filter((x) => x.parent === g.parent && x.page === g.page);
  const other = mates[mates.indexOf(g) + by];
  if (!other) return l;
  return { ...l, groups: l.groups.map((x) => (x === g ? other : x === other ? g : x)) };
}

/** Puts group name before another one, on that one's page and level when it
 *  may stand there. */
export function placeGroup(l: Layout, name: string, before: string): Layout {
  const g = l.groups.find((x) => x.name === name);
  const other = l.groups.find((x) => x.name === before);
  if (!g || !other || g === other || other.parent === name) return l;
  const nested = l.groups.some((x) => x.parent === name);
  const top = other.parent !== '' && nested ? l.groups.find((x) => x.name === other.parent) : other;
  if (!top || top === g) return l;
  const changed = setGroup(l, name, { page: top.page, parent: top.parent });
  const moved = changed.groups.find((x) => x.name === name) as GroupInfo;
  const rest = changed.groups.filter((x) => x.name !== name);
  rest.splice(rest.findIndex((x) => x.name === top.name), 0, moved);
  return { ...changed, groups: rest };
}

/** Changes a group. Its inner groups go where it goes, and a group with
 *  inner ones cannot go into another. */
export function setGroup(l: Layout, name: string, part: Partial<GroupInfo>): Layout {
  const g = l.groups.find((x) => x.name === name);
  if (!g) return l;
  const to = { ...g, ...part };
  const inner = l.groups.some((x) => x.parent === name);
  const up = l.groups.find((x) => x.name === to.parent);
  if (inner || !up || up.parent !== '' || to.parent === name) to.parent = '';
  else if (up.page !== to.page) {
    // The page was changed: out of the parent. The parent was: to its page.
    if (part.page !== undefined && part.parent === undefined) to.parent = '';
    else to.page = up.page;
  }
  if (to.name !== name && (to.name === '' || l.groups.some((x) => x.name === to.name))) to.name = name;
  return {
    ...l,
    groups: l.groups.map((x) => (x === g ? to : x.parent === name ? { ...x, parent: to.name, page: to.page } : x)),
    services: to.name === name ? l.services : l.services.map((p) => (p.group === name ? { ...p, group: to.name } : p)),
  };
}

/** Removes a group. Its services and inner groups go one level up. */
export function dropGroup(l: Layout, name: string): Layout {
  const g = l.groups.find((x) => x.name === name);
  if (!g) return l;
  return {
    ...l,
    groups: l.groups.filter((x) => x !== g).map((x) => (x.parent === name ? { ...x, parent: '' } : x)),
    services: l.services.map((p) => (p.group === name ? { ...p, group: g.parent } : p)),
  };
}

export const freeName = (base: string, used: readonly string[]): string => {
  let name = base;
  for (let n = 2; used.includes(name); n++) name = `${base} ${n}`;
  return name;
};

export const addGroup = (l: Layout, name: string, page: string): Layout =>
  l.groups.length >= MAX_GROUPS || name === '' || l.groups.some((g) => g.name === name) ? l : { ...l, groups: [...l.groups, newGroup(name, page === l.pages[0] ? '' : page)] };

/** The first page has no name until there is a second one. */
export const addPage = (l: Layout, name: string, first: string): Layout => {
  const pages = l.pages.length ? l.pages : [first];
  return pages.length >= MAX_PAGES || name === '' || pages.includes(name) ? l : { ...l, pages: [...pages, name] };
};

/** Renames, moves or (with null) removes a page. Groups of a page that goes
 *  are on the first one afterwards. */
export function setPages(l: Layout, name: string, change: { name?: string; by?: -1 | 1 } | null): Layout {
  const i = l.pages.indexOf(name);
  if (i < 0) return l;
  const pages = [...l.pages];
  const named = l.groups.map((g) => ({ ...g, page: g.page || (l.pages[0] as string) }));
  let groups = named;
  if (change === null) {
    pages.splice(i, 1);
    groups = named.map((g) => (g.page === name ? { ...g, page: pages[0] ?? '' } : g));
  } else if (change.name !== undefined) {
    if (change.name === '' || pages.includes(change.name)) return l;
    pages[i] = change.name;
    groups = named.map((g) => (g.page === name ? { ...g, page: change.name as string } : g));
  } else if (change.by) {
    const j = i + change.by;
    if (j < 0 || j >= pages.length) return l;
    [pages[i], pages[j]] = [pages[j] as string, pages[i] as string];
  }
  if (pages.length < 2) pages.length = 0; // one page needs no name
  return { ...l, pages, groups: groups.map((g) => ({ ...g, page: g.page === pages[0] || pages.length === 0 ? '' : g.page })) };
}

/** Undo and redo while arranging. */
export interface History {
  past: Layout[];
  now: Layout;
  next: Layout[];
}

export const startHistory = (now: Layout): History => ({ past: [], now, next: [] });
export const did = (h: History, l: Layout): History => (l === h.now ? h : { past: [...h.past, h.now].slice(-100), now: l, next: [] });
export const undo = (h: History): History => (h.past.length === 0 ? h : { past: h.past.slice(0, -1), now: h.past.at(-1) as Layout, next: [h.now, ...h.next] });
export const redo = (h: History): History => (h.next.length === 0 ? h : { past: [...h.past, h.now], now: h.next[0] as Layout, next: h.next.slice(1) });
