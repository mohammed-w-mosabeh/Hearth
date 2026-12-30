// The Launcher to take along: a bookmarks file, and one page that needs
// nothing else. Neither holds a key: what looks like one leaves the links.

import { isRTL, lang, t } from './i18n';
import { safeLink, type Service } from './launch';
import { builtinName, initial } from './launcher';
import { sections, type Layout, type Section } from './arrange';

/** All pages as one list; with more than one, each page is a folder. Hidden
 *  services and helpers stay out, as on the page itself. */
export function exported(services: Service[], l: Layout): Section[] {
  if (l.pages.length < 2) return sections(services, l, l.pages[0] ?? '', '', false);
  return l.pages
    .map((name): Section => ({ group: { name, page: '', parent: '', colour: '', collapsed: false }, services: [], inside: sections(services, l, name, '', false) }))
    .filter((p) => p.inside.length > 0);
}

// As internal/safeexec and internal/backup (SECURITY S19).
const secret = /pass|pwd|token|secret|key|auth|cred/i;

/** u without the parts of its query and fragment that are named like a key,
 *  or null when it is not a link. */
export function publicLink(u: string): string | null {
  if (safeLink(u) === null) return null;
  const p = new URL(u);
  if (p.search !== '') {
    const all = p.search.slice(1).split(/[&;]/);
    const name = (x: string): string => {
      const raw = x.split('=')[0] as string;
      try {
        return decodeURIComponent(raw.replace(/\+/g, ' '));
      } catch {
        return raw;
      }
    };
    const kept = all.filter((x) => !secret.test(name(x)));
    if (kept.length !== all.length) p.search = kept.join('&');
  }
  if (secret.test(p.hash)) p.hash = '';
  return p.href;
}

const entity: Record<string, string> = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
export const esc = (s: string): string => s.replace(/[&<>"']/g, (c) => entity[c] as string).replace(/\p{Cc}/gu, ' ');

/** The bookmarks file every browser reads. */
export function bookmarks(all: Section[]): string {
  const link = (s: Service, pad: string): string => {
    const u = publicLink(s.url);
    return u === null ? '' : `${pad}<DT><A HREF="${esc(u)}">${esc(s.name)}</A>\n`;
  };
  const folder = (s: Section, pad: string): string => {
    const inner = (p: string): string => s.services.map((x) => link(x, p)).join('') + s.inside.map((x) => folder(x, p)).join('');
    return s.group ? `${pad}<DT><H3>${esc(s.group.name)}</H3>\n${pad}<DL><p>\n${inner(`${pad}    `)}${pad}</DL><p>\n` : inner(pad);
  };
  return `<!DOCTYPE NETSCAPE-Bookmark-file-1>\n<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">\n<TITLE>Bookmarks</TITLE>\n<H1>Bookmarks</H1>\n<DL><p>\n    <DT><H3>Hearth</H3>\n    <DL><p>\n${all.map((s) => folder(s, '        ')).join('')}    </DL><p>\n</DL><p>\n`;
}

const css = `:root{color-scheme:light dark;--b:#f7f3ec;--s:#fffdf8;--t:#1f1b16;--m:#635a4e;--l:#ddd3c4;--a:#a84f05}
@media(prefers-color-scheme:dark){:root{--b:#14120f;--s:#1c1915;--t:#ede6da;--m:#a39a8c;--l:#353029;--a:#f59e0b}}
*{box-sizing:border-box}body{margin:0;padding:20px;background:var(--b);color:var(--t);font:16px/1.5 system-ui,sans-serif}
main{max-width:900px;margin:auto}h1{font-size:22px;margin:0 0 4px}h2{font-size:16px;margin:24px 0 8px}h3{font-size:14px;margin:16px 0 8px;color:var(--m)}
p{color:var(--m);margin:0;font-size:14px}ul{list-style:none;margin:0;padding:0;display:grid;gap:10px;grid-template-columns:repeat(auto-fill,minmax(min(100%,200px),1fr))}
a{display:flex;align-items:center;gap:12px;min-height:56px;padding:10px;color:inherit;text-decoration:none;background:var(--s);border:1px solid var(--l);border-radius:10px;overflow-wrap:anywhere}
a:hover,a:focus-visible{border-color:var(--a)}i{flex:none;display:grid;place-items:center;width:36px;height:36px;font-style:normal;font-weight:600;color:var(--a)}
img,svg{width:32px;height:32px;object-fit:contain}`;

/** One page with names, links and icons. picture draws a built-in icon. */
export function page(all: Section[], title: string, picture: (name: string) => string): string {
  const icon = (s: Service): string => {
    if (s.icon_data && /^data:image\/(png|webp|svg\+xml);base64,[A-Za-z0-9+/=]+$/.test(s.icon_data)) return `<img src="${s.icon_data}" alt="">`;
    const own = builtinName(s.icon);
    return own ? picture(own) : esc(initial(s.name));
  };
  const link = (s: Service): string => {
    const u = publicLink(s.url);
    return u === null ? '' : `<li><a href="${esc(u)}" rel="noopener noreferrer"><i aria-hidden="true">${icon(s)}</i><span dir="auto">${esc(s.name)}</span></a></li>\n`;
  };
  const block = (s: Section, h: 'h2' | 'h3'): string =>
    `<section>${s.group ? `<${h} dir="auto">${esc(s.group.name)}</${h}>` : ''}\n${s.services.length ? `<ul>\n${s.services.map(link).join('')}</ul>` : ''}${s.inside.map((x) => block(x, 'h3')).join('')}</section>\n`;
  return `<!doctype html>\n<html lang="${lang()}" dir="${isRTL() ? 'rtl' : 'ltr'}">\n<head>\n<meta charset="utf-8">\n<meta name="viewport" content="width=device-width">\n<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">\n<meta name="referrer" content="no-referrer">\n<title>${esc(title)}</title>\n<style>${css}</style>\n</head>\n<body><main>\n<h1>${esc(title)}</h1>\n<p>${esc(t('launch.t.pageWhy'))}</p>\n${all.map((s) => block(s, 'h2')).join('')}</main></body>\n</html>\n`;
}

/** Hands text to the browser as a file. */
export function download(name: string, type: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
