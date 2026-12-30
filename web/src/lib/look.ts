// How the Launcher looks, and its small extra cards. They share one setting
// with the search (internal/api validateLauncher), so each saves its part.

import { api, ApiError } from './api';
import type { Size, Sort } from './arrange';

export interface WeatherPlace {
  name: string;
  lat: number;
  lon: number;
  fahrenheit: boolean;
}

export interface Look {
  view: { size: Size; sort: Sort; columns: number };
  cards: { clock: boolean; note: string; weather: WeatherPlace | null };
}

export const plainLook: Look = { view: { size: '', sort: '', columns: 0 }, cards: { clock: false, note: '', weather: null } };

export function readLook(v: unknown): Look {
  const o = (v ?? {}) as { view?: Partial<Look['view']>; cards?: Partial<Look['cards']> };
  return { view: { ...plainLook.view, ...o.view }, cards: { ...plainLook.cards, ...o.cards } };
}

export const hasCards = (l: Look): boolean => l.cards.clock || l.cards.note !== '' || l.cards.weather !== null;

/** The whole setting; {} before anything was saved. */
export async function launcherSetting(): Promise<Record<string, unknown>> {
  try {
    return ((await api<Record<string, unknown> | null>('/settings/launcher')) ?? {});
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return {};
    throw err;
  }
}

/** Changes some parts of the setting and leaves the others as they are. */
export async function saveLauncherSetting(part: Record<string, unknown>): Promise<void> {
  await api('/settings/launcher', { method: 'PUT', body: JSON.stringify({ ...(await launcherSetting()), ...part }) });
}

/** A WMO weather code in a word (open-meteo.com/en/docs). */
export function sky(code: number): 'clear' | 'partly' | 'cloudy' | 'fog' | 'drizzle' | 'rain' | 'snow' | 'thunder' | 'unknown' {
  if (code === 0) return 'clear';
  if (code <= 2) return 'partly';
  if (code === 3) return 'cloudy';
  if (code === 45 || code === 48) return 'fog';
  if (code >= 51 && code <= 57) return 'drizzle';
  if ((code >= 61 && code <= 67) || (code >= 80 && code <= 82)) return 'rain';
  if ((code >= 71 && code <= 77) || code === 85 || code === 86) return 'snow';
  return code >= 95 && code <= 99 ? 'thunder' : 'unknown';
}

/** A picture made small enough for hearthd to hold: at most 1920×1200 and
 *  1 MiB. Throws when the browser cannot read it. */
export async function shrink(file: Blob): Promise<Blob> {
  const img = await createImageBitmap(file);
  const scale = Math.min(1, 1920 / img.width, 1200 / img.height);
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.floor(img.width * scale));
  c.height = Math.max(1, Math.floor(img.height * scale));
  c.getContext('2d')?.drawImage(img, 0, 0, c.width, c.height);
  img.close();
  for (const quality of [0.85, 0.7, 0.5, 0.3]) {
    const b = await new Promise<Blob | null>((done) => c.toBlob(done, 'image/jpeg', quality));
    if (b && b.size <= 1024 * 1024) return b;
  }
  throw new Error('too large');
}
