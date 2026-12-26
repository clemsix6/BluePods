import { flushSync } from 'svelte';
import { afterEach, beforeEach, vi } from 'vitest';
import type { News } from '../chain/types.ts';
import { SampleNetwork, type SampleOptions } from '../sample/network.ts';
import { Live } from './live.svelte.ts';

// What the tests of the live state share: a page, a clock they drive, and a network they can disturb.

export const start = Date.parse('2026-12-26T12:00:00.300Z');

let hidden = false;
let stops: (() => void)[] = [];

/** Gives each test of a file a fake clock and a visible page, and stops all it started. */
export function useFakePage(): void {
  beforeEach(() => {
    vi.useFakeTimers({ now: start });
    hidden = false;
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
  });
  afterEach(() => {
    for (const stop of stops) stop();
    stops = [];
    vi.restoreAllMocks();
    vi.useRealTimers();
  });
}

/** A page open on a network. The first news is there. */
export async function follow(network: SampleNetwork): Promise<{ live: Live; stop: () => void }> {
  const live = new Live(network);
  const stop = live.start();
  stops.push(stop);
  await vi.advanceTimersByTimeAsync(0);

  return { live, stop };
}

/** A page open on the sample network. */
export async function open(options: SampleOptions = {}) {
  const network = new SampleNetwork(options);

  return { network, ...(await follow(network)) };
}

/** Lets time pass by small steps, with the effects of each. */
export async function pass(ms: number, each: () => void = () => {}): Promise<void> {
  for (let done = 0; done < ms; done += 125) {
    await vi.advanceTimersByTimeAsync(Math.min(125, ms - done));
    flushSync();
    each();
  }
}

/** Counts how many times something changes on the screen. */
export function counting(read: () => unknown): () => number {
  let count = -1;
  stops.push(
    $effect.root(() => {
      $effect(() => {
        read();
        count++;
      });
    }),
  );
  flushSync();

  return () => count;
}

export function setHidden(value: boolean): void {
  hidden = value;
  document.dispatchEvent(new Event('visibilitychange'));
}

/** Makes the feed of a network go through a function, which can change or stop the news. */
export function through(network: SampleNetwork, change: (news: News) => News | Promise<News>): void {
  const live = network.live.bind(network);
  network.live = async function* () {
    for await (const news of live()) yield await change(news);
  };
}

/** What a dead connection says, for ever. */
export const nothing = new Promise<never>(() => {});
