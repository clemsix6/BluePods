import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { News, Round, Tx, TxDetail } from '../chain/types.ts';
import { idOf } from './identity.ts';
import { SampleNetwork, type SampleOptions } from './network.ts';
import { situationOf } from './situation.ts';

const HOUR = 60 * 60_000;
const DAY = 24 * HOUR;
const start = Date.parse('2026-12-26T12:00:00Z');

beforeEach(() => {
  vi.useFakeTimers({ now: start });
});
afterEach(() => {
  vi.useRealTimers();
});

const network = (options: SampleOptions = {}) => new SampleNetwork(options);

/** The next news, once the time it takes has passed. */
async function next(feed: AsyncIterator<News>): Promise<News> {
  const pending = feed.next();
  pending.catch(() => {});
  await vi.advanceTimersByTimeAsync(100);

  return (await pending).value;
}

async function allTransactions(sample: SampleNetwork): Promise<Tx[]> {
  const items: Tx[] = [];
  let before: string | undefined;

  do {
    const { value } = await sample.transactions({ before });
    items.push(...value.items);
    before = value.next === null ? undefined : String(value.next);
  } while (before !== undefined);

  return items;
}

async function allRounds(sample: SampleNetwork): Promise<Round[]> {
  const items: Round[] = [];
  let before: bigint | undefined;

  do {
    const { value } = await sample.rounds(before);
    items.push(...value.items);
    before = value.next === null ? undefined : BigInt(value.next);
  } while (before !== undefined);

  return items;
}

test('the same seed and the same clock give the same network', async () => {
  const answers = async (seed: number) => {
    const sample = network({ seed });
    return [await sample.status(), await sample.validators(), await sample.rounds(), await sample.transactions({})];
  };

  expect(await answers(1)).toEqual(await answers(1));
  expect(await answers(2)).not.toEqual(await answers(1));
});

test('the rounds go back to the first one remembered, and stop', async () => {
  const sample = network();
  const { value: status } = await sample.status();
  const rounds = await allRounds(sample);

  expect(rounds[0].number).toBe(status.signing);
  expect(rounds.at(-1)!.number).toBe(status.since);
  expect(rounds).toHaveLength(Number(status.signing - status.since) + 1);
  rounds.forEach((round, index) => expect(round.number).toBe(status.signing - BigInt(index)));
});

test('the transactions of the rounds are the ones of the pages', async () => {
  const sample = network({ situation: 'new' });
  const pages = await allTransactions(sample);
  const byRound: Tx[] = [];

  for (const round of await allRounds(sample)) {
    const { value } = await sample.transactions({ round: round.number });
    expect(value.items).toHaveLength((round.applied ?? 0) + (round.refused ?? 0));
    byRound.push(...value.items);
  }

  expect(pages.length).toBeGreaterThan(3_000);
  expect(new Set(pages.map((tx) => tx.hash)).size).toBe(pages.length);
  expect(byRound).toEqual(pages);
});

test('the curve adds up to the rounds it covers', async () => {
  const sample = network({ situation: 'new' });
  const { value: status } = await sample.status();
  const final = (await allRounds(sample)).filter((round) => round.finalWith !== null);
  const covered = final.filter((round) => round.decidedAt! > status.curve[0].at);
  const sum = (values: (number | null)[]) => values.reduce<number>((total, value) => total + (value ?? 0), 0);

  expect(sum(status.curve.map((point) => point.rounds))).toBe(covered.length);
  expect(sum(status.curve.map((point) => point.applied))).toBe(sum(covered.map((round) => round.applied)));
  expect(sum(status.curve.map((point) => point.refused))).toBe(sum(covered.map((round) => round.refused)));
});

test('the curve covers fifteen minutes, and two for a node that just started', async () => {
  const { value: status } = await network().status();
  expect(status.curve).toHaveLength(30);
  expect(start - status.curve[0].at.getTime()).toBeGreaterThanOrEqual(14.5 * 60_000);

  const { value: young } = await network({ situation: 'new' }).status();
  expect(start - young.curve[0].at.getTime()).toBe(2 * 60_000);
});

