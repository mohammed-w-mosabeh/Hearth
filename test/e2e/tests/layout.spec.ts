// The shell end to end (ROADMAP F.3): only <main> and the boxes inside it
// scroll. Something absolute that escapes them makes the document taller than
// the window, and scrolling then moves the whole app off the screen.
import { expect, test } from '@playwright/test';

const base = process.env.HEARTH_URL ?? '';
const origin = new URL(base).origin;

for (const lang of ['en', 'ar'])
  test(`the document never scrolls, ${lang === 'ar' ? 'right to left' : 'left to right'}`, async ({ page }) => {
    test.setTimeout(120_000);
    // A short window, so Settings and the long tables reach below it.
    await page.setViewportSize({ width: 1366, height: 400 });
    await page.addInitScript(
      ([key, l]) => {
        localStorage.setItem('hearth.session', key);
        localStorage.setItem('hearth.lang', l);
      },
      [process.env.HEARTH_KEY ?? '', lang],
    );
    const found: string[] = [];
    for (const route of ['settings', 'services', 'docker', 'apps', 'journal']) {
      await page.goto(`${origin}/#/${route}`);
      await page.reload();
      await expect(page.locator('main h1').first()).toBeVisible();
      await page.waitForTimeout(800);
      const extra = await page.evaluate(() => document.documentElement.scrollHeight - document.documentElement.clientHeight);
      if (extra > 0) found.push(`#/${route}: the document is ${extra}px taller than the window`);
    }
    expect(found).toEqual([]);
  });
