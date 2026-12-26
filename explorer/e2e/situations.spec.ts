import { expect, test } from './page.ts';

const CUT = 'Live updates stopped. Trying again.';
const LATE = 'The network was stopped and is catching up. Dates are late meanwhile, and nothing is lost.';

const title = 'The network is running normally';

test('a network that cannot be reached', async ({ page }) => {
  await page.goto('/?sample=unreachable');
  const button = page.getByRole('button', { name: 'Try now' });

  await expect(page.getByText('The network cannot be reached')).toBeVisible();
  await button.click();
  await expect(button).toBeVisible();

  await page.getByRole('link', { name: 'BluePods' }).click();
  await expect(page).toHaveURL('/');
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
});

test('a feed that is cut, then resumes', async ({ page }) => {
  await page.goto('/?sample=cut');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);

  const warning = page.getByRole('status');
  await expect(warning).toHaveText(CUT, { timeout: 8_000 });
  await expect(page.getByRole('main')).toContainText('52');
  await expect(warning).toBeEmpty({ timeout: 20_000 });
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
});

test('a network that catches up', async ({ page }) => {
  await page.goto('/?sample=late');

  await expect(page.getByRole('status')).toHaveText(LATE);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('The network is catching up');
});

test('a node that just started', async ({ page }) => {
  await page.goto('/?sample=new');

  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
  await expect(page.getByRole('main')).toContainText('active, 2 silent');
  await expect(page.getByRole('status')).toBeEmpty();
});

test('an address that does not exist, and the way back', async ({ page }) => {
  await page.goto('/nowhere/at-all');

  await expect(page).toHaveTitle('Nothing at this address · BluePods explorer');
  await expect(page.getByText('/nowhere/at-all leads to nothing.')).toBeVisible();
  await page.getByRole('link', { name: 'Go to the overview' }).click();

  await expect(page).toHaveURL('/');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
});
