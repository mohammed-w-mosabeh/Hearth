// The production build shortens message keys (web/src/lib/i18n/pack.ts). This
// opens every page of it and of the dev server on the same fixtures, in both
// languages, and fails when their text differs. Not part of `make itest`.
//   cd web && npx vite --port 5199 & npx vite preview --port 5198
//   cd test/e2e && BROWSER=/usr/bin/chromium node design/packed.mjs
import { chromium } from 'playwright-core';
import { readFileSync } from 'node:fs';
import { api, sample, services, snapshot } from './fixtures.mjs';
import { fusha } from './fusha-fixtures.mjs';

const dev = process.env.DESIGN_URL ?? 'http://127.0.0.1:5199';
const built = process.env.BUILT_URL ?? 'http://127.0.0.1:5198';
const router = readFileSync(new URL('../../../web/src/lib/router.svelte.ts', import.meta.url), 'utf8');
const routes = [...router.matchAll(/\{ id: '([a-z]+)', label:/g)].map((m) => m[1]);
if (routes.length < 20) throw new Error('no routes found in router.svelte.ts');

const browser = await chromium.launch({ ...(process.env.BROWSER && { executablePath: process.env.BROWSER }), args: ['--no-sandbox'] });

/** What the page says: its text, and the names only a screen reader gets. */
async function text(base, route, lang) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 }, reducedMotion: 'reduce' });
  await ctx.addInitScript((l) => {
    localStorage.setItem('hearth.session', 'a'.repeat(43));
    localStorage.setItem('hearth.lang', l);
  }, lang);
  const page = await ctx.newPage();
  await page.clock.setFixedTime(new Date('2026-11-02T12:00:00Z'));
  await page.route('**/api/v1/**', (r) => {
    const url = new URL(r.request().url());
    const path = url.pathname.replace('/api/v1', '');
    const hit = fusha(r.request().method(), path, url.searchParams) ?? api[path];
    return hit ? r.fulfill({ json: hit }) : r.fulfill({ status: 404, json: { error: 'no fixture' } });
  });
  await page.routeWebSocket(/\/api\/v1\/ws$/, (ws) => {
    ws.onMessage((raw) => {
      const m = JSON.parse(String(raw));
      const data = m.op === 'sub' && { metrics: sample, services, docker: snapshot }[m.topic];
      if (data) ws.send(JSON.stringify({ topic: m.topic, data }));
    });
  });
  await page.goto(`${base}/#/${route === 'home' ? '' : route}`);
  await page.locator('main > *').first().waitFor({ state: 'attached' });
  await page.waitForLoadState('networkidle');
  await page.waitForTimeout(400);
  const out = await page.evaluate(() => {
    // Live figures: they come when they come.
    document.querySelector('.pulse')?.remove();
    const names = [...document.querySelectorAll('[aria-label], [title], [placeholder]')].map((e) => ['aria-label', 'title', 'placeholder'].map((a) => e.getAttribute(a) ?? '').join('|'));
    return `${document.body.innerText}\n${names.join('\n')}`.split('\n').map((l) => l.trim()).filter(Boolean);
  });
  await ctx.close();
  return out;
}

const jobs = routes.flatMap((r) => ['en', 'ar'].map((l) => [r, l]));
const count = jobs.length;
let lines = 0;
let bad = 0;
await Promise.all(
  Array.from({ length: 3 }, async () => {
    for (let job = jobs.shift(); job; job = jobs.shift()) {
      const [a, b] = await Promise.all([text(dev, ...job), text(built, ...job)]);
      lines += a.length;
      const at = a.findIndex((l, i) => l !== b[i]);
      if (at < 0 && a.length === b.length) continue;
      bad++;
      console.error(`${job.join(' ')}: "${a[at] ?? ''}" in development, "${b[at < 0 ? a.length : at] ?? ''}" when built`);
    }
  }),
);
await browser.close();
if (bad > 0) process.exit(1);
console.log(`packed: ${count} pages, ${lines} lines, the same in both`);