test('a second look at the figures keeps the points that are over', async () => {
  const [sample, other] = [network(), network()];
  const { value: before } = await sample.status();
  vi.setSystemTime(start + 60_000);
  const { value: after } = await sample.status();

  expect(after.curve.slice(0, -3)).toEqual(before.curve.slice(2, -1));
  expect(after.curve).toEqual((await other.status()).value.curve);
});

test('an object changed in the feed has the same version on its own page', async () => {
  const sample = network();
  const latest = new Map<string, bigint | null>();

  for (const tx of (await allTransactions(sample)).toReversed()) {
    if (tx.object === null || tx.outcome.kind === 'refused') continue;
    const { value } = await sample.transaction(tx.hash);
    const detail = value as Extract<TxDetail, { state: 'decided' }>;
    if (detail.changed.length === 0) latest.delete(tx.object);
    else latest.set(tx.object, detail.changed[0].after);
  }

  expect(latest.size).toBeGreaterThan(600);
  for (const [id, version] of latest) expect((await sample.object(id)).value!.version).toBe(version);
}, 20_000);

test('an object that was created exists, until it is deleted', async () => {
  const sample = network();
  const seen: (string | null)[] = [];

  for (const tx of await allTransactions(sample)) {
    if (tx.action.kind !== 'call' || tx.action.function !== 'create_object') continue;
    const { value } = await sample.transaction(tx.hash);
    const [made] = (value as Extract<TxDetail, { state: 'decided' }>).created;
    if (made === undefined) continue;

    const object = (await sample.object(made.object)).value;
    if (object !== null) expect(object).toMatchObject({ version: 1n, copies: made.copies, createdAt: tx.at });
    seen.push(object === null ? null : object.id);
  }

  const deleted = seen.filter((id) => id === null).length;
  expect(deleted / seen.length).toBeGreaterThan(0.1);
  expect(deleted / seen.length).toBeLessThan(0.16);
}, 20_000);

test('a coin that was sent belongs to who received it', async () => {
  const sample = network();
  const { value } = await sample.transactions({});
  const transfer = value.items.find((tx) => tx.action.kind === 'call' && tx.action.function === 'split')!;
  const detail = (await sample.transaction(transfer.hash)).value as Extract<TxDetail, { state: 'decided' }>;
  const coin = (await sample.object(detail.created[0].object)).value!;

  expect(coin).toMatchObject({ kind: 'coin', copies: 0, version: 1n });
  expect(transfer.action).toMatchObject({ args: expect.stringContaining(coin.owner!) });
});

test('a transaction is on its way, then decided, then forgotten, then unknown', async () => {
  let time = start;
  const sample = network({ now: () => time });
  const { value } = await sample.transactions({});
  const { hash, at } = value.items[0];
  const state = async () => (await sample.transaction(hash)).value?.state ?? null;

  time = at.getTime() - 2_001;
  expect(await state()).toBeNull();
  time = at.getTime() - 1;
  expect(await state()).toBe('pending');
  time = at.getTime();
  expect(await state()).toBe('decided');
  time = at.getTime() + HOUR;
  expect(await state()).toBe('forgotten');
  time = at.getTime() + 6 * HOUR + 1;
  expect(await state()).toBeNull();
});

test('a forgotten transaction keeps the outcome that every node knows', async () => {
  let time = start;
  const sample = network({ now: () => time });
  const { items } = (await sample.transactions({})).value;
  time += HOUR;

  const { value } = await sample.outcomes(items.map((tx) => tx.hash));
  items.forEach((tx, index) => {
    const outcome = value[index]!;
    if (outcome.kind === 'unknown') expect(outcome.reason).toBe('forgotten');
    else expect(outcome).toEqual(tx.outcome);
    if (tx.outcome.kind === 'refused') expect(outcome).toEqual(tx.outcome);
  });
  expect(new Set(value.map((outcome) => outcome!.kind))).toEqual(new Set(['succeeded', 'refused', 'unknown']));
});

