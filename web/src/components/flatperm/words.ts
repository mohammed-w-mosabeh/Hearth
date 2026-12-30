import { failure } from '../../lib/errors';
import { codeOf, type Door, type Right } from '../../lib/flatperm';
import { t, type MessageKey } from '../../lib/i18n';

// Plain words for rights. A name that is not known here is shown as it is.

const RIGHTS = new Set([
  'shared:network', 'shared:ipc', 'sockets:x11', 'sockets:wayland', 'sockets:fallback-x11', 'sockets:inherit-wayland-socket', 'sockets:pulseaudio',
  'sockets:session-bus', 'sockets:system-bus', 'sockets:ssh-auth', 'sockets:gpg-agent', 'sockets:pcsc', 'sockets:cups', 'devices:dri', 'devices:all', 'devices:kvm',
  'devices:shm', 'devices:input', 'devices:usb', 'features:devel', 'features:multiarch', 'features:bluetooth', 'features:canbus', 'features:per-app-dev-shm',
  'portal:camera', 'portal:microphone', 'portal:location', 'portal:background', 'portal:notifications',
]);
const FOLDERS = new Set(['home', 'host', 'host-etc', 'host-os', 'xdg-desktop', 'xdg-documents', 'xdg-download', 'xdg-music', 'xdg-pictures', 'xdg-public-share', 'xdg-templates', 'xdg-videos', 'xdg-config', 'xdg-cache', 'xdg-data', 'xdg-run']);

export function label(r: Right): string {
  if (RIGHTS.has(r.id)) return t(`fr.r.${r.id}` as MessageKey);
  switch (r.kind) {
    case 'filesystems': {
      const [head = '', ...rest] = r.key.split('/');
      if (!FOLDERS.has(head)) return t('fr.r.folder', { name: r.key });
      const name = t(`fr.f.${head}` as MessageKey);
      return rest.length > 0 ? t('fr.r.inside', { name: rest.join('/'), folder: name }) : name;
    }
    case 'session':
      return t('fr.r.session', { name: r.key });
    case 'system':
      return t('fr.r.system', { name: r.key });
    case 'usb':
      return t('fr.r.usb', { name: r.key });
    case 'document':
      return t('fr.r.document', { name: r.name ?? r.key });
  }
  return t('fr.r.other', { name: r.key });
}

const byID = (rights: Right[], id: string): string => {
  const r = rights.find((x) => x.id === id);
  return r ? label(r) : id;
};

/** Why, in one sentence, with the right that does it. */
export const reason = (d: Door, rights: Right[]): string => t(`fr.d.${d.rule}` as MessageKey, { right: byID(rights, d.right) });

export const why = (err: unknown): string => {
  const c = codeOf(err);
  return c ? t(c) : failure(err, 'action.failed');
};
