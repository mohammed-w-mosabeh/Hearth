import { beforeAll, describe, expect, it } from 'vitest';
import { layoutOf, newGroup, sections } from './arrange';
import { demoView } from './demo';
import { loadStrings } from './i18n';
import type { Service, Status } from './launch';
import { emptyDraft } from './launcher';
import { bookmarks, esc, page, publicLink } from './launcherExport';

beforeAll(() => loadStrings('launcher'));

const svc = (id: number, more: Partial<Service>): Service => ({ ...emptyDraft(), id, name: `S${id}`, url: 'http://nas.lan/', urls: ['http://nas.lan/'], position: id, host_id: 1, opens: 0, opened_at: 0, ...more });
const evil = '"><script>alert(1)</script>\n<img src=x onerror=alert(1)>';
const all = [
  svc(1, { name: evil, url: 'http://nas.lan/?api_key=SECRET1&x=1#access_token=SECRET2', group: evil }),
  svc(2, { name: 'Pic', icon: 'upload:x', icon_data: 'data:image/svg+xml;base64,PHN2Zy8+' }),
  svc(3, { name: 'Bad pic', icon: 'upload:y', icon_data: 'data:text/html;base64,x" onload="alert(1)' }),
  svc(4, { name: 'Script', url: 'javascript:alert(1)' }),
  svc(5, { name: 'Drawn', icon: 'builtin:globe' }),
];
const view = sections(all, layoutOf(all, { groups: [newGroup(evil)] }), '', '', false);

describe('what leaves Hearth', () => {
  it('holds no key', () => {
    expect(publicLink('http://a/?token=x')).toBe('http://a/');
    expect(publicLink('http://a/?a=1;Pass%77ord=x&b=2')).toBe('http://a/?a=1&b=2');
    expect(publicLink('http://a/?page=2&q=%zz#top')).toBe('http://a/?page=2&q=%zz#top');
    expect(publicLink('javascript:alert(1)')).toBeNull();
    for (const out of [bookmarks(view), page(view, 'T', () => '')]) expect(out).not.toMatch(/SECRET|javascript:/);
  });
  it('is a page where names are only text', () => {
    const out = page(view, evil, (n) => `<svg data-n="${n}"></svg>`);
    // Every tag in it is one that the page writes itself; a browser reads the
    // file in test/e2e/tests/launcher-arrange.spec.ts.
    const tags = [...out.matchAll(/<([a-z][a-z0-9]*)([^>]*)>/gi)];
    expect(new Set(tags.map((m) => m[1]))).toEqual(new Set(['html', 'head', 'meta', 'title', 'style', 'body', 'main', 'h1', 'p', 'section', 'h2', 'ul', 'li', 'a', 'i', 'img', 'span', 'svg']));
    expect(tags.filter((m) => /\son\w+=/i.test(m[2] as string))).toHaveLength(0);
    expect(tags.filter((m) => m[1] === 'a').map((m) => /href="([^"]*)"/.exec(m[2] as string)?.[1])).toEqual(['http://nas.lan/', 'http://nas.lan/', 'http://nas.lan/', 'http://nas.lan/?x=1']);
    expect(tags.filter((m) => m[1] === 'img')).toHaveLength(1);
    expect(out).toContain('<svg data-n="globe">');
  });
  it('is a bookmarks file with a folder for each group', () => {
    const out = bookmarks(view);
    expect(out.startsWith('<!DOCTYPE NETSCAPE-Bookmark-file-1>')).toBe(true);
    expect(out).toContain(`<H3>${esc(evil)}</H3>`);
    expect(out).toContain('<A HREF="http://nas.lan/">Pic</A>');
    expect(out).not.toContain('<script>');
  });
});

it('the demo view keeps nothing real', () => {
  const real = [svc(1, { name: 'Clinic', url: 'http://10.1.2.3:81/', group: 'Private', alias: 'clinic', tags: ['x-ray'], description: 'Doctor', container: 'clinic-web' })];
  const st: Record<string, Status> = { 1: { state: 'down', reason: 'refused', url: 'http://10.1.2.3:81/', redirect: 'clinic.example', helper: 'Clinic DB', latency_ms: 1234, since: 1, time: 1 } };
  const out = JSON.stringify(demoView(real, layoutOf(real, { pages: ['Health', 'B'], groups: [newGroup('Private')] }), st));
  expect(out).not.toMatch(/clinic|10\.1\.2\.3|private|doctor|x-ray|health"|1234/i);
  expect(out).toContain('"state":"down"');
});