test('names are taken, near their end, or past it', async () => {
  let time = start;
  const sample = network({ now: () => time });
  const name = async (text: string) => (await sample.resolve(text)).value;

  expect(await name('nobody-took-this')).toBeNull();
  expect((await name('table7.poker'))!.owner).toBe((await name('poker'))!.owner);
  expect((await sample.object((await name('harbor'))!.object!)).value).not.toBeNull();

  const ended = await name('old-mill');
  expect(ended!.object).toBeNull();
  expect(ended!.endsAt!.getTime()).toBeLessThan(time);
  expect((await name('compass'))!.endsAt!.getTime() - time).toBeLessThan(7 * DAY);

  time += 26 * DAY;
  expect(await name('old-mill')).toBeNull();
});

test('a name stays taken until the epoch that follows its thirty days', async () => {
  let time = start;
  const sample = network({ now: () => time });
  const epoch = async () => (await sample.status()).value.epoch;
  const name = async () => (await sample.resolve('old-mill')).value;

  const over = (await name())!.endsAt!.getTime() + 30 * DAY;
  time = over;
  const last = await epoch();
  for (; (await epoch()) === last; time += 60_000) {
    expect((await name())?.endsAt).toEqual(new Date(over - 30 * DAY));
  }

  expect(time - over).toBeGreaterThan(5 * 60_000);
  expect(await name()).toBeNull();
});

test('the end of a name is judged in the time of the network', async () => {
  let time = start;
  const sample = network({ now: () => time, situation: 'late' });
  const { endsAt } = (await sample.resolve('compass')).value!;

  // The network is two hours behind.
  time = endsAt!.getTime() + HOUR;
  expect((await sample.resolve('compass')).value!.object).not.toBeNull();
  time = endsAt!.getTime() + 3 * HOUR;
  expect((await sample.resolve('compass')).value!.object).toBeNull();
});

test('an identifier is what it is, and nothing when nobody gave it', async () => {
  const sample = network();
  const { value: status } = await sample.status();
  const { value: tx } = await sample.transactions({});
  const { value: round } = await sample.round(status.decided);
  const { value: validators } = await sample.validators();
  const kinds = async (id: string) => {
    const { value } = await sample.identify(id);
    return Object.entries(value).filter(([, is]) => is).map(([kind]) => kind);
  };

  expect(await kinds(tx.items[0].hash)).toEqual(['transaction']);
  expect(await kinds(round!.vertices[0].hash!)).toEqual(['vertex']);
  expect(await kinds(validators.at(-1)!.key)).toEqual(['validator']);
  expect(await kinds(idOf('validator', 0))).toEqual(['validator', 'owner']);
  expect(await kinds(idOf('object', 0))).toEqual(['object']);
  expect(await kinds('ab'.repeat(32))).toEqual([]);
});

test('only two nodes are silent, one of them for a few minutes', async () => {
  const sample = network();
  const { value: status } = await sample.status();
  const { value: validators } = await sample.validators();
  const silent = validators.filter((node) => status.decided - (node.lastSigned ?? 0n) > 10n);

  expect(silent).toHaveLength(2);
  expect(silent.filter((node) => node.lastSigned === null)).toHaveLength(1);
  for (const node of validators) expect(node.signed).toBeLessThanOrEqual(node.decided);
  expect(validators[0].signed / validators[0].decided).toBeCloseTo(0.988, 2);
});

test('the feed starts with a snapshot, then says what follows', async () => {
  const feed = network().live();
  const snapshot = await next(feed);
  expect(snapshot).toMatchObject({ kind: 'snapshot' });

  let last = snapshot.round;
  for (let step = 0; step < 50; step++) {
    const news = await next(feed);
    expect(news.kind).toBe('update');
    expect(news.round).toBeGreaterThanOrEqual(last);
    last = news.round;
  }
  expect(last).toBeGreaterThan(snapshot.round);
});

