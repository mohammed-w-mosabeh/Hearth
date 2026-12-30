// The Fusha screens on invented data (docs/specs/fusha.md 6.3): a screenshot
// of each in both themes and both directions, and axe-core on the same page.
// Fails on a serious violation, a page error, a request with no fixture or a
// message key left on screen. Not part of `make itest`.
//   cd web && npx vite --port 5199
//   cd test/e2e && BROWSER=/usr/bin/chromium node design/fusha.mjs <outdir>
import { chromium } from 'playwright-core';
import { mkdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { api, sample, services, snapshot } from './fixtures.mjs';
import { fusha } from './fusha-fixtures.mjs';

const axeSource = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');
const base = process.env.DESIGN_URL ?? 'http://127.0.0.1:5199';
const route = process.env.FUSHA_ROUTE ?? 'fusha';
const out = process.argv[2];
if (!out) throw new Error('usage: fusha.mjs <outdir>');
mkdirSync(out, { recursive: true });

const boxes = (page) => page.locator('.fusha nav .alt').click();
const review = (page) => page.locator('footer .go').click();
const screens = [
  ['overview'],
  ['map'],
  ['map-boxes', 'map', boxes],
  ['projects'],
  ['caches'],
  ['files'],
  ['system'],
  ['review', 'system', async (page) => {
    // One permanent item, so its name has to be typed.
    await page.locator('input[id="f33"]').check();
    await review(page);
    await page.locator('dialog[open]').waitFor();
  }],
  ['ghost'],
  ['growth'],
  ['held'],
  ['settings'],
];

const browser = await chromium.launch({ ...(process.env.BROWSER && { executablePath: process.env.BROWSER }), args: ['--no-sandbox'] });
const bad = [];

async function shoot([name, tab = name, act], scheme, lang) {
  const id = `${name}.${scheme}.${lang === 'ar' ? 'rtl' : 'ltr'}`;
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 }, colorScheme: scheme, reducedMotion: 'reduce' });
  await ctx.addInitScript(
    ([l, t]) => {
      localStorage.setItem('hearth.session', 'a'.repeat(43));
      localStorage.setItem('hearth.lang', l);
      localStorage.setItem('hearth.theme', t);
    },
    [lang, scheme],
  );
  const page = await ctx.newPage();
  page.on('pageerror', (e) => bad.push(`${id}: ${e.message}`));
  await page.route('**/api/v1/**', (r) => {
    const url = new URL(r.request().url());
    const path = url.pathname.replace('/api/v1', '');
    const hit = fusha(r.request().method(), path, url.searchParams) ?? api[path];
    if (hit) return r.fulfill({ json: hit });
    bad.push(`${id}: no fixture for ${path}`);
    return r.fulfill({ status: 404, json: { error: 'no fixture' } });
  });
  await page.routeWebSocket(/\/api\/v1\/ws$/, (ws) => {
    ws.onMessage((raw) => {
      const m = JSON.parse(String(raw));
      const data = m.op === 'sub' && { metrics: sample, services, docker: snapshot }[m.topic];
      if (data) ws.send(JSON.stringify({ topic: m.topic, data }));
    });
  });
  await page.goto(`${base}/#/${route}?q=${tab}`);
  await page.locator('.fusha > nav').first().waitFor();
  await page.waitForLoadState('networkidle');
  if (act) await act(page);
  await page.waitForTimeout(150);
  const raw = (await page.locator('body').innerText()).match(/\bfusha\.[a-z_.]+/g);
  if (raw) bad.push(`${id}: message keys on screen: ${raw.join(' ')}`);
  const wide = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
  if (wide) bad.push(`${id}: wider than the window`);
  await page.evaluate(axeSource);
  const found = await page.evaluate(() => window.axe.run(document, { resultTypes: ['violations'] }));
  for (const v of found.violations)
    if (v.impact === 'serious' || v.impact === 'critical') bad.push(`${id}: ${v.id}: ${v.nodes.slice(0, 3).map((n) => `${n.target.join(' ')} ${n.failureSummary?.split('\n')[1]?.trim()}`).join(' | ')}`);
  await page.screenshot({ path: join(out, `${id}.jpg`), type: 'jpeg', quality: 80 });
  await ctx.close();
}

const jobs = screens.flatMap((s) => ['dark', 'light'].flatMap((c) => ['en', 'ar'].map((l) => () => shoot(s, c, l))));
const count = jobs.length;
await Promise.all(
  Array.from({ length: 4 }, async () => {
    for (let job = jobs.shift(); job; job = jobs.shift()) await job();
  }),
);
await browser.close();
if (bad.length > 0) {
  console.error([...new Set(bad)].join('\n'));
  process.exit(1);
}
console.log(`fusha: ${count} screens, no serious or critical violations`);
