// Memory and CPU of hearthd with every new feature in use (docs/specs/plus.md
// R14): 40 services with checks, AI clients on, 20 automations; first with no
// page open, then with each page open for a while. Fails over the budget.
//   HEARTH_URL='http://127.0.0.1:PORT/auth?t=TOKEN' HEARTH_PID=PID node design/budget.mjs
// Use a throwaway hearthd: this fills it with invented services.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { chromium } from 'playwright-core';

const pid = process.env.HEARTH_PID;
const base = process.env.HEARTH_URL ?? '';
const origin = new URL(base).origin;
const wait = (s) => new Promise((r) => setTimeout(r, s * 1000));
const hz = Number(execFileSync('getconf', ['CLK_TCK']).toString());
const ticks = () => readFileSync(`/proc/${pid}/stat`, 'utf8').split(') ')[1].split(' ').slice(11, 13).reduce((a, b) => a + Number(b), 0);
const mb = () => Number(/VmRSS:\s+(\d+)/.exec(readFileSync(`/proc/${pid}/status`, 'utf8'))[1]) / 1024;

let failed = false;
async function measure(what, seconds, maxMB, maxCPU) {
  const from = ticks();
  const start = performance.now();
  let peak = 0;
  for (let i = 0; i < seconds; i++) {
    await wait(1);
    peak = Math.max(peak, mb());
  }
  const cpu = ((ticks() - from) / hz / ((performance.now() - start) / 1000)) * 100;
  const ok = peak < maxMB && cpu < maxCPU;
  failed ||= !ok;
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}: ${peak.toFixed(1)} MB at most, ${cpu.toFixed(2)}% CPU (budget ${maxMB} MB, ${maxCPU}%)`);
}

const app = createServer((_, res) => res.end('<title>App</title>ok')).listen(0, '127.0.0.1');
await new Promise((r) => app.once('listening', r));
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM ?? '/usr/bin/chromium', args: ['--no-sandbox'] });
const page = await browser.newPage();
await page.goto(base);
await page.waitForFunction(() => localStorage.getItem('hearth.session') !== null);
const key = await page.evaluate(() => localStorage.getItem('hearth.session'));
await page.goto('about:blank');

async function send(method, path, body) {
  for (;;) {
    const r = await fetch(`${origin}/api/v1/${path}`, { method, headers: { Authorization: `Bearer ${key}`, Origin: origin, 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (r.ok) return;
    if (r.status !== 429) throw new Error(`${path}: ${r.status} ${await r.text()}`);
    await wait(2); // the rate limit holds here too
  }
}
for (let i = 1; i <= 40; i++) await send('POST', 'launcher/services', { name: `App ${i}`, url: `http://127.0.0.1:${app.address().port}/${i}`, group: `Group ${i % 5}`, health_check: true });
await send('PUT', 'mcp', { on: true, paused: false });
const triggers = [{ kind: 'metric', metric: 'cpu.temp', op: '>', threshold: 90 }, { kind: 'unit_failed' }, { kind: 'new_listener' }, { kind: 'idle', minutes: 30 }, { kind: 'files', folder: '~/Downloads', event: 'new', depth: 0, pattern: '*' }];
for (let i = 0; i < 20; i++) await send('POST', 'automations', { name: `Bench ${i}`, enabled: true, spec: { trigger: triggers[i % triggers.length], then: [{ step: 'wait', seconds: 1 }] } });

await wait(75); // the first run's own work (see scripts/bench.sh)
await measure('no page open', 60, 40, 1);
for (const route of ['', 'launcher', 'restore', 'backups', 'config', 'updates', 'permissions', 'shares', 'tailscale', 'ai']) {
  await page.goto(`${origin}/#/${route}`);
  await page.reload();
  await wait(5); // opening is not idling
  await measure(`${route || 'home'} open`, 15, 60, 3);
}
await browser.close();
app.close();
process.exit(failed ? 1 : 0);
