import { api } from './api';
import type { Host } from './launch';

// The state of Tailscale (internal/tailnet, docs/specs/plus.md C6). Hearth
// only reads it.

export interface Device {
  name: string;
  dns: string;
  ips: string[];
  os: string;
  mine: boolean;
  user: string;
  tags: string[];
  online: boolean;
  seen: number;
  path: string;
  relay: string;
  exit: boolean;
  exit_can: boolean;
  routes: string[];
  expires: number;
  expired: boolean;
  shared: boolean;
  nameless: boolean;
}
export interface Served { service: string; host: string; port: number; path: string; kind: string; to: string; what: string; public: boolean; brief: boolean }
export interface View {
  installed: boolean;
  state: string;
  word: string;
  version: string;
  tested: boolean;
  update: string;
  security: boolean;
  network: string;
  suffix: string;
  me: Device | null;
  devices: Device[];
  exit: string;
  health: string[];
  served: Served[];
  serve_unknown: boolean;
  others: number;
}
export interface Net { udp: boolean; ipv4: boolean; ipv6: boolean; varies: string; mapping: string[]; captive: boolean; relay: number; relay_ms: number; relays_up: number }
export interface Attention { items: { kind: string; n?: number; at?: number }[] }

export const view = (names: boolean): Promise<View> => api<View>(`/tailnet${names ? '?names=1' : ''}`);
export const netcheck = (): Promise<Net> => api<Net>('/tailnet/netcheck', { method: 'POST' });

const STATES = ['running', 'stopped', 'login', 'approval', 'starting', 'other_user', 'no_daemon', 'other'];
export const stateOf = (v: View): string => (!v.installed ? 'none' : STATES.includes(v.state) ? v.state : 'other');

/** The command that helps in a state. Hearth shows it and never runs it. */
export const COMMANDS: Readonly<Record<string, string>> = {
  no_daemon: 'sudo systemctl enable --now tailscaled',
  stopped: 'sudo tailscale up',
  login: 'sudo tailscale up',
};

const WEEK = 7 * 86_400_000;
export const keyState = (d: Device, now: number): 'expired' | 'soon' | 'later' | 'never' =>
  d.expired || (d.expires !== 0 && d.expires <= now) ? 'expired' : d.expires === 0 ? 'never' : d.expires - now <= WEEK ? 'soon' : 'later';

export function sorted(list: Device[], locale?: string): Device[] {
  return [...list].sort((a, b) => Number(b.online) - Number(a.online) || Number(b.mine) - Number(a.mine) || a.name.localeCompare(b.name, locale));
}

export const servedAt = (s: Served): string => `${s.kind === 'web' ? 'https' : 'tcp'}://${s.host}${s.kind === 'web' && s.port === 443 ? '' : `:${s.port}`}${s.path}`;

/** The addresses of a Launcher host with one more, or null if it has it. */
export function withAddress(h: Host, ip: string): string[] | null {
  return h.addresses.includes(ip) ? null : [...h.addresses, ip];
}
