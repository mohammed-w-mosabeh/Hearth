// The recovery headline, what Home counts, the way to each of the eight
// areas, and every new page in both languages (docs/specs/plus.md, R14).
import { expect, test, type Page } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;
const key = process.env.HEARTH_KEY ?? '';
const BAD = '<img src=x onerror="window.__xss=1">';
const now = Date.now();
const day = 864e5;
const PAGES = ['restore', 'backups', 'config', 'updates', 'permissions', 'shares', 'tailscale', 'launcher', 'ai'];
test.use({ actionTimeout: 10_000 });

async function open(page: Page, path = '', lang = 'en', theme = 'dark'): Promise<void> {
  await page.goto(`${origin}/#/`);
  await page.evaluate(([k, l, th]) => {
    localStorage.setItem('hearth.session', k as string);
    localStorage.setItem('hearth.lang', l as string);
    localStorage.setItem('hearth.theme', th as string);
  }, [key, lang, theme]);
  await page.goto(`${origin}/#/${path}`);
  await page.reload();
  await expect(page.locator('main h1').first()).toBeVisible();
}

const recovery = (page: Page, more: object): Promise<void> =>
  page.route('**/api/v1/recovery', (r) => r.fulfill({ json: { light: 0, full: 0, backups: 0, stored: 0, proven: 0, changed: 0, more: false, unknown: [], ...more } }));

test('one headline says what could be brought back, on Home and on its pages', async ({ page }) => {
  await open(page);
  const box = page.getByTestId('recovery');
  await expect(box.getByRole('heading')).toHaveText('If this machine broke now, what could you get back?');
  await expect(box).toContainText('Your files: nothing.'); // the real answer of a new machine

  await recovery(page, { full: now - day, light: now, backups: 1, stored: now, proven: now - 20 * day, changed: 3 });
  await page.reload();
  await expect(box).toContainText('more than 14 days ago');
  await expect(box).toContainText('all of it');
  await expect(box).toContainText('changed since then: 3.');
  await box.getByRole('link', { name: 'Open backups' }).click();
  await expect(page).toHaveURL(/#\/backups$/);
  await expect(page.getByTestId('recovery').getByRole('link')).toHaveCount(2); // not to itself
  await recovery(page, { unknown: ['restore', 'backups'] });
  await page.reload();
  await expect(page.getByTestId('recovery')).toContainText('could not read its backups');
});

test('Home counts what the new areas find, and each row leads to its page', async ({ page }) => {
  await page.route('**/api/v1/backups/attention', (r) => r.fulfill({ json: { items: [{ backup: 'a', name: BAD, kind: 'unproven' }, { backup: 'b', name: 'Photos', kind: 'broken' }] } }));
  await page.route(/\/api\/v1\/alerts\/events/, (r) => r.fulfill({ json: { events: [{ id: 7, rule_id: 1, rule_name: BAD, metric: 'service.down', instance: BAD, severity: 'warning', started_at: now, value: 1, threshold: 0 }] } }));
  await open(page);
  const rows = page.locator('.attention li');
  await expect(rows.filter({ hasText: 'no restore was proven in the last 14 days' })).toContainText(BAD);
  await expect(rows.filter({ hasText: 'failed a test' })).toContainText('Photos');
  await expect(rows.filter({ hasText: 'does not answer' })).toContainText(BAD);
  await page.getByRole('button', { name: /^Health \d+ of 100/ }).click();
  for (const s of ['No proven restore in 14 days', 'Failed backup tests', 'Launcher services that are down']) await expect(page.locator('#health-deductions table')).toContainText(s);
  await rows.filter({ hasText: 'does not answer' }).getByRole('link', { name: 'Open the Launcher' }).click();
  await expect(page).toHaveURL(/#\/launcher$/);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
});

test('every area is one click from Home, and its things to do are in Ctrl+K', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  for (const p of PAGES) {
    await open(page);
    const link = page.locator(`nav a[href="#/${p}"]`).first();
    if (!(await link.isVisible())) await page.locator('nav').getByRole('button', { expanded: false }).first().click();
    await link.click();
    await expect(page).toHaveURL(new RegExp(`#/${p}$`));
    await expect(page.locator('main h1').first()).toBeVisible();
  }
  for (const [words, to] of [['rollback', 'restore'], ['Back up now', 'backups'], ['Undo a change', 'config'], ['Why did an update', 'updates'], ['Take a right', 'permissions'], ['Share a folder', 'shares'], ['Let an AI', 'ai']] as const) {
    await page.keyboard.press('Control+k');
    await page.keyboard.type(words);
    await expect(page.getByRole('dialog').getByRole('combobox')).toHaveValue(words);
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`#/${to}$`));
  }
});

