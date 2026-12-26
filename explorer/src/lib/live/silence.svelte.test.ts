// @vitest-environment jsdom
import { expect, test, vi } from 'vitest';
import type { News, Round, Vertex } from '../chain/types.ts';
import { SampleNetwork } from '../sample/network.ts';
import type { Live } from './live.svelte.ts';
import { follow, nothing, open, pass, start, through, useFakePage } from './testing.svelte.ts';

const HOUR = 60 * 60_000;

useFakePage();

/** The latest arrival among the rounds on the screen. */
function lastArrival(live: Live): number {
  const vertices = live.shown!.rounds.flatMap((round) => round.vertices);

  return Math.max(...vertices.map((vertex) => vertex.receivedAt?.getTime() ?? 0));
}

const empty = (live: Live) => live.seconds.filter((one) => one.state === 'final' && one.rounds === 0);

/** A page whose connection dies when it is told to. */
async function mortal() {
  const network = new SampleNetwork();
  let dead = false;
  through(network, (news) => (dead ? nothing : news));

  return { network, ...(await follow(network)), die: () => (dead = true) };
}

/** Changes every arrival that a network tells, once `when` says so. */
function redate(network: SampleNetwork, when: () => boolean, date: (at: Date) => Date | null): void {
  const vertices = (all: Vertex[]) => all.map((one) => ({ ...one, receivedAt: date(one.receivedAt!) }));
  const rounds = (all: Round[]) => all.map((one) => ({ ...one, vertices: vertices(one.vertices) }));
  const ask = network.rounds.bind(network);
  network.rounds = async (before) => {
    const answer = await ask(before);
    return when() ? { ...answer, value: { ...answer.value, items: rounds(answer.value.items) } } : answer;
  };
  through(network, (news): News => {
    if (!when()) return news;
    if (news.kind === 'snapshot') return { ...news, rounds: rounds(news.rounds) };
    return { ...news, rounds: rounds(news.rounds), vertices: vertices(news.vertices) };
  });
}

test('a node that starts again with nothing fills the seconds from the first arrival on', async () => {
  const network = new SampleNetwork();
  const asked = vi.spyOn(network, 'rounds');
  through(network, (news) => (news.kind === 'snapshot' ? { ...news, rounds: [], transactions: [] } : news));
  const { live } = await follow(network);
  await pass(5_000);
  expect(live.seconds[0].state).toBe('unknown');
  expect(live.seconds.at(-3)!.rounds).toBeGreaterThan(0);

  await pass(12_000);
  for (const second of live.seconds) expect([second.state, second.rounds > 0]).not.toEqual(['unknown', false]);
  expect(asked).not.toHaveBeenCalled();
});

test('a node that cannot date its oldest round fills them as well, and is not asked for older ones', async () => {
  const network = new SampleNetwork();
  const asked = vi.spyOn(network, 'rounds');
  redate(network, () => true, (at) => (at.getTime() < start ? null : at));
  const { live } = await follow(network);
  await pass(17_000);

  for (const second of live.seconds) expect([second.state, second.rounds > 0]).not.toEqual(['unknown', false]);
  expect(asked).not.toHaveBeenCalled();
});

test('nine seconds of silence do not pass for seconds without a round', async () => {
  const { live, die } = await mortal();
  await pass(5_000);
  die();
  await pass(125);
  const finals = () => live.seconds.filter((one) => one.state === 'final').map((one) => one.second);
  const before = finals();

  await pass(8_875, () => {
    expect(finals().filter((second) => !before.includes(second))).toEqual([]);
    expect(live.shown!.at - lastArrival(live)).toBeLessThanOrEqual(2_000);
  });
  expect(live.state).toBe('live');
  expect(live.shown!.at - lastArrival(live)).toBeGreaterThan(1_000);
});

test('a clock that stands still does not make the steps run', async () => {
  // Whatever the moment at which the clock stops, the one just before a step included.
  for (const late of [0, 60, 120, 180, 249]) {
    const network = new SampleNetwork();
    let dead = false;
    through(network, (news) => (dead ? nothing : news));
    redate(network, () => true, (at) => new Date(Math.floor(at.getTime() / 250) * 250 + late));
    const { live, stop } = await follow(network);
    await pass(3_000);
    dead = true;
    await pass(3_000);

    let steps = 0;
    let last = live.seconds;
    for (let passed = 0; passed < 2_000; passed++) {
      await vi.advanceTimersByTimeAsync(1);
      if (live.seconds !== last) steps++;
      last = live.seconds;
    }
    expect(steps).toBeLessThanOrEqual(8);
    stop();
  }
});

