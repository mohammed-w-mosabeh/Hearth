import { codeKey, codes } from '../../lib/backups';
import { ApiError } from '../../lib/api';
import { failure } from '../../lib/errors';
import { t, type MessageKey } from '../../lib/i18n';

export const word = (code: string): string => t(codeKey(code) as MessageKey);

/** An error of the backups' API: its message is a code. */
export function why(err: unknown): string {
  if (err instanceof ApiError && (err.message.startsWith('target_') || (codes as readonly string[]).includes(err.message))) return word(err.message);
  return failure(err, 'action.failed');
}