test('an automation can watch a service and make a point, and nothing goes back by itself', async ({ page }) => {
  const name = `NAS ${BAD}`;
  await page.route('**/api/v1/launcher', async (r) => {
    const j = (await (await r.fetch()).json()) as { services: object[] };
    j.services = [{ id: 1, name, url: 'http://10.0.0.2/', group: '', alias: '', tags: [], more_urls: [], health_check: true, alert: true }, { id: 2, name: 'Quiet', url: 'http://10.0.0.3/', group: '', alias: '', tags: [], more_urls: [], health_check: true, alert: false }];
    return r.fulfill({ json: j });
  });
  await open(page, 'automations');
  await page.getByRole('button', { name: /New automation|Blank|From scratch/ }).first().click();
  const dialog = page.getByRole('dialog');
  await dialog.locator('select').filter({ has: page.locator('option[value="service"]') }).selectOption('service');
  const pick = dialog.getByRole('combobox', { name: 'Service' });
  await expect(pick.locator('option')).toHaveCount(2); // any, and the one with an alert
  await pick.selectOption(name);
  await dialog.getByRole('button', { name: /action/i }).first().click();
  const action = dialog.getByRole('combobox', { name: 'Action' }).first();
  await action.selectOption('restore/make');
  await expect(dialog.locator('select').filter({ has: page.locator('option[value="light"]') })).toHaveValue('light');
  const keys = await action.locator('option').evaluateAll((o) => o.map((x) => (x as HTMLOptionElement).value));
  for (const k of ['backup/run', 'backup/test', 'sysbackup/run', 'launcher/check']) expect(keys).toContain(k);
  expect(keys.filter((k) => /rollback|undo|(^|\/)restore$|replace/.test(k))).toEqual([]);
  const all = await page.evaluate(async (k) => ((await (await fetch('/api/v1/automations/actions', { headers: { Authorization: `Bearer ${k}` } })).json()) as { actions: { key: string }[] }).actions.map((a) => a.key), key);
  expect(all.filter((k) => /\/(.*rollback.*|.*undo.*|restore|replace|full-(rollback|delete|setup|unpin))$/.test(k))).toEqual([]);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
});

test('the report has the areas', async ({ page }) => {
  await open(page, 'reports');
  const table = page.locator('main table').filter({ hasText: 'Restore points' });
  await expect(table).toContainText('Backups', { timeout: 20_000 });
  await expect(table).toContainText('Launcher');
});

for (const [lang, theme] of [['ar', 'dark'], ['ar', 'light'], ['en', 'light']] as const)
  test(`every new page in ${lang}, ${theme}: no overflow, no missing word, axe`, async ({ page }) => {
    test.setTimeout(180_000);
    for (const p of ['', ...PAGES]) {
      await open(page, p, lang, theme);
      if (['', 'restore', 'backups', 'config'].includes(p)) await expect(page.getByTestId('recovery').locator('li').first()).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.dir || 'ltr'), p).toBe(lang === 'ar' ? 'rtl' : 'ltr');
      for (const width of [1280, 390]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth), `${p} at ${width}`).toBeLessThanOrEqual(1);
      }
      await page.setViewportSize({ width: 1280, height: 900 });
      expect(await page.locator('main').innerText(), p).not.toMatch(/\b(rec|rp|fb|ch|up|sh|tn|fp|ai|launch|health)\.[a-z]+[A-Za-z.]*\b/);
      expect(await violations(page), p).toEqual([]);
    }
  });

test('the keyboard reaches and works every control of the new pages', async ({ page }) => {
  test.setTimeout(120_000);
  for (const p of PAGES) {
    await open(page, p);
    await page.waitForTimeout(300);
    const want = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>('main a[href], main button, main input, main select, main textarea, main summary')].filter((e) => e.checkVisibility() && !(e as HTMLButtonElement).disabled && e.tabIndex >= 0 && !(e instanceof HTMLInputElement && e.type === 'radio')).length);
    await page.locator('main h1').first().click();
    const seen = new Set<string>();
    for (let i = 0; i < want + 60; i++) {
      await page.keyboard.press('Tab');
      const at = await page.evaluate(() => {
        const e = document.activeElement as HTMLElement | null;
        if (!e?.closest('main')) return '';
        const all = [...document.querySelectorAll('main *')];
        const s = getComputedStyle(e);
        return `${all.indexOf(e)}|${s.outlineStyle !== 'none' || s.boxShadow !== 'none' ? 'ring' : 'none'}|${(e as HTMLInputElement).type ?? ''}`;
      });
      if (at && !at.endsWith('|radio')) seen.add(at);
    }
    expect([...seen].filter((s) => s.includes('|none|')), `${p}: focus is shown`).toEqual([]);
    expect(seen.size, p).toBeGreaterThanOrEqual(want);
  }
});

