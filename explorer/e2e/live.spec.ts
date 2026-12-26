import { expect, finalRound, test } from './page.ts';

test('the round moves on', async ({ page }) => {
  await page.goto('/');
  const before = await finalRound(page);
  await expect.poll(() => finalRound(page)).toBeGreaterThan(before);
});

test('it stops under the pointer, and jumps ahead when the pointer leaves', async ({ page }) => {
  await page.goto('/');
  await page.getByText('Time to final').hover();
  const held = await finalRound(page);
  await page.waitForTimeout(2_500);
  expect(await finalRound(page)).toBe(held);

  await page.mouse.move(5, 5);
  // Two rounds a second at the very least, and the next step of the screen is a second away.
  expect(await finalRound(page)).toBeGreaterThan(held + 5);
});

test('a page that opens under the pointer shows what it follows', async ({ page }) => {
  await page.goto('/');
  await page.getByText('Time to final').hover();
  await page.reload();
  expect(await finalRound(page)).toBeGreaterThan(0);

  await page.mouse.move(5, 5);
  const before = await finalRound(page);
  await expect.poll(() => finalRound(page)).toBeGreaterThan(before);
});

test('news that comes once the pointer is there still shows', async ({ page }) => {
  // The page believes it is hidden, so it waits before it asks for anything, as it would for a slow network.
  await page.addInitScript(() => {
    let hidden = true;
    Object.defineProperty(document, 'hidden', { get: () => hidden });
    document.addEventListener('appear', () => {
      hidden = false;
      document.dispatchEvent(new Event('visibilitychange'));
    });
  });
  await page.goto('/', { waitUntil: 'networkidle' });
  const card = page.getByText('Time to final');
  await card.hover();
  await expect(page.getByRole('main').getByRole('link', { name: /^[\d,]+$/ })).toHaveCount(0);

  await page.evaluate(() => document.dispatchEvent(new Event('appear')));
  const held = await finalRound(page);
  await page.waitForTimeout(1_500);
  expect(await finalRound(page)).toBe(held);
});

test('a page opened by a click on what was held moves', async ({ page }) => {
  await page.goto('/');
  await page.getByText('Nodes', { exact: true }).last().hover();
  await page.getByRole('main').getByRole('link', { name: 'See all' }).last().click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Nothing at this address');
  await page.getByRole('link', { name: 'Go to the overview' }).click();

  await page.mouse.move(5, 5);
  const before = await finalRound(page);
  await expect.poll(() => finalRound(page)).toBeGreaterThan(before);
});

test('with reduced motion it still moves on, and nothing is animated', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const before = await finalRound(page);
  await expect.poll(() => finalRound(page)).toBeGreaterThan(before);

  expect(await page.evaluate(() => document.getAnimations().length)).toBe(0);
});
