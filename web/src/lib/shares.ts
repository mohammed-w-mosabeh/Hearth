import { api } from './api';
import type { MessageKey } from './i18n';
import type { Service } from './launch';

// Shared folders (internal/samba, docs/specs/plus.md C6).

export interface Access { name: string; mode: string }
export interface Share {
  name: string;
  path: string;
  from: 'conf' | 'user';
  mine: boolean;
  kind: 'folder' | 'homes' | 'printer';
  guest: boolean;
  write: boolean;
  who: Access[];
  readers: string[];
  writers: string[];
  problem: string;
}
export interface View {
  installed: boolean;
  running: boolean;
  client: boolean;
  broker: string;
  conf: { host: string; smb1: boolean; protocol: string; interfaces: string[]; guests: boolean; max_shares: number } | null;
  me: { user: string; member: boolean; active: boolean; password: boolean };
  accounts: string[];
  shares: Share[];
  sessions: { user: string; machine: string; dialect: string; encrypted: boolean; shares: string[] }[];
  files: { share: string; name: string; write: boolean }[];
  missed: string[];
  firewall: { known: boolean; on: boolean; from: string[]; open: boolean; wide: boolean };
  subnets: string[];
  hosts: string[];
  folders: string[];
}
export interface Tried { ok: boolean; code: string; host: string; closed: boolean }

export const view = (): Promise<View> => api<View>('/samba');

/** The steps before a folder can be shared, in order. */
export type Step = 'install' | 'join' | 'login' | 'password';
export const STEPS: readonly Step[] = ['install', 'join', 'login', 'password'];
export function nextStep(v: View): Step | null {
  if (!v.installed) return 'install';
  if (v.broker) return null; // it cannot be told
  if (!v.me.member) return 'join';
  if (!v.me.active) return 'login';
  return v.me.password ? null : 'password';
}

/** The address to type, by the kind of device. */
export const smbLink = (host: string, share: string): string => `smb://${host}/${encodeURIComponent(share)}`;
export const windowsPath = (host: string, share: string): string => `\\\\${host}\\${share}`;

/** A share's name out of its folder's: what every kind of device can type. */
export const nameFor = (path: string): string =>
  (path.split('/').filter(Boolean).at(-1) ?? '').normalize('NFKD').replace(/[^A-Za-z0-9._-]+/g, '-').replace(/^[^A-Za-z0-9]+|[^A-Za-z0-9]+$/g, '').slice(0, 40);

const WORDS = new Set([
  'name', 'comment', 'path', 'gone', 'system', 'home', 'dot', 'no_folder', 'not_mine', 'keys', 'too_big', 'unreadable', 'not_installed', 'broker', 'not_running', 'off',
  'no_group', 'no_password', 'exists', 'account', 'net', 'no_share', 'no_client', 'password', 'password_form', 'group', 'away', 'unauthorized', 'refused', 'failed',
]);
/** What a refusal says, with its detail ("code|detail"). */
export function saidOf(message: string): { key: MessageKey; detail: string } | null {
  const i = message.indexOf('|');
  const code = i < 0 ? message : message.slice(0, i);
  return WORDS.has(code) ? { key: `sh.e.${code}` as MessageKey, detail: i < 0 ? '' : message.slice(i + 1) } : null;
}

/** A Launcher tile that opens a share. */
export const tile = (services: Service[], url: string): boolean => services.some((s) => s.url === url || s.urls?.includes(url));
