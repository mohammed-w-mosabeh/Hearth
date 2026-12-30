// Fusha end to end (docs/specs/fusha.md F3): a real scan of the test user's
// home in its own unit, then three levels down the map from the keyboard.
// check.sh makes Fusha/deep/er/film.mkv (600 MB of allocated blocks).
import { chownSync, mkdirSync, statSync, utimesSync, writeFileSync } from 'node:fs';
import { expect, test } from '@playwright/test';
import { violations } from './axe';

const origin = new URL(process.env.HEARTH_URL ?? '').origin;

test('fusha: a scan fills the map, and the list drills down three levels', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  await page.goto(`${origin}/#/fusha`);
  await page.getByRole('button', { name: /^Scan$/ }).first().click();
  const summary = async (): Promise<{ user?: { status: string; files: number; bytes: number }; running?: object }> =>
    (await page.request.get(`${origin}/api/v1/fusha/summary`, { headers: { Authorization: `Bearer ${process.env.HEARTH_KEY ?? ''}` } })).json();
  await expect.poll(async () => (await summary()).user?.status, { timeout: 30_000 }).toBe('done');
  expect((await summary()).user?.bytes).toBeGreaterThan(600_000_000);

  await page.goto(`${origin}/#/fusha?q=map`);
  const list = page.locator('.nodes');
  for (const name of ['Fusha', 'deep', 'er']) {
    const row = list.getByRole('button', { name, exact: true });
    await row.focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('navigation', { name: 'Folder on the map' }).getByRole('button', { name, exact: true })).toBeDisabled();
  }
  await expect(list.getByText('film.mkv')).toBeVisible();
  await expect(page.locator('figure svg path').first()).toBeVisible();
  await list.getByRole('button', { name: /film\.mkv/ }).click();
  await expect(page.locator('dialog.drawer')).toContainText('/Fusha/deep/er/film.mkv');
  await page.keyboard.press('Escape');
  await page.goto(`${origin}/#/fusha?q=files`);
  await expect(page.getByText('film.mkv').first()).toBeVisible();
});

test('fusha: a file is held, listed and restored', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  // What a project's tools made is chosen, since the project rests; it stays
  // for the next test, and the choice holds across the tabs.
  await page.goto(`${origin}/#/fusha?q=projects`);
  const target = page.getByRole('checkbox', { name: /renderer: target/ });
  await expect(target).toBeChecked();
  await target.uncheck();
  await page.getByRole('navigation', { name: 'Disk space' }).getByRole('link', { name: 'Large files' }).click();
  const box = page.getByRole('checkbox', { name: /film\.mkv/ });
  await expect(box).not.toBeChecked(); // a file is never chosen for the user
  await page.getByRole('button', { name: 'Details: film.mkv' }).click();
  const drawer = page.locator('dialog.drawer');
  await expect(drawer).toContainText('/Fusha/deep/er/film.mkv');
  await expect(drawer).toContainText('Kept, then gone');
  await expect(drawer).toContainText(/\([\d,]+ bytes\)/);
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();
  await box.check();
  await page.getByRole('button', { name: 'Review', exact: true }).click();
  const review = page.getByRole('dialog', { name: 'Review before anything goes' });
  await expect(review).toContainText('/Fusha/deep/er/film.mkv');
  await expect(review).toContainText('to the Trash, freed when the hold ends');
  await review.getByRole('button', { name: 'Clean up' }).click();
  const restore = page.getByRole('button', { name: 'Restore film.mkv' });
  await expect(restore).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText(/7[12] hours left/)).toBeVisible();
  await restore.click();
  const ask = page.getByRole('dialog', { name: 'Put it back?' });
  await expect(ask).toContainText('/Fusha/deep/er/film.mkv');
  await ask.getByRole('button', { name: 'Restore', exact: true }).click();
  await expect(page.getByText('Nothing is held.')).toBeVisible({ timeout: 15_000 });
  await expect(page.locator('main')).toContainText('film.mkv put back');
  await expect(page.locator('main')).not.toContainText('fusha.');
});

test('fusha: the held list follows a cleanup that already runs', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  let asked = 0;
  await page.route('**/api/v1/fusha/ops', (r) => {
    const done = ++asked > 2;
    return r.fulfill({ json: {
      held: done ? [{ id: 1, title: 'late.iso', path: '/home/x/late.iso', bytes: 5, until: new Date(Date.now() + 3_600_000).toISOString() }] : [],
      past: [{ id: 1, at: new Date().toISOString(), status: done ? 'done' : 'running', freed: 0, steps: [] }],
    } });
  });
  await page.goto(`${origin}/#/fusha?q=held`);
  await expect(page.getByRole('button', { name: 'Restore late.iso' })).toBeVisible();
  await page.waitForTimeout(1500);
  expect(asked).toBe(3); // and then it rests
});

