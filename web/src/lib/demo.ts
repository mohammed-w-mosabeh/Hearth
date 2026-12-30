// The demo view, for screenshots: other names, addresses and numbers in the
// same places. Nothing of the real ones is left, and no link opens.

import type { Layout } from './arrange';
import type { Service, Status } from './launch';

const apps: [string, string][] = [
  ['Photos', 'photo'], ['Films', 'film'], ['Music', 'music'], ['Notes', 'code'], ['Books', 'book'], ['Files', 'cloud'], ['Calendar', 'calendar'],
  ['Mail', 'mail'], ['Chat', 'chat'], ['Home', 'home'], ['Router', 'server'], ['Database', 'database'], ['Charts', 'chart'], ['Camera', 'camera'],
  ['Downloads', 'download'], ['Vault', 'shield'], ['Shell', 'terminal'], ['Backups', 'box'], ['Tools', 'wrench'], ['Links', 'link'],
];
const groups = ['Family', 'Media', 'Work', 'Network', 'Lab', 'Archive'];

const again = (list: readonly string[], i: number): string => `${list[i % list.length] as string}${i >= list.length ? ` ${Math.floor(i / list.length) + 1}` : ''}`;

export function demoView(services: Service[], layout: Layout, status: Record<string, Status>): { services: Service[]; layout: Layout; status: Record<string, Status> } {
  const groupName = new Map(layout.groups.map((g, i) => [g.name, again(groups, i)]));
  const pageName = new Map(layout.pages.map((p, i) => [p, `Page ${i + 1}`]));
  const named = (g: string): string => groupName.get(g) ?? '';
  const order = new Map(layout.services.map((p, i) => [p.id, i]));
  const now = Date.now();
  const out = services.map((s): Service => {
    const i = order.get(s.id) ?? 0;
    const url = `https://app-${i + 1}.example/`;
    const rest = { ...s };
    delete rest.icon_data;
    return {
      ...rest, name: again(apps.map((a) => a[0]), i), icon: `builtin:${(apps[i % apps.length] as [string, string])[1]}`, url, urls: [url], more_urls: [],
      description: '', alias: `app-${i + 1}`, tags: [], group: named(s.group), container: '', check_path: '', cert_sha: '', opens: 0, opened_at: 0,
    };
  });
  const st: Record<string, Status> = {};
  for (const [id, x] of Object.entries(status)) st[id] = { state: x.state, latency_ms: 10 + ((order.get(Number(id)) ?? 0) * 7) % 40, since: now - 3_600_000, time: now };
  return {
    services: out,
    status: st,
    layout: {
      pages: layout.pages.map((p) => pageName.get(p) as string),
      groups: layout.groups.map((g) => ({ ...g, name: named(g.name), parent: named(g.parent), page: pageName.get(g.page) ?? '' })),
      services: layout.services.map((p) => ({ ...p, group: named(p.group) })),
    },
  };
}
