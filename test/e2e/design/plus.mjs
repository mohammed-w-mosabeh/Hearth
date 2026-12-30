// The prototypes of docs/specs/plus.md (web/src/design/Plus*.svelte): each
// screen in both themes and both directions, with axe-core on the same page.
// Fails on a serious violation, a page error or a page wider than the window.
//   cd web && npx vite --port 5199
//   cd test/e2e && BROWSER=/usr/bin/chromium node design/plus.mjs <outdir> [screen…]
import { chromium } from 'playwright-core';
import { mkdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';

const axeSource = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');
const base = process.env.DESIGN_URL ?? 'http://127.0.0.1:5199';
const [, , out, ...only] = process.argv;
if (!out) throw new Error('usage: plus.mjs <outdir> [screen…]');
mkdirSync(out, { recursive: true });
const all = ['launcher', 'launcher-why', 'launcher-add', 'launcher-settings', 'launcher-edit', 'launcher-import', 'points', 'ready', 'rollback', 'rescue', 'backups', 'backup-setup', 'backup-browse', 'config', 'updates', 'update-run', 'flatpak', 'who', 'sharing', 'tailscale', 'ai'];
const browser = await chromium.launch({ ...(process.env.BROWSER && { executablePath: process.env.BROWSER }), args: ['--no-sandbox'] });
const bad = [];

async function set(scheme, lang) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 860 }, deviceScaleFactor: 2, colorScheme: scheme, reducedMotion: 'reduce' });
  await ctx.addInitScript(([l, t]) => { localStorage.setItem('hearth.lang', l); localStorage.setItem('hearth.theme', t); }, [lang, scheme]);
  const page = await ctx.newPage();
  let id = '';
  page.on('pageerror', (e) => bad.push(`${id}: ${e.message}`));
  for (const s of only.length ? only : all) {
    id = `${s}.${scheme}.${lang === 'ar' ? 'rtl' : 'ltr'}`;
    await page.goto(`${base}/design.html?screen=plus-${s}`);
    await page.locator('main h1').first().waitFor();
    await page.waitForLoadState('networkidle');
    await page.addScriptTag({ content: axeSource });
    const { violations } = await page.evaluate(() => globalThis.axe.run());
    for (const v of violations) if (['serious', 'critical'].includes(v.impact)) bad.push(`${id}: ${v.id} ${v.nodes.map((n) => n.target).join(' | ')}`);
    if (await page.evaluate(() => { const m = document.querySelector('main'); return m.scrollWidth > m.clientWidth + 1; })) bad.push(`${id}: wider than the window`);
    await page.screenshot({ path: join(out, `${id}.png`) });
  }
  await ctx.close();
}
await Promise.all([set('dark', 'en'), set('light', 'en'), set('dark', 'ar'), set('light', 'ar')]);
await browser.close();
for (const b of bad) console.error(b);
console.log(bad.length ? `${bad.length} problems` : 'every screen is clean');
process.exit(bad.length ? 1 : 0);
