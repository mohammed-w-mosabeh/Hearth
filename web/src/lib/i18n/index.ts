import type backups from './backups.en.json';
import type flatperm from './flatperm.en.json';
import type ai from './ai.en.json';
import type shares from './shares.en.json';
import type tailnet from './tailnet.en.json';
import type confhist from './confhist.en.json';
import type recovery from './recovery.en.json';
import type restore from './restore.en.json';
import en from './en.json';
import type launchcards from './launchcards.en.json';
import type hissaask from './hissaask.en.json';
import type hissahist from './hissahist.en.json';
import type launcher from './launcher.en.json';
import type updates from './updates.en.json';

// Another locale is another JSON file with the same keys. Only the chosen one
// is loaded, so English pays nothing for Arabic.
export type MessageKey = keyof typeof en | keyof typeof launcher | keyof typeof launchcards | keyof typeof confhist | keyof typeof updates | keyof typeof restore | keyof typeof backups | keyof typeof flatperm | keyof typeof shares | keyof typeof tailnet | keyof typeof ai | keyof typeof recovery | keyof typeof hissahist | keyof typeof hissaask;
export type Lang = 'en' | 'ar';

const KEY = 'hearth.lang';

let messages: Record<string, string> = { ...en };
let current: Lang = 'en';

/** Returns the message for key with {name} placeholders filled in. */
export function t(key: MessageKey, params: Record<string, string | number> = {}): string {
  const msg = messages[key] ?? key;
  return msg.replace(/\{(\w+)\}/g, (whole, name: string) =>
    name in params ? isolate(String(params[name])) : whole,
  );
}

/** A value inside a sentence is its own run: "/home" keeps its slash in Arabic,
 *  and bidi controls in a hostile name stay inside it. */
const isolate = (s: string): string => (current === 'ar' ? `\u2068${s}\u2069` : s);

export const lang = (): Lang => current;
export const isRTL = (): boolean => current === 'ar';

/** A choice of this browser, like density; it works without storage. */
export function loadLang(storage: Pick<Storage, 'getItem'> | undefined = globalThis.localStorage): Lang {
  try {
    return storage?.getItem(KEY) === 'ar' ? 'ar' : 'en';
  } catch {
    return 'en'; // storage can be blocked
  }
}

export function saveLang(l: Lang, storage: Pick<Storage, 'setItem'> | undefined = globalThis.localStorage): void {
  try {
    storage?.setItem(KEY, l);
  } catch {
    // It lasts until the page closes.
  }
}

/** Loads a language and sets the page's direction. Messages are read as pages
 *  are built, so a change takes a reload (see Settings). */
export async function applyLang(l: Lang, root: HTMLElement = document.documentElement): Promise<void> {
  messages = { ...(l === 'ar' ? (await import('./ar.json')).default : en) };
  current = l;
  root.lang = l;
  root.dir = l === 'ar' ? 'rtl' : 'ltr';
}

// The strings of a page that loads by itself come with it.
const own = {
  backups: { en: () => import('./backups.en.json'), ar: () => import('./backups.ar.json') },
  confhist: { en: () => import('./confhist.en.json'), ar: () => import('./confhist.ar.json') },
  flatperm: { en: () => import('./flatperm.en.json'), ar: () => import('./flatperm.ar.json') },
  ai: { en: () => import('./ai.en.json'), ar: () => import('./ai.ar.json') },
  shares: { en: () => import('./shares.en.json'), ar: () => import('./shares.ar.json') },
  tailnet: { en: () => import('./tailnet.en.json'), ar: () => import('./tailnet.ar.json') },
  recovery: { en: () => import('./recovery.en.json'), ar: () => import('./recovery.ar.json') },
  restore: { en: () => import('./restore.en.json'), ar: () => import('./restore.ar.json') },
  updates: { en: () => import('./updates.en.json'), ar: () => import('./updates.ar.json') },
  hissaask: { en: () => import('./hissaask.en.json'), ar: () => import('./hissaask.ar.json') },
  hissahist: { en: () => import('./hissahist.en.json'), ar: () => import('./hissahist.ar.json') },
  launcher: { en: () => import('./launcher.en.json'), ar: () => import('./launcher.ar.json') },
  launchcards: { en: () => import('./launchcards.en.json'), ar: () => import('./launchcards.ar.json') },
};

/** Adds a page's own strings, in the chosen language. */
export async function loadStrings(page: keyof typeof own): Promise<void> {
  Object.assign(messages, (await own[page][current]()).default);
}

/** The locale for dates and numbers. Arabic keeps Western digits, as sizes,
 *  addresses and versions have, and the Gregorian calendar of the system's
 *  own logs. In English this is what the caller has always used. */
export function locale(english?: string): string | undefined {
  return current === 'ar' ? 'ar-u-nu-latn-ca-gregory' : english;
}

/** Keeps a left-to-right run (a size, a version, "a → b") whole inside
 *  right-to-left text. Unlike <bdi> it survives t() and attributes. */
export function ltr(s: string): string {
  return current === 'ar' ? `⁦${s}⁩` : s;
}

/** Where a menu's left edge goes so that it lines up with the button's
 *  outer edge, inside the window. */
export function menuLeft(button: DOMRect, width: number): number {
  const wanted = isRTL() ? button.left : button.right - width;
  return Math.min(Math.max(4, wanted), innerWidth - width - 4);
}
