import { ApiError } from '../../lib/api';
import { failure } from '../../lib/errors';
import { t } from '../../lib/i18n';
import { saidOf } from '../../lib/shares';

export function why(err: unknown): string {
  const s = err instanceof ApiError ? saidOf(err.message) : null;
  return s ? t(s.key, { s: s.detail }) : failure(err, 'action.failed');
}
