// 24-bit colours in the terminal (ROADMAP F.2). xterm.js writes them as style
// attributes, which the CSP refuses (SECURITY S4), so the UI sets them through
// CSSOM. A real shell prints them here, under the CSP hearthd really sends.
import { expect, test, type Page } from '@playwright/test';

const base = process.env.HEARTH_URL ?? '';
const origin = new URL(base).origin;

// Split in the command, so that only what the shell prints has the word whole.
const print = (word: string): string => `printf '\\033[38;2;255;128;1;48;2;1;64;128m${word.slice(0, 3)}''${word.slice(3)}\\033[0m\\n'`;

async function shows(page: Page, word: string): Promise<void> {
  const rows = page.locator('[role=tabpanel]:not([hidden]) .xterm-rows');
  await expect(rows).toBeVisible();
  await expect(rows).toContainText(/\S/, { timeout: 15_000 }); // the prompt
  await page.locator('[role=tabpanel]:not([hidden]) .xterm-helper-textarea').focus();
  await page.keyboard.type(print(word));
  await page.keyboard.press('Enter');
  const span = rows.locator('span', { hasText: word }).last();
  await expect(span).toBeVisible();
  await expect(span).toHaveCSS('color', 'rgb(255, 128, 1)');
  await expect(span).toHaveCSS('background-color', 'rgb(1, 64, 128)');
}

test('terminal: 24-bit colours show under the CSP, also after another tab closes', async ({ page }) => {
  await page.addInitScript((key) => {
    localStorage.setItem('hearth.session', key);
    const w = window as unknown as { __csp: string[] };
    w.__csp = [];
    document.addEventListener('securitypolicyviolation', (e) => w.__csp.push(`${e.violatedDirective} ${e.sourceFile}`));
  }, process.env.HEARTH_KEY ?? '');
  await page.goto(`${origin}/#/terminal`);
  await shows(page, 'ORANGE');

  await page.keyboard.press('Control+Shift+T');
  await expect(page.getByRole('tab')).toHaveCount(2);
  await shows(page, 'SECOND');

  // The first tab goes; the second one keeps its colours.
  await page.getByRole('tab').first().focus();
  await page.keyboard.press('Delete');
  await expect(page.getByRole('tab')).toHaveCount(1);
  await shows(page, 'THIRDS');

  expect(await page.evaluate(() => (window as unknown as { __csp: string[] }).__csp)).toEqual([]);
});
