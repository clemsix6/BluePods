import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { News, Round, Tx, Vertex } from '../chain/types.ts';
import { SampleNetwork } from '../sample/network.ts';
import type { Situation } from '../sample/situation.ts';
import { merge, mergeTransactions, oldestOf } from './merge.ts';

type Snapshot = Extract<News, { kind: 'snapshot' }>;
type Update = Extract<News, { kind: 'update' }>;

beforeEach(() => {
  vi.useFakeTimers({ now: Date.parse('2026-12-26T12:00:00Z') });
});
afterEach(() => {
  vi.useRealTimers();
});

const vertex = (round: bigint, producer: string, signedShare = 0.5): Vertex => ({
  round,
  producer,
  signedShare,
  transactions: 1,
  receivedAt: new Date(Number(round)),
});

const round = (number: bigint, details: Partial<Round> = {}): Round => ({
  number,
  vertices: [],
  signedShare: 0,
  skipped: false,
  finalWith: null,
  decidedAt: null,
  timeToFinal: null,
  applied: null,
  refused: null,
  ...details,
});

const update = (details: Partial<Update>): Update => ({
  kind: 'update',
  round: 0n,
  vertices: [],
  rounds: [],
  transactions: [],
  omitted: 0,
  outcomes: [],
  validators: [],
  ...details,
});

const snapshot = (rounds: Round[]) => ({ kind: 'snapshot', rounds, transactions: [] }) as unknown as Snapshot;
const known = (...rounds: Round[]) => new Map(rounds.map((one) => [one.number, one]));

test('a snapshot replaces every round', () => {
  const rounds = known(round(1n), round(2n));
  merge(rounds, snapshot([round(9n)]));

  expect([...rounds.keys()]).toEqual([9n]);
});

test('a vertex opens a round, and joins it once', () => {
  const rounds = known(round(1n));
  merge(rounds, update({ vertices: [vertex(2n, 'a', 0.1), vertex(2n, 'b', 0.3), vertex(2n, 'a', 0.1)] }));

  expect(rounds.get(2n)!.vertices.map((one) => one.producer)).toEqual(['a', 'b']);
  expect(rounds.get(2n)!.signedShare).toBe(0.3);
});

test('a late vertex adds a signer to a final round', () => {
  const final = round(5n, { finalWith: 6n, applied: 4, refused: 0, vertices: [vertex(5n, 'a')], signedShare: 0.5 });
  const rounds = known(final);
  merge(rounds, update({ vertices: [vertex(5n, 'z', 0.9)] }));

  expect(rounds.get(5n)).toMatchObject({ finalWith: 6n, applied: 4, signedShare: 0.9 });
  expect(rounds.get(5n)!.vertices).toHaveLength(2);
  expect(final.vertices).toHaveLength(1);
});

test('nothing brings back a round that was dropped', () => {
  const rounds = known(round(5n), round(6n));
  merge(rounds, update({ vertices: [vertex(4n, 'z')], rounds: [round(3n, { finalWith: 4n })] }));

  expect([...rounds.keys()]).toEqual([5n, 6n]);
});

test('a final round that comes again replaces the former one', () => {
  const rounds = known(round(5n, { finalWith: 6n, applied: 4 }));
  merge(rounds, update({ rounds: [round(5n, { finalWith: 6n, applied: 5 })] }));

  expect(rounds.get(5n)!.applied).toBe(5);
});

test('an outcome learned later replaces the one that was shown', () => {
  const tx = { hash: 'a', outcome: { kind: 'unknown', reason: 'asking' } } as Tx;
  const outcomes: Update['outcomes'] = [{ hash: 'a', outcome: { kind: 'succeeded' } }];

  expect(mergeTransactions([tx], update({ outcomes }))[0].outcome).toEqual({ kind: 'succeeded' });
});

test('a hundred transactions are kept, the newest', () => {
  const txs = (from: number, count: number) =>
    Array.from({ length: count }, (_, index) => ({ hash: String(from - index) }) as Tx);
  const merged = mergeTransactions(txs(100, 95), update({ transactions: txs(110, 10) }));

  expect(merged).toHaveLength(100);
  expect(merged[0].hash).toBe('110');
  expect(merged.at(-1)!.hash).toBe('11');
});

const situations: (Situation | undefined)[] = ['idle', undefined, 'busy'];

test.each(situations)('a snapshot and thirty seconds of updates give the snapshot of the end (%s)', async (situation) => {
  const network = new SampleNetwork({ situation });
  const feed = network.live();
  const first = (await feed.next()).value as Snapshot;
  const rounds = new Map<bigint, Round>();
  merge(rounds, first);
  let transactions = mergeTransactions([], first);
  let made = 0;

  for (const end = Date.now() + 30_000; Date.now() < end; ) {
    const update = await nextUpdate(feed);
    merge(rounds, update);
    transactions = mergeTransactions(transactions, update);
    made += update.transactions.length + update.omitted;
  }

  const last = (await network.live().next()).value as Snapshot;
  for (const expected of last.rounds) expect(rounds.get(expected.number)).toEqual(expected);
  expect(oldestOf(rounds)).toBe(first.rounds.at(-1)!.number);
  expect(transactions.slice(0, 20)).toEqual(last.transactions);
  expect(made).toBe(await madeSince(network, first));
}, 30_000);

/** A quiet network can let a few steps pass before it speaks. */
async function nextUpdate(feed: AsyncIterator<News>): Promise<Update> {
  let news: News | null = null;
  void feed.next().then(({ value }) => (news = value));
  while (news === null) await vi.advanceTimersByTimeAsync(100);

  expect((news as News).kind).toBe('update');
  return news;
}

/** How many transactions the network decided since a snapshot. */
async function madeSince(network: SampleNetwork, first: Snapshot): Promise<number> {
  const newest = first.transactions[0].hash;
  let count = 0;
  let before: string | undefined;

  while (true) {
    const { value } = await network.transactions({ before });
    const found = value.items.findIndex((tx) => tx.hash === newest);
    if (found >= 0) return count + found;
    count += value.items.length;
    before = String(value.next);
  }
}
