import type { Cause, Row } from '../../lib/confhist';
import { locale, t, type MessageKey } from '../../lib/i18n';

export const stamp = (ms: number): string => new Date(ms).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' });
export const kindText = (k: Row['kind']): string => t(`ch.kind.${k}` as MessageKey);

/** Who made a change, in words. */
export function causeText(c: Cause): string {
  const names = (c.names ?? []).join(', ');
  switch (c.kind) {
    case 'package':
      return names ? t(c.owner ? 'ch.cause.package' : 'ch.cause.during', { names }) : t('ch.cause.packages');
    case 'hearth':
      return t('ch.cause.hearth', { names });
    case 'hand':
      return c.uid === undefined ? t('ch.cause.hand') : t('ch.cause.handBy', { uid: c.uid });
    default:
      return t('ch.cause.unknown');
  }
}
