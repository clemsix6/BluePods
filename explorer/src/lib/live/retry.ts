import { sleep } from './sleep.ts';

/** The waits before each new attempt, in milliseconds. The last one repeats. */
const WAITS = [1_000, 2_000, 4_000, 8_000];

/** The patience of what tries again by itself: longer after each failure, and cut short on request. */
export class Retry {
  #failures = 0;
  /** Ends the wait in progress. */
  #hurry: AbortController | null = null;

  succeeded(): void {
    this.#failures = 0;
  }

  /** Waits before the next attempt. */
  async wait(signal: AbortSignal): Promise<void> {
    const hurry = new AbortController();
    const delay = WAITS[Math.min(this.#failures, WAITS.length - 1)];
    this.#failures++;
    this.#hurry = hurry;

    await sleep(delay, AbortSignal.any([signal, hurry.signal]));
  }

  /** Stops waiting. */
  now(): void {
    this.#hurry?.abort();
  }
}