test('fusha: a project is cleaned and rebuilt', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  await page.goto(`${origin}/#/fusha?q=projects`);
  const row = page.getByRole('row', { name: /renderer/ });
  await expect(row).toContainText('rust');

  // A pinned project is not offered.
  const pin = row.getByRole('button', { name: 'Always keep renderer' });
  await pin.click();
  await expect(pin).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByRole('checkbox', { name: /renderer: target/ })).toHaveCount(0);
  await pin.click();
  await expect(page.getByRole('checkbox', { name: /renderer: target/ })).toBeChecked();

  await page.getByRole('button', { name: 'Review', exact: true }).click();
  const review = page.getByRole('dialog', { name: 'Review before anything goes' });
  await expect(review).toContainText('/Fusha/renderer/target');
  await expect(review).not.toContainText('film.mkv');
  await review.getByRole('button', { name: 'Clean up' }).click();
  await expect(page.getByRole('button', { name: 'Restore renderer: target' })).toBeVisible({ timeout: 15_000 });

  await page.goto(`${origin}/#/fusha?q=projects`);
  await row.getByRole('button', { name: 'Rebuild renderer' }).click();
  const ask = page.getByRole('dialog', { name: 'Run this command?' });
  await expect(ask).toContainText('cargo build');
  await expect(ask).toContainText('/Fusha/renderer');
  await ask.getByRole('button', { name: 'Rebuild', exact: true }).click();
  await expect(row).toContainText('Rebuilt.', { timeout: 15_000 });
});

test('fusha: a named volume goes only by itself, its name typed', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  await page.goto(`${origin}/#/fusha?q=system`);
  const row = page.getByRole('listitem').filter({ hasText: 'orphan' }).last();
  await expect(row).toContainText('It may be all there is of a database.');
  await expect(row.getByRole('checkbox')).toHaveCount(0);
  // What Docker would build again is chosen; what holds data never is.
  await expect(page.getByRole('checkbox', { name: /Docker build cache/ })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: /0123456789ab/ })).not.toBeChecked();
  const log = page.getByRole('listitem').filter({ hasText: 'Log of a container' }).last();
  await expect(log.getByRole('checkbox')).toBeDisabled();
  await log.getByRole('button', { name: 'Open the container' }).click();
  await expect(page.locator('dialog.drawer')).toContainText('web');
  await page.keyboard.press('Escape');

  await row.getByRole('button', { name: 'Delete orphan' }).click();
  const review = page.getByRole('dialog', { name: 'Review before anything goes' });
  await expect(review).toContainText('orphan');
  await expect(review).not.toContainText('build cache');
  const go = review.getByRole('button', { name: 'Clean up' });
  await expect(go).toBeDisabled();
  await review.getByRole('textbox').fill('delete');
  await expect(go).toBeDisabled();
  await review.getByRole('textbox').fill('orphan');
  await go.click();
  await expect(page.getByText('orphan').first()).toBeVisible();
  await page.goto(`${origin}/#/fusha?q=system`);
  await expect(page.getByRole('button', { name: 'Delete orphan' })).toHaveCount(0, { timeout: 15_000 });
});

