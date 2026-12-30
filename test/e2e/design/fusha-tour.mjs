// A short film of a cleanup on the Disk space page: scan, review, clean up,
// restore. Invented data, as in fusha.mjs. Writes numbered frames and a list
// of how long each stays; scripts/fusha-gif.sh makes the GIF.
//   cd web && npx vite --port 5199
//   cd test/e2e && node design/fusha-tour.mjs <outdir>
import { chromium } from 'playwright-core';
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { api, sample, services, snapshot } from './fixtures.mjs';
import { fusha } from './fusha-fixtures.mjs';

const base = process.env.DESIGN_URL ?? 'http://127.0.0.1:5199';
const out = process.argv[2];
if (!out) throw new Error('usage: fusha-tour.mjs <outdir>');
mkdirSync(out, { recursive: true });

const summary = fusha('GET', '/fusha/summary');
summary.mounts[0].low = false;
summary.metered = false;
summary.held = { count: 0, bytes: 0 };
const all = fusha('GET', '/fusha/findings').items;
const picks = all.filter((f) => f.group === 'projects' && f.preselect);
let left = all.map((f) => ({ ...f, preselect: picks.includes(f) }));
let held = [];
let past = [];
let socket;
const push = (data) => socket?.send(JSON.stringify({ topic: 'fusha', data }));

function answer(method, path) {
  const steps = picks.map((f) => ({ finding: f.id, title: f.title, path: f.path, bytes: f.bytes - f.shared, label: f.label, method: 'hold', status: 'done' }));
  if (path === '/fusha/summary') return summary;
  if (path === '/fusha/findings') return { items: left };
  if (path === '/fusha/ops') return { held, past };
  if (method === 'POST' && path === '/fusha/scans') return { ...summary.user, status: 'running', files: 0, bytes: 0 };
  if (method === 'POST' && path === '/fusha/plans') return { id: 13, token: 'x', mode: 'hold', now: 0, later: steps.reduce((n, s) => n + s.bytes, 0), steps, refused: [] };
  if (path.endsWith('/execute')) {
    const until = new Date(Date.now() + 71.6 * 3600e3).toISOString();
    held = picks.map((f, i) => ({ id: 60 + i, title: f.title, path: f.path, bytes: f.bytes - f.shared, until }));
    past = [{ id: 13, at: new Date().toISOString(), status: 'done', freed: 0, steps }];
    left = left.filter((f) => !f.preselect);
    return {};
  }
  const id = Number(/^\/fusha\/ops\/(\d+)\/restore$/.exec(path)?.[1]);
  if (id && method === 'GET') return { token: 'y', to: held.find((h) => h.id === id).path };
  if (id) {
    past[0].steps[id - 60].status = 'restored';
    held = held.filter((h) => h.id !== id);
    return {};
  }
  return fusha(method, path) ?? api[path];
}

const browser = await chromium.launch({ ...(process.env.BROWSER && { executablePath: process.env.BROWSER }), args: ['--no-sandbox'] });
const ctx = await browser.newContext({ viewport: { width: 1120, height: 700 }, colorScheme: 'dark', reducedMotion: 'reduce' });
await ctx.addInitScript(() => {
  localStorage.setItem('hearth.session', 'a'.repeat(43));
  localStorage.setItem('hearth.lang', 'en');
  localStorage.setItem('hearth.theme', 'dark');
  // A pointer, as the browser draws none in a screenshot.
  addEventListener('DOMContentLoaded', () => {
    const dot = document.createElement('div');
    dot.id = 'tour';
    dot.popover = 'manual';
    dot.style.cssText = 'position:fixed;inset:auto;margin:0;width:22px;height:22px;padding:0;border-radius:50%;border:2px solid #fff;background:#ff8a3dcc;pointer-events:none;transform:translate(-50%,-50%)';
    document.body.append(dot);
  });
});
const page = await ctx.newPage();
page.on('pageerror', (e) => {
  throw e;
});
await page.route('**/api/v1/**', (r) => {
  const path = new URL(r.request().url()).pathname.replace('/api/v1', '');
  const json = answer(r.request().method(), path);
  return json ? r.fulfill({ json }) : r.fulfill({ status: 404, json: { error: `no fixture for ${path}` } });
});
await page.routeWebSocket(/\/api\/v1\/ws$/, (ws) => {
  socket = ws;
  ws.onMessage((raw) => {
    const m = JSON.parse(String(raw));
    const data = m.op === 'sub' && { metrics: sample, services, docker: snapshot }[m.topic];
    if (data) ws.send(JSON.stringify({ topic: m.topic, data }));
  });
});

const frames = [];
async function frame(ms) {
  const file = `${String(frames.length).padStart(3, '0')}.png`;
  await page.screenshot({ path: join(out, file) });
  frames.push({ file, ms });
}
async function click(target, ms = 900) {
  const b = await target.boundingBox();
  await page.evaluate(
    ([x, y]) => {
      const dot = document.getElementById('tour');
      Object.assign(dot.style, { left: `${x}px`, top: `${y}px` });
      dot.showPopover();
    },
    [b.x + b.width / 2, b.y + b.height / 2],
  );
  await frame(ms);
  await page.evaluate(() => document.getElementById('tour').hidePopover());
  await target.click();
  await page.waitForTimeout(250);
}

await page.goto(`${base}/#/fusha`);
await page.locator('.fusha > nav').first().waitFor();
await page.waitForTimeout(500);
await frame(1400);
await click(page.getByRole('button', { name: 'Scan', exact: true }).first());
for (const part of [0.2, 0.5, 0.8]) {
  push({ ...summary.user, status: 'running', files: Math.round(412388 * part), bytes: 187e9 * part });
  await page.waitForTimeout(150);
  await frame(450);
}
push(summary.user);
await page.waitForTimeout(300);
await click(page.getByRole('navigation', { name: 'Disk space' }).getByRole('link', { name: 'Projects' }));
await frame(1800);
await click(page.getByRole('button', { name: 'Review', exact: true }));
await frame(2600);
await click(page.getByRole('dialog').getByRole('button', { name: 'Clean up' }));
await page.waitForTimeout(400);
await frame(2200);
await click(page.getByRole('button', { name: `Restore ${picks[0].title}` }));
await frame(1500);
await click(page.getByRole('dialog').getByRole('button', { name: 'Restore', exact: true }));
await page.waitForTimeout(300);
await frame(2600);
await browser.close();
// ffmpeg's list format; the last picture is named twice, or it is not shown.
writeFileSync(join(out, 'frames.txt'), [...frames.map((f) => `file '${f.file}'\nduration ${f.ms / 1000}`), `file '${frames.at(-1).file}'`].join('\n') + '\n');
console.log(`fusha-tour: ${frames.length} frames`);
