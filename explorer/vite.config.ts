import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

/** The addresses written ahead. Those that carry a parameter open through the fallback page. */
const addresses = ['/'] as const;

export default defineConfig({
  plugins: [
    sveltekit({
      adapter: adapter({ pages: 'dist', fallback: '200.html' }),
      // Every page then writes the same link the same way, those that open through the fallback included.
      paths: { relative: false },
      prerender: { crawl: false, entries: [...addresses] },
    }),
  ],
  // A font written into the style sheet would weigh on every visit, even when no letter of it is shown.
  build: { assetsInlineLimit: (file) => (file.endsWith('.woff2') ? false : undefined) },
  // Some tests live through minutes of a network, step by step. A busy machine needs time for that.
  test: { include: ['src/**/*.test.ts'], testTimeout: 20_000 },
  // Without this condition the tests load the server build of Svelte, where nothing reacts.
  resolve: process.env.VITEST ? { conditions: ['browser'] } : undefined,
});