test('an update describes twenty transactions at most, and counts the others', async () => {
  const sample = network({ situation: 'busy' });
  const feed = sample.live();
  const first = (await next(feed)) as Extract<News, { kind: 'snapshot' }>;
  const seen: string[] = [];
  let omitted = 0;

  for (let step = 0; step < 50; step++) {
    const news = (await next(feed)) as Extract<News, { kind: 'update' }>;
    expect(news.transactions.length).toBeLessThanOrEqual(20);
    seen.push(...news.transactions.map((tx) => tx.hash));
    omitted += news.omitted;
  }

  const known = new Set(first.transactions.map((tx) => tx.hash));
  const made = (await allTransactions(sample)).findIndex((tx) => known.has(tx.hash));
  expect(seen.length + omitted).toBe(made);
  expect(omitted).toBeGreaterThan(0);
}, 20_000);

test('after an hour without a reader, a snapshot comes and nothing is played back', async () => {
  const feed = network().live();
  await next(feed);
  await next(feed);
  vi.setSystemTime(Date.now() + HOUR);

  expect((await next(feed)).kind).toBe('snapshot');
  const after = (await next(feed)) as Extract<News, { kind: 'update' }>;
  expect(after.kind).toBe('update');
  expect(after.rounds.length).toBeLessThan(10);
});

test('nothing answers when the network cannot be reached', async () => {
  const sample = network({ situation: 'unreachable' });

  await expect(sample.status()).rejects.toMatchObject({ code: 'unreachable' });
  await expect(sample.live().next()).rejects.toMatchObject({ code: 'unreachable' });
});

test('everything stops for eight seconds, once', async () => {
  const sample = network({ situation: 'cut' });
  await sample.live().next();

  vi.setSystemTime(start + 3_999);
  await sample.status();
  vi.setSystemTime(start + 4_000);
  await expect(sample.status()).rejects.toMatchObject({ code: 'unreachable' });
  await expect(sample.live().next()).rejects.toMatchObject({ code: 'unreachable' });
  vi.setSystemTime(start + 12_000);
  await sample.live().next();
  vi.setSystemTime(start + HOUR);
  await sample.status();
});

test('a network without a transaction still makes rounds', async () => {
  const sample = network({ situation: 'empty' });
  const { value: status } = await sample.status();

  expect(await allTransactions(sample)).toEqual([]);
  expect(status.transactionsPerSecond).toBe(0);
  expect(status.roundsPerSecond).toBeGreaterThan(1.7);
  expect((await sample.round(status.decided)).value!.applied).toBe(0);
});

test('a network that catches up is two hours behind the clock of the node', async () => {
  const { value: status } = await network({ situation: 'late' }).status();

  expect(start - status.decidedAt!.getTime()).toBeGreaterThan(2 * HOUR - 1);
  expect(status.timeToFinal).toBeNull();
});

test('a round out of reach is nothing', async () => {
  const sample = network();
  const { value: status } = await sample.status();

  expect((await sample.round(status.signing + 1n)).value).toBeNull();
  expect((await sample.round(status.since - 1n)).value).toBeNull();
  expect((await sample.round(-1n)).value).toBeNull();
  await expect(sample.transactions({ before: 'abc' })).rejects.toMatchObject({ code: 'refused' });
});

test('a clock set before the birth of the network still shows one', async () => {
  const { value: status } = await network({ now: () => 0 }).status();
  expect(status.decided).toBeGreaterThan(0n);
  expect(status.since).toBe(0n);
});

test('the address chooses the situation', () => {
  expect(situationOf(new URL('https://explorer.example/rounds?sample=busy'))).toBe('busy');
  expect(situationOf(new URL('https://explorer.example/?sample=other'))).toBeUndefined();
  expect(situationOf(new URL('https://explorer.example/'))).toBeUndefined();
});
