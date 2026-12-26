import { expect, expectNoOverflow, test } from './page.ts';

/** Every address of the site, with the title it shows. */
const addresses: [address: string, title: string][] = [
  ['/', 'The network is running normally'],
  ['/nowhere', 'Nothing at this address'],
];

const widths = [360, 768, 1024, 1440, 1920];

for (const [address, title] of addresses) {
  for (const width of widths) {
    test(`${address} at ${width} pixels`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(address);

      await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
      await expect(page.getByText('Sample network')).toBeVisible();
      await expectNoOverflow(page);
    });
  }
}
