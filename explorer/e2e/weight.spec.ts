import { gzipSync } from 'node:zlib';
import { expect, test } from './page.ts';

/** In bytes, once compressed. */
const LIMIT = 100_000;

test('a first visit is light', async ({ page, browserName }) => {
  test.skip(browserName !== 'chromium', 'the weight is the same in every browser');

  const received: { address: string; weight: Promise<number> }[] = [];
  page.on('response', (response) => {
    const weight = response.body().then((body) => gzipSync(body).length);
    received.push({ address: new URL(response.url()).pathname, weight });
  });
  await page.goto('/', { waitUntil: 'networkidle' });
  await page.evaluate(() => document.fonts.ready);

  let total = 0;
  for (const { address, weight } of received) {
    console.log(`${String(await weight).padStart(7)}  ${address}`);
    total += await weight;
  }
  console.log(`${String(total).padStart(7)}  in all, for ${LIMIT} at most`);

  expect(received.length).toBeGreaterThan(5);
  expect(total).toBeLessThan(LIMIT);
});
