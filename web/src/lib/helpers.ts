// Helpers panel (Settings): types of internal/helper/client and how to word
// them. The Hissa and Tabib helpers are hearth-netd and hearth-fixd.

import type { MessageKey } from './i18n';

export const HELPERS = ['netd', 'fixd'] as const;
export type HelperName = (typeof HELPERS)[number];

export interface HelperStatus {
  name: HelperName;
  ok: boolean;
  version?: string;
  protocol?: number;
  reason?: string;
}

export interface HelpersStatus {
  helpers: HelperStatus[];
}

export interface AuditEntry {
  ts: string;
  helper: HelperName;
  peer_uid: number;
  peer_pid: number;
  cmd: string;
  ok: boolean;
  error_code?: string;
}

export interface AuditPage {
  entries: AuditEntry[];
  reason?: string;
}

/** The binary's name, as the user sees it in systemctl and the journal. */
export function binaryName(h: HelperName): string {
  return `hearth-${h}`;
}

const REASONS: Partial<Record<string, MessageKey>> = {
  unavailable: 'helpers.reason.unavailable',
  not_permitted: 'helpers.reason.not_permitted',
  timeout: 'helpers.reason.timeout',
  bad_reply: 'helpers.reason.bad_reply',
};

/** Why a helper did not answer, or the audit log could not be read. */
export function reasonKey(reason?: string): MessageKey {
  return (reason !== undefined && Object.hasOwn(REASONS, reason) && REASONS[reason]) || 'helpers.reason.other';
}

/** "ok" or the error code: what one audit line's outcome reads as. */
export function outcome(e: AuditEntry): string {
  return e.ok ? 'ok' : (e.error_code ?? 'error');
}
