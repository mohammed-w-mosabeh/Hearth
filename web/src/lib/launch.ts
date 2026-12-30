// The Launcher's saved services (internal/homepage, topic "launcher"), and
// how one opens. What only the Launcher's own page needs is in launcher.ts.

import { api } from './api';
import type { Card, CardState, KeyInfo } from './cards';

export type State = 'up' | 'slow' | 'login' | 'warn' | 'down' | 'offline' | 'stopped';

export interface Service {
  id: number;
  name: string;
  url: string;
  description: string;
  icon: string; // "builtin:<name>", "upload:<sha256>" or ""
  group: string;
  container: string;
  health_check: boolean;
  check_port: number; // 1–65535: only connect to this port; 0: ask the page
  position: number;
  host_id: number;
  more_urls: string[];
  alias: string;
  tags: string[];
  same_tab: boolean;
  pin: number; // 1–9, 0 for none
  parent_id: number; // the app this one helps
  paused: boolean;
  alert: boolean;
  check_path: string;
  check_method: string;
  check_codes: string;
  check_timeout: number;
  login_down: boolean;
  cert_sha: string;
  size: '' | 'icon' | 'compact' | 'card'; // "" is the page's size
  favourite: boolean;
  hidden: boolean; // only the search finds it
  card: Card | null; // its live numbers
  opens: number;
  opened_at: number;
  urls: string[]; // in the order they are tried, url first
  icon_data?: string; // data: URI of an uploaded icon, set by withIcons
}

export interface Status {
  state: State;
  reason?: string;
  code?: number;
  latency_ms: number;
  url?: string; // the address that answered
  redirect?: string;
  helper?: string;
  cert_expires?: number; // Unix ms, once it is near
  since: number;
  time: number;
}

export interface Host {
  id: number;
  name: string;
  self: boolean;
  addresses: string[];
}

export interface Launcher {
  services: Service[];
  hosts: Host[];
  status: Record<string, Status>;
  icons: Record<string, string>; // each uploaded icon once
  layout: { pages: string[]; groups: { name: string; page: string; parent: string; colour: string; collapsed: boolean }[] };
  cards: Record<string, CardState>;
  keys: Record<string, KeyInfo>;
  newer?: number[]; // services with an image update waiting
  background: string; // changes with the picture; "" for none
}

/** The answer with each service's own icon beside it. */
export const withIcons = (l: Launcher): Launcher => ({ ...l, services: l.services.map((s) => {
    const icon_data = l.icons[s.icon];
    return icon_data ? { ...s, icon_data } : s;
  }) });

export type LauncherMsg = { kind: 'status'; status: Record<string, Status> };
export type CardsMsg = { kind: 'cards'; cards: Record<string, CardState> };

const SCHEMES = new Set(['http:', 'https:', 'ssh:', 'sftp:', 'smb:', 'vnc:', 'rdp:']);

/** u when it is a link Hearth may open (as internal/homepage ValidLink), else null. */
export function safeLink(u: string): string | null {
  if (/[\s\\]/.test(u)) return null;
  try {
    const p = new URL(u);
    return SCHEMES.has(p.protocol) && p.hostname !== '' && p.username === '' && p.password === '' ? u : null;
  } catch {
    return null;
  }
}

/** The address a click opens: the one that answered last, else the first. */
export const addressOf = (s: Service, st?: Status): string => (st?.url && s.urls.includes(st.url) ? st.url : s.url);

export const isWeb = (u: string): boolean => /^https?:/i.test(u);

/** Where a link opens. An app link leaves the page where it is by itself. */
export const targetOf = (u: string, sameTab: boolean): '_blank' | undefined => (sameTab || !isWeb(u) ? undefined : '_blank');

/** Counts that a service was opened, for "most used". Never waits. */
export function countOpen(id: number): void {
  api(`/launcher/services/${id}/opened`, { method: 'POST', keepalive: true }).catch(() => {});
}

/** Opens a saved address as a click on its tile would. */
export function openLink(u: string, sameTab = false): void {
  const href = safeLink(u);
  if (href === null) return;
  const a = document.createElement('a');
  a.href = href;
  a.rel = 'noopener noreferrer';
  const target = targetOf(href, sameTab);
  if (target) a.target = target;
  a.click();
}
