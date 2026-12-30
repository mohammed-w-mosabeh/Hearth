#!/usr/bin/env node
// Measures the built UI against the budget in CLAUDE.md, gzipped:
// - the first load (what index.html names, and the charts) under 300 KB;
// - each lazy page (its chunks, styles and one language of strings) under 40 KB.
// The Arabic strings replace the English ones and xterm.js is excluded, as the budget says.
import { readdirSync, readFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';

const FIRST = 300 * 1024;
const PAGE = 40 * 1024;
const dir = new URL('../web/dist/', import.meta.url);
const files = readdirSync(new URL('assets/', dir)).filter((f) => /\.(js|css)$/.test(f));
const text = (f) => readFileSync(new URL(`assets/${f}`, dir), 'utf8');
const size = (names) => [...names].reduce((n, f) => n + gzipSync(text(f), { level: 9 }).length, 0);
const known = new Set(files);

const first = new Set([...readFileSync(new URL('index.html', dir), 'utf8').matchAll(/assets\/([\w.-]+\.(?:js|css))/g)].map((m) => m[1]));
// What a chunk imports at its top comes with it; import() does not.
const withImports = (names, seen = new Set()) => {
  for (const f of names) {
    if (seen.has(f) || !known.has(f)) continue;
    seen.add(f);
    if (f.endsWith('.js')) withImports([...text(f).matchAll(/(?:from|import)\s*["']\.\/([\w.-]+\.js)["']/g)].map((m) => m[1]), seen);
  }
  return seen;
};
const load = withImports(first);
for (const f of files) if (/^uplot/i.test(f)) load.add(f);
if (![...load].some((f) => f.startsWith('index-'))) throw new Error('index.html names no script: is web/dist built?');

// The styles the build loads with a lazy chunk: import(`./X.js`),__vite__mapDeps([3,5]).
const styles = new Map();
for (const f of files.filter((x) => x.endsWith('.js'))) {
  const t = text(f);
  const list = [...(/m\.f=\[([^\]]*)\]/.exec(t)?.[1] ?? '').matchAll(/"assets\/([^"]+)"/g)].map((m) => m[1]);
  for (const m of t.matchAll(/import\([`"']\.\/([\w.-]+\.js)[`"']\),__vite__mapDeps\(\[([\d,]*)\]\)/g))
    styles.set(m[1], m[2].split(',').filter(Boolean).map((i) => list[Number(i)]).filter((x) => x?.endsWith('.css')));
}
// The string files a page asks for, as its line in lazy.ts names them.
const lazy = readFileSync(new URL('../web/src/lib/lazy.ts', import.meta.url), 'utf8');
const strings = (page) => {
  const line = lazy.split('\n').find((l) => l.includes(`/${page}.svelte'`)) ?? '';
  return [...line.matchAll(/loadStrings\('(\w+)'\)/g)].flatMap((m) => files.filter((f) => f.startsWith(`${m[1]}.en-`)));
};

let bad = size(load) > FIRST;
console.log(`first load ${size(load)} of ${FIRST} bytes`);
const counted = new Set(load);
const pages = files.filter((f) => /^[A-Z]\w*-/.test(f) && f.endsWith('.js') && !load.has(f));
for (const f of pages) {
  const page = withImports([f]);
  for (const x of load) page.delete(x);
  for (const c of styles.get(f) ?? []) if (!load.has(c)) page.add(c);
  for (const x of page) counted.add(x);
  for (const x of strings(f.split('-')[0])) page.add(x);
  console.log(`page ${f.split('-')[0]} ${size(page)} of ${PAGE} bytes`);
  if (size(page) > PAGE) bad = true;
}
// Nothing may slip past the count.
const rest = files.filter((f) => !counted.has(f) && !/^(terminal|xterm|ar|\w+\.(en|ar))-/i.test(f));
if (rest.length > 0) console.log(`not in any count: ${rest.map((f) => `${f} ${size([f])}`).join(', ')}`);
process.exit(bad || rest.length > 0 ? 1 : 0);