test('fusha: from Home to a finished cleanup', async ({ page }) => {
  // A second project at rest. The disk here is not full, so the summary says
  // it is; all the rest is real.
  const home = '/home/tester';
  const { uid, gid } = statSync(home);
  const old = Date.now() / 1000 - 40 * 86400;
  for (const d of ['', '/target', '/src']) mkdirSync(`${home}/Fusha/idle${d}`, { recursive: true });
  writeFileSync(`${home}/Fusha/idle/Cargo.toml`, '[package]\nname = "idle"\n');
  writeFileSync(`${home}/Fusha/idle/target/lib`, Buffer.alloc(30_000_000, 1));
  for (const f of ['', '/target', '/src', '/Cargo.toml', '/target/lib']) chownSync(`${home}/Fusha/idle${f}`, uid, gid);
  utimesSync(`${home}/Fusha/idle/Cargo.toml`, old, old);

  let full = false;
  await page.route('**/api/v1/fusha/summary', async (r) => {
    const answer = await r.fetch();
    const sum = (await answer.json()) as { mounts: object[] };
    if (full) sum.mounts = [{ path: '/', size: 100e9, used: 96e9, free: 4e9, low: false, reclaim: { rebuild: 14e9 } }];
    await r.fulfill({ response: answer, json: sum });
  });
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    localStorage.setItem('hearth.lang', 'en');
  }, process.env.HEARTH_KEY ?? '');
  await page.goto(`${origin}/#/fusha`);
  await page.getByRole('button', { name: /^Scan$/ }).click();
  await expect(page.getByRole('checkbox', { name: /idle: target/ })).toBeChecked({ timeout: 30_000 });

  // The findings come after the summary; the review waits for them.
  await page.route('**/api/v1/fusha/findings', async (r) => {
    await new Promise((done) => setTimeout(done, 500));
    await r.continue();
  });
  full = true;
  await page.goto(`${origin}/#/`);
  await page.reload();
  const row = page.getByRole('listitem').filter({ hasText: '/ is almost full: 14 GB on it comes back if cleaned' });
  await row.getByRole('link', { name: 'Open Disk space' }).click();
  const review = page.getByRole('dialog', { name: 'Review before anything goes' });
  await expect(review).toContainText('/Fusha/idle/target');
  await page.keyboard.press('Escape');
  await expect(review).toHaveCount(0);

  // Ctrl+K leads to the same review.
  await page.keyboard.press('Control+k');
  await page.getByRole('combobox').fill('free up');
  await page.keyboard.press('Enter');
  await expect(review).toContainText('/Fusha/idle/target');
  await review.getByRole('button', { name: 'Clean up' }).click();
  await expect(page.getByRole('button', { name: 'Restore idle: target' })).toBeVisible({ timeout: 30_000 });

  await page.goto(`${origin}/#/disks`);
  // One rail item, two tabs: the item stays current on both.
  const pair = page.getByRole('navigation', { name: 'Disks', exact: true });
  const rail = page.locator('nav a[aria-current="page"][href="#/disks"]');
  await expect(pair.locator('[aria-current="true"]')).toHaveText('Disks');
  await pair.getByRole('link', { name: 'Disk space' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Disk space' })).toBeVisible();
  await expect(rail).toBeVisible();
  await pair.getByRole('link', { name: 'Disks' }).click();
  await expect(rail).toBeVisible();
  await expect(page.locator('main')).toBeVisible();
  await page.unrouteAll({ behavior: 'ignoreErrors' }); // an answer may be on its way
});

// Every tab with what the tests above left on it: axe, and the Arabic page
// neither scrolls sideways nor keeps an English word of its own.
for (const [theme, lang] of [['dark', 'en'], ['light', 'en'], ['dark', 'ar'], ['light', 'ar']] as const)
  test(`fusha: axe on every tab, ${theme}, ${lang}`, async ({ page }) => {
    test.setTimeout(120_000);
    await page.addInitScript(
      ([key, th, l]) => {
        localStorage.setItem('hearth.session', key);
        localStorage.setItem('hearth.theme', th);
        localStorage.setItem('hearth.lang', l);
      },
      [process.env.HEARTH_KEY ?? '', theme, lang] as const,
    );
    // The disk here is not full; the page is told so on one tab.
    await page.route('**/api/v1/fusha/summary', async (r) => {
      const answer = await r.fetch();
      const sum = (await answer.json()) as { mounts: { low: boolean }[] };
      if (page.url().endsWith('q=overview')) for (const m of sum.mounts) m.low = true;
      await r.fulfill({ response: answer, json: sum });
    });
    const found: string[] = [];
    for (const tab of ['overview', 'map', 'projects', 'caches', 'files', 'system', 'ghost', 'growth', 'held', 'settings']) {
      await page.goto(`${origin}/#/fusha?q=${tab}`);
      await page.reload();
      await expect(page.locator('html')).toHaveAttribute('dir', lang === 'ar' ? 'rtl' : 'ltr');
      await expect(page.locator('main nav a[aria-current="page"]')).toHaveAttribute('href', `#/fusha?q=${tab}`);
      await page.waitForTimeout(600);
      for (const v of await violations(page)) found.push(`${tab}: ${v}`);
      const sideways = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      if (sideways > 0) found.push(`${tab}: scrolls sideways`);
      if (lang === 'ar' && !/[\u0600-\u06FF]/.test(await page.locator('main h1').innerText())) found.push(`${tab}: not in Arabic`);
    }
    // What is known of the large file, then the review over it.
    await page.goto(`${origin}/#/fusha?q=files`);
    await page.getByRole('button', { name: /film\.mkv/ }).first().click();
    await expect(page.locator('dialog.drawer')).toContainText('/deep/er/film.mkv');
    for (const v of await violations(page)) found.push(`details: ${v}`);
    await page.keyboard.press('Escape');
    await page.getByRole('checkbox', { name: /film\.mkv/ }).check();
    await page.keyboard.press('r');
    await expect(page.getByRole('dialog')).toContainText('film.mkv');
    for (const v of await violations(page)) found.push(`review: ${v}`);
    await page.unrouteAll({ behavior: 'ignoreErrors' });
    expect(found).toEqual([]);
  });
