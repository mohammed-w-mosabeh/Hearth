import { api } from './api';

// AI clients that may read here (internal/mcp, docs/specs/plus.md C7,
// SECURITY S36).

export type Goes = 'stays' | 'leaves' | 'depends';
export interface Kind { id: string; goes: Goes; company?: string; tested: boolean }
export interface Client {
  id: string;
  name: string;
  kind: string;
  groups: string[];
  local: boolean;
  real: boolean;
  made: number;
  expires: number;
  used: number;
  goes: Goes;
  company?: string;
  expired: boolean;
  file: string;
  broken: boolean;
}
export interface View {
  on: boolean;
  paused: boolean;
  port: number;
  command: string;
  clients: Client[];
  kinds: Kind[];
  groups: string[];
  tools: { name: string; title: string; group: string }[];
  max_days: number;
}
export interface Call { id: number; time: number; client: string; tool: string; args: string; bytes: number; ms: number; result: string; sent: boolean }
export interface Wish { name: string; kind: string; groups: string[]; local: boolean; real: boolean; days: number }
export interface Tested { ok: boolean; tools: number; command: boolean; error?: string }

const send = <T>(method: string, path: string, body?: object): Promise<T> => api<T>(`/mcp${path}`, { method, ...(body && { body: JSON.stringify(body) }) });

export const view = (): Promise<View> => api<View>('/mcp');
export const setSwitch = (on: boolean, paused: boolean): Promise<View> => send('PUT', '', { on, paused });
export const add = (id: string, w: Wish): Promise<View> => send('POST', '/clients', { id, ...w });
export const change = (id: string, w: Wish): Promise<View> => send('PUT', `/clients/${encodeURIComponent(id)}`, w);
export const revoke = (id: string): Promise<View> => send('DELETE', `/clients/${encodeURIComponent(id)}`);
export const token = (id: string): Promise<{ token: string }> => send('POST', `/clients/${encodeURIComponent(id)}/token`);
export const test = (id: string): Promise<Tested> => send('POST', `/clients/${encodeURIComponent(id)}/test`);
export const calls = (before = 0): Promise<{ calls: Call[]; more: boolean }> => api(`/mcp/calls${before ? `?before=${before}` : ''}`);
export const sent = (id: number): Promise<{ sent: string }> => api(`/mcp/calls/${id}`);

/** A free ID for a new client of a kind: cursor, cursor-2 and so on. */
export function freeId(kind: string, have: readonly { id: string }[]): string {
  const taken = new Set(have.map((c) => c.id));
  if (!taken.has(kind)) return kind;
  let n = 2;
  while (taken.has(`${kind}-${n}`)) n++;
  return `${kind}-${n}`;
}

/** What starts out ticked: everything but the logs, which can hold anything. */
export const firstGroups = (groups: readonly string[]): string[] => groups.filter((g) => g !== 'logs');

/** Days left, at least one, for a form that sets them anew. */
export const daysLeft = (c: Client, now: number): number => Math.max(1, Math.ceil((c.expires - now) / 86400_000));

/** Programs that can only use the address, not start a command. */
export const onlyHTTP = (kind: string): boolean => kind === 'open-webui';

export interface Snippet {
  /** Where it goes: a file, or '' for a terminal. */
  file: string;
  text: string;
}

const json = (v: unknown): string => JSON.stringify(v, null, 2);

/** What connects a client with the command, which is what every program that can start one should use. */
export function snippet(kind: string, command: string, id: string): Snippet | null {
  const args = ['mcp', '--client', id];
  const servers = json({ mcpServers: { hearth: { command, args } } });
  const line = `${command} ${args.join(' ')}`;
  switch (kind) {
    case 'claude-code': return { file: '', text: `claude mcp add --transport stdio --scope user hearth -- ${line}` };
    case 'claude-desktop': return { file: '~/.config/Claude/claude_desktop_config.json', text: servers };
    case 'codex': return { file: '~/.codex/config.toml', text: `[mcp_servers.hearth]\ncommand = ${JSON.stringify(command)}\nargs = ${JSON.stringify(args)}` };
    case 'gemini-cli': return { file: '~/.gemini/settings.json', text: servers };
    case 'cursor': return { file: '~/.cursor/mcp.json', text: servers };
    case 'vscode': return { file: '~/.config/Code/User/mcp.json', text: json({ servers: { hearth: { type: 'stdio', command, args } } }) };
    case 'lm-studio': return { file: '~/.lmstudio/mcp.json', text: servers };
    case 'ollmcp': return { file: '~/.config/ollmcp/mcp.json', text: servers };
    case 'other': return { file: '', text: line };
  }
  return null;
}

export const address = (port: number): string => `http://127.0.0.1:${port}/mcp`;