// The small things that join the areas (docs/plus/IDEAS.md, R16).
test('a tile tells of a newer image, Why? of its neighbours, and the way leads on', async ({ page }) => {
  const service = (id: number, name: string): object => ({ id, position: id, name, url: 'http://127.0.0.1:9/', urls: ['http://127.0.0.1:9/'], description: '', icon: '', group: '', container: 'c', health_check: true, check_port: 0, host_id: 1, more_urls: [], alias: '', tags: [], same_tab: false, pin: 0, parent_id: 0, paused: false, alert: false, check_path: '', check_method: '', check_codes: '', check_timeout: 0, login_down: false, cert_sha: '', size: '', favourite: false, hidden: false, card: null, opens: 0, opened_at: 0 });
  await page.route('**/api/v1/launcher/services/2/why', (r) => r.fulfill({ json: { reason: 'refused', url: 'http://127.0.0.1:9/', time: now, facts: [{ key: 'neighbours', value: '2/3' }, { key: 'neighbours', value: BAD }], fixes: [] } }));
  await page.route('**/api/v1/launcher', (r) => r.fulfill({ json: { services: [service(1, 'Newer'), service(2, 'Down')], hosts: [{ id: 1, name: 'This machine', self: true, addresses: [] }], status: { 1: { state: 'up', latency_ms: 3, since: now, time: now }, 2: { state: 'down', latency_ms: 0, since: now, time: now } }, icons: {}, layout: { pages: [], groups: [] }, cards: {}, keys: {}, newer: [1], background: '' } }));
  await open(page, 'launcher');
  const main = page.locator('main');
  await expect(main.getByText('A newer image is available.')).toHaveCount(1);
  await page.getByRole('button', { name: /^Why/ }).click();
  const why = page.getByRole('dialog');
  await expect(why).toContainText('Others on the same machine that answer');
  await expect(why).toContainText('2/3');
  await expect(why).toContainText(BAD);
  await why.getByRole('button', { name: 'Close' }).click();
  await main.getByRole('link', { name: 'Applications', exact: true }).click();
  await expect(page).toHaveURL(/#\/applications/);
  expect(await page.evaluate(() => (window as { __xss?: number }).__xss)).toBeUndefined();
});

test('a printed rescue card that no longer fits is told', async ({ page }) => {
  const card = { system: 'Debian', model: 'Box', uefi: false, hidden: false, seconds: 5, root_locked: true, beside: '' };
  let beside = '/home/hearth-points/hearth-rescue';
  await page.route('**/api/v1/restore', (r) => r.fulfill({ json: { points: [], settings: { hook: false, keep: 20 }, used: 0, free: 1e9, total: 1e9, open: false } }));
  await page.route('**/api/v1/restore/full', (r) => r.fulfill({ json: { points: [], settings: { on: true, auto: true, place: 'p', keep: 5, provider: 'copy' }, menu: true, restart: false, card: { ...card, beside } } }));
  await open(page, 'restore');
  await expect(page.getByText('This machine changed since the rescue card was printed')).toHaveCount(0);
  await page.evaluate(() => (window.print = () => undefined));
  await page.getByRole('link', { name: 'Rescue card to print' }).click();
  await page.evaluate(() => (window.print = () => undefined));
  await page.getByRole('button', { name: 'Print or save as PDF' }).click();
  beside = `/srv/${BAD}`;
  await page.goto(`${origin}/#/restore`);
  await page.reload();
  const told = page.getByText('This machine changed since the rescue card was printed');
  await expect(told).toBeVisible();
  await told.getByRole('link').click();
  await expect(page).toHaveURL(/restore\?q=card/);
});

test('an update in Changes leads to the point made before it', async ({ page }) => {
  await page.route(/\/api\/v1\/changes(\?|$)/, (r) => r.fulfill({ json: { events: [
    { t: new Date(now).toISOString(), source: 'packages', kind: 'upgraded', subject: 'nginx', before: '1', after: '2' },
    { t: new Date(now - 5 * day).toISOString(), source: 'packages', kind: 'upgraded', subject: 'curl', before: '1', after: '2' }] } }));
  await page.route('**/api/v1/restore', (r) => r.fulfill({ json: { points: [{ id: 'p', time: now - 60_000, level: 'light', trigger: 'update', count: 1, changed: 1, saved: 1, not: 0, size: 1, pinned: false, kept: false, snapshot: '', kernel: '', names: [] }], settings: { hook: false, keep: 20 }, used: 0, free: 1e9, total: 1e9, open: false } }));
  await open(page, 'changes');
  const link = page.getByRole('link', { name: 'restore point before it' });
  await expect(link).toHaveCount(1);
  await link.click();
  await expect(page).toHaveURL(/#\/restore$/);
});

test('someone outside the group reads what is missing, in their own language', async ({ page }) => {
  await page.route(/\/api\/v1\/config\//, (r) => r.fulfill({ status: 403, json: { error: 'broker: not a member', code: 'not_member' } }));
  await page.route(/\/api\/v1\/updates/, (r) => r.fulfill({ status: 503, json: { error: 'the updates could not be read' } }));
  await open(page, 'config');
  await expect(page.locator('main')).toContainText('answers only members of the group “hearth”');
  await expect(page.locator('main')).not.toContainText('broker:');
  await open(page, 'updates', 'ar');
  await expect(page.locator('main')).toContainText('تعذّرت قراءة التحديثات.');
  await expect(page.locator('main')).not.toContainText('could not be read');
});
