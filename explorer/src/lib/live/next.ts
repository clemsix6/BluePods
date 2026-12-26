import { ChainError } from '../chain/errors.ts';
import type { News } from '../chain/types.ts';
import { sleep } from './sleep.ts';

/**
 * The next news of a feed, `null` once the signal says that nobody listens. A feed that says nothing for
 * `silence` milliseconds, or that ends, is lost.
 */
export async function nextOf(feed: AsyncIterator<News>, silence: number, signal: AbortSignal): Promise<News | null> {
  const answered = new AbortController();
  const waited = sleep(silence, AbortSignal.any([signal, answered.signal])).then(() => null);

  try {
    const next = await Promise.race([feed.next(), waited]);
    if (signal.aborted) return null;
    if (next === null || next.done) throw new ChainError('unreachable');

    return next.value;
  } finally {
    answered.abort();
  }
}