test.each([true, false])('a dead feed after an hour of sleep (stopwatch running: %s)', async (running) => {
  const { live, network, die } = await mortal();
  await pass(5_000);
  die();
  await pass(125);
  const { at } = live.shown!;
  const opened = vi.spyOn(network, 'live');

  const now = performance.now.bind(performance);
  if (running) vi.spyOn(performance, 'now').mockImplementation(() => now() + HOUR);
  vi.setSystemTime(Date.now() + HOUR);
  await pass(250);
  expect(live.state).toBe('cut');
  expect(opened).toHaveBeenCalledTimes(1);

  await pass(5_000);
  expect(live.state).toBe('cut');
  expect(live.shown!.at - at).toBeLessThanOrEqual(2_000);
  expect(empty(live)).toEqual([]);
});

test('a computer that wakes up with its network is live again at once', async () => {
  const { live } = await open();
  await pass(5_000);
  vi.setSystemTime(Date.now() + HOUR);
  await pass(750);

  expect(live.state).toBe('live');
  expect(Date.now() - live.shown!.at).toBeLessThan(1_500);
});

test('another node, whose clock is behind, shows no second empty before it fills', async () => {
  const network = new SampleNetwork();
  const connect = network.live.bind(network);
  let other = false;
  network.live = async function* () {
    let moved = false;
    for await (const news of connect()) {
      // The other node starts with a snapshot.
      if (other && !moved) yield (await connect().next()).value;
      else yield news;
      moved = other;
    }
  };
  redate(network, () => other, (at) => new Date(at.getTime() - 1_500));
  const { live } = await follow(network);
  await pass(5_000);
  other = true;

  await pass(1_000);
  await pass(20_000, () => {
    expect(empty(live)).toEqual([]);
    expect(live.seconds.at(-2)!.rounds).toBeGreaterThan(0);
  });
});

test('a network that stopped is cut once, until its next round', async () => {
  let stopped = false;
  let time = start;
  const { live, network } = await open({ now: () => (stopped ? time : (time = Date.now())) });
  await pass(5_000);
  stopped = true;
  const attempts: number[] = [];
  const connect = network.live.bind(network);
  network.live = () => (attempts.push(Date.now()), connect());

  await pass(9_000);
  expect(live.state).toBe('live');
  await pass(1_500);
  const { shown, seconds } = live;
  await pass(45_000, () => {
    expect(live.state).toBe('cut');
    expect(live.shown).toBe(shown);
    expect(live.seconds).toBe(seconds);
  });
  // Each attempt listens for ten seconds, then the next one waits longer.
  expect(attempts.length).toBeGreaterThanOrEqual(3);
  const waits = attempts.slice(1).map((at, index) => at - attempts[index]);
  expect(waits.slice(0, 2)).toEqual([12_000, 14_000]);

  // What is shown again while it is cut does not move either.
  live.hold();
  live.release();
  expect(Math.floor(live.shown!.at / 1_000)).toBe(Math.floor(shown!.at / 1_000));
  expect(live.seconds).toEqual(seconds);

  stopped = false;
  await pass(20_000);
  expect([live.state, live.error]).toEqual(['live', null]);
  expect(live.shown!.rounds[0].number).toBeGreaterThan(shown!.rounds[0].number);
});

test('a feed that repeats the same snapshot does not hide that the network stopped', async () => {
  const network = new SampleNetwork();
  const { value } = await network.live().next();
  network.live = async function* () {
    while (true) {
      yield value as News;
      await new Promise((resolve) => setTimeout(resolve, 3_000));
    }
  };
  const { live } = await follow(network);
  await pass(9_500);
  expect(live.state).toBe('live');
  await pass(1_000);
  expect(live.state).toBe('cut');
  await pass(20_000, () => expect(live.state).toBe('cut'));
});
