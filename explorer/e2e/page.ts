import { expect, type Page, test as base } from '@playwright/test';

/** Firefox also reports on the scripts that Playwright runs in the page, which are not ours. */
const FROM_PLAYWRIGHT = 'file: "debugger eval code"';

/** A test whose page must stay silent: an error or a warning in its console is a failure. */
export const test = base.extend<{ silence: void }>({
  silence: [
    async ({ page }, use) => {
      const said: string[] = [];
      page.on('pageerror', (error) => said.push(`error: ${error.message}`));
      page.on('console', (message) => {
        const ours = !message.text().includes(FROM_PLAYWRIGHT);
        if (ours && ['error', 'warning'].includes(message.type())) said.push(`${message.type()}: ${message.text()}`);
      });

      await use();
      expect(said, 'what the console says').toEqual([]);
    },
    { auto: true },
  ],
});

/** The last final round, as the overview writes it. */
export async function finalRound(page: Page): Promise<number> {
  const text = await page.getByRole('main').getByRole('link', { name: /^[\d,]+$/ }).innerText();

  return Number(text.replaceAll(',', ''));
}

/** Nothing is wider than the window. */
export async function expectNoOverflow(page: Page): Promise<void> {
  const { content, window } = await page.evaluate(() => ({
    content: document.documentElement.scrollWidth,
    window: document.documentElement.clientWidth,
  }));
  expect(content).toBe(window);
}

export { expect };
