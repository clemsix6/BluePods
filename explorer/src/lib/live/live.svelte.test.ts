// @vitest-environment jsdom
import { flushSync } from 'svelte';
import { expect, test, vi } from 'vitest';
import type { News } from '../chain/types.ts';
import { SampleNetwork } from '../sample/network.ts';
import { silent } from '../words/node.ts';
import { pause } from './pause.ts';
import { counting, follow, nothing, open, pass, setHidden, start, through, useFakePage } from './testing.svelte.ts';

const HOUR = 60 * 60_000;

useFakePage();

test.each([undefined, 'idle', 'busy'] as const)('the screen has its own pace (%s)', async (situation) => {
  const { live } = await open({ situation });
  const shown = counting(() => live.shown);
  const seconds = counting(() => live.seconds);
  await pass(10_000);

  expect(shown()).toBe(10);
  expect(seconds()).toBe(40);
});

test('all that moves on a second moves together', async () => {
  const { live } = await open();
  await pass(700);
  const before = live.seconds.at(-1)!.second;
  expect(Math.floor(live.shown!.at / 1_000)).toBe(before);
  await pass(1_000);

  expect(live.seconds.at(-1)!.second).toBe(before + 1);
  expect(Math.floor(live.shown!.at / 1_000)).toBe(before + 1);
  // It moves when the second starts, not somewhere in it.
  expect(live.shown!.at % 1_000).toBeLessThan(20);
});

test('after a minute, only the two silent nodes are silent', async () => {
  const { live, network } = await open();
  // Without the answers of the node, only the vertices tell who signs.
  network.validators = () => Promise.reject(new Error('no answer'));
  await pass(60_000);
  const { validators, status } = live.shown!;

  expect(validators.filter((node) => silent(node, status))).toHaveLength(2);
});

test('after a snapshot, the seconds that miss are asked, and none is shown empty', async () => {
  const { live } = await open({ situation: 'busy' });
  await pass(1_000);

  expect(live.seconds).toHaveLength(14);
  for (const second of live.seconds.slice(0, -1)) {
    expect(second.state).not.toBe('unknown');
    expect(second.rounds).toBeGreaterThan(10);
  }
});

test('seconds that nobody answered for are unknown, not empty', async () => {
  const network = new SampleNetwork({ situation: 'busy' });
  network.rounds = () => Promise.reject(new Error('no answer'));
  const { live } = await follow(network);
  await pass(1_000);

  expect(live.seconds[0].state).toBe('unknown');
  for (const second of live.seconds) if (second.rounds === 0) expect(second.state).toMatch(/unknown|now/);
});

test('held, nothing moves; released, the latest state shows at once', async () => {
  const { live } = await open();
  await pass(2_000);
  live.hold();
  const { shown, seconds } = live;
  await pass(5_000);
  expect(live.shown).toBe(shown);
  expect(live.seconds).toBe(seconds);

  live.release();
  expect(live.shown!.at - shown!.at).toBeGreaterThan(4_000);
  expect(live.seconds).not.toBe(seconds);
});

test('two parts hold the screen until both let go', async () => {
  const { live } = await open();
  live.hold();
  live.hold();
  live.release();
  const { shown } = live;
  await pass(3_000);
  expect(live.shown).toBe(shown);

  live.release();
  expect(live.shown).not.toBe(shown);
});

test('what is held before anything was shown shows once, then rests', async () => {
  const network = new SampleNetwork();
  let come = () => {};
  through(network, (news) => new Promise((resolve) => (come = () => resolve(news))));
  const { live } = await follow(network);
  // Firefox says that the pointer is there as soon as the page is, without waiting for it to move.
  live.hold();
  expect(live.shown).toBeNull();

  come();
  await pass(125);
  expect(live.shown).not.toBeNull();
  const { shown, seconds } = live;
  come();
  await pass(3_000, come);
  expect(live.shown).toBe(shown);
  expect(live.seconds).toBe(seconds);

  live.release();
  expect(live.shown!.at - shown!.at).toBeGreaterThan(2_000);
});

test('a held element that is removed from the page lets it move again', async () => {
  const { live } = await open();
  const element = document.createElement('div');
  const detach = pause(live)(element) as () => void;
  element.dispatchEvent(Object.assign(new Event('pointerenter'), { pointerType: 'mouse' }));
  const { shown } = live;
  await pass(2_000);
  expect(live.shown).toBe(shown);

  detach();
  await pass(1_000);
  expect(live.shown).not.toBe(shown);
});

test('a hidden page asks nothing, and shows the latest state in one move when it comes back', async () => {
  const { live, network } = await open();
  let asked = 0;
  through(network, (news) => (asked++, news));
  for (const method of ['status', 'validators', 'rounds'] as const) {
    const ask = network[method].bind(network) as (before?: bigint) => never;
    network[method] = (before?: bigint) => (asked++, ask(before));
  }
  await pass(1_000);

  setHidden(true);
  await pass(200);
  asked = 0;
  const moves = counting(() => live.shown);
  await vi.advanceTimersByTimeAsync(HOUR);
  expect(asked).toBe(0);
  expect(live.state).toBe('live');

  setHidden(false);
  await vi.advanceTimersByTimeAsync(0);
  flushSync();
  expect(moves()).toBe(1);
  expect(Date.now() - live.shown!.at).toBeLessThan(1_000);
  expect(asked).toBeLessThanOrEqual(3);
});

test('a visible page whose computer slept an hour does not play it back', async () => {
  const { live, network } = await open();
  const kinds: string[] = [];
  through(network, (news) => (kinds.push(news.kind), news));
  setHidden(true);
  setHidden(false);
  await pass(1_000);
  kinds.length = 0;
  const moves = counting(() => live.shown);

  // The stopwatch of the browser stops while the computer sleeps, its clock does not.
  vi.setSystemTime(Date.now() + HOUR);
  await vi.advanceTimersByTimeAsync(100);
  flushSync();

  expect(kinds).toEqual(['snapshot']);
  expect(moves()).toBe(1);
  expect(Date.now() - live.shown!.at).toBeLessThan(1_000);
});

test('a snapshot in the middle replaces everything', async () => {
  const { live, network } = await open();
  await pass(1_000);
  const before = live.shown!.rounds[0].number;
  vi.setSystemTime(Date.now() + HOUR);
  await pass(300);

  expect(live.shown!.rounds.at(-1)!.number).toBeGreaterThan(before);
  expect(live.shown!.transactions.every((tx) => tx.round > before)).toBe(true);
  expect((await network.status()).value.decided - live.shown!.status.decided).toBeLessThan(10n);
});

test('rounds asked for a former snapshot do not enter the new one', async () => {
  const network = new SampleNetwork();
  const ask = network.rounds.bind(network);
  let answer = () => {};
  network.rounds = async (before) => {
    const page = await ask(before);
    await new Promise<void>((resolve) => (answer = resolve));
    return page;
  };
  const { live } = await follow(network);
  await pass(1_000);
  const former = live.shown!.rounds.at(-1)!.number;
  const answerFormer = answer;

  vi.setSystemTime(Date.now() + HOUR);
  await pass(500);
  answerFormer();
  await pass(1_000);

  expect(live.shown!.rounds.at(-1)!.number).toBeGreaterThan(former);
  expect(live.seconds[0].state).toBe('unknown');
});

test('cut, then resumed', async () => {
  const { live } = await open({ situation: 'cut' });
  await pass(3_900);
  expect(live.state).toBe('live');
  await pass(200);
  expect([live.state, live.error]).toEqual(['cut', 'unreachable']);
  const { shown } = live;
  await pass(6_000);
  expect(live.shown).toBe(shown);

  // The network is back after eight seconds, and the fourth attempt comes a little later.
  await pass(9_500);
  expect([live.state, live.error]).toEqual(['live', null]);
  expect(live.shown!.at - shown!.at).toBeGreaterThan(8_000);
});

test('each attempt waits longer than the one before, up to a limit', async () => {
  const { live, network } = await open();
  const attempts: number[] = [];
  network.live = () => {
    attempts.push(Date.now());
    throw new Error('lost');
  };
  setHidden(true);
  setHidden(false);
  await vi.advanceTimersByTimeAsync(32_000);

  expect(attempts.map((at) => at - attempts[0])).toEqual([0, 1_000, 3_000, 7_000, 15_000, 23_000, 31_000]);
  expect(live.state).toBe('cut');
});

test('unreachable before anything was shown', async () => {
  const { live } = await open({ situation: 'unreachable' });
  expect([live.state, live.error, live.shown]).toEqual(['unreachable', 'unreachable', null]);
});

test('retry does not wait', async () => {
  const { live, network } = await open({ situation: 'unreachable' });
  await pass(4_000);
  const attempt = vi.spyOn(network, 'live');
  live.retry();
  await vi.advanceTimersByTimeAsync(0);
  expect(attempt).toHaveBeenCalledTimes(1);
});

test('ten seconds without news is a cut', async () => {
  const network = new SampleNetwork();
  let silent = false;
  through(network, (news) => (silent ? nothing : news));
  const { live } = await follow(network);
  await pass(1_000);

  silent = true;
  await pass(9_500);
  expect(live.state).toBe('live');
  await pass(1_000);
  expect(live.state).toBe('cut');
  expect(live.shown!.late).toBe(false);
});

test('a cut of two minutes is not a delay of the network', async () => {
  const { live, network } = await open();
  await pass(1_000);
  const lost = vi.spyOn(network, 'live').mockImplementation(() => {
    throw new Error('lost');
  });
  setHidden(true);
  setHidden(false);
  await pass(120_000);
  expect(live.shown!.late).toBe(false);

  // What is shown again after a cut keeps the date of the cut.
  const { at } = live.shown!;
  live.hold();
  live.release();
  expect(live.shown!.at - at).toBeLessThan(1_000);
  expect(live.shown!.late).toBe(false);

  lost.mockRestore();
  await pass(8_000);
  expect([live.state, live.shown!.late]).toEqual(['live', false]);
});

test.each([
  [59, false],
  [61, true],
])('a network %i seconds behind its nodes, whatever the clock of the visitor', async (behind, late) => {
  const network = new SampleNetwork();
  through(network, (news) => delayed(news, behind * 1_000));
  // A day off: only the clock of the node counts.
  vi.spyOn(Date, 'now').mockReturnValue(start - 24 * HOUR);
  const { live } = await follow(network);

  expect(live.shown!.late).toBe(late);
});

test('a silence of a few seconds does not make the network late', async () => {
  const network = new SampleNetwork();
  let silent = false;
  through(network, (news) => {
    if (silent) return nothing;
    silent = true;
    return delayed(news, 55_000);
  });
  network.status = () => Promise.reject(new Error('no answer'));
  const { live } = await follow(network);
  await pass(8_000);

  expect(live.state).toBe('live');
  expect(live.shown!.late).toBe(false);
});

/** The same news, from a network that decided its last round `behind` milliseconds before the last arrival. */
function delayed(news: News, behind: number): News {
  if (news.kind !== 'snapshot') return news;
  const arrivals = news.rounds.flatMap((round) => round.vertices.map((vertex) => vertex.receivedAt!.getTime()));
  const decidedAt = new Date(Math.max(...arrivals) - behind);

  return {
    ...news,
    status: { ...news.status, decidedAt },
    rounds: news.rounds.map((round) => ({ ...round, decidedAt: round.decidedAt && decidedAt })),
  };
}

test('what is kept does not grow', async () => {
  const { live } = await open({ situation: 'busy' });
  await vi.advanceTimersByTimeAsync(60_000);
  const minute = live.shown!.rounds.length;
  await vi.advanceTimersByTimeAsync(9 * 60_000);

  expect(Math.abs(live.shown!.rounds.length - minute)).toBeLessThan(15);
  expect(live.shown!.rounds.length).toBeGreaterThanOrEqual(40);
  expect(live.shown!.transactions).toHaveLength(100);
}, 60_000);

test('the figures are asked every five seconds, the nodes every thirty', async () => {
  const { network } = await open();
  const status = vi.spyOn(network, 'status');
  const validators = vi.spyOn(network, 'validators');
  await vi.advanceTimersByTimeAsync(30_500);

  expect(status).toHaveBeenCalledTimes(6);
  expect(validators).toHaveBeenCalledTimes(1);
});

test.each(['idle', undefined, 'busy'] as const)('the position and the rounds agree (%s)', async (situation) => {
  const { live } = await open({ situation });

  await pass(12_000, () => {
    const { status, rounds } = live.shown!;
    const final = rounds.find((round) => round.finalWith !== null)!;
    expect(status.signing).toBe(rounds[0].number);
    expect(status.decided).toBe(final.number);
    expect(status.decidedAt).toEqual(final.decidedAt);
  });
});

test('nodes asked before a snapshot and answered after it are dropped', async () => {
  const { live, network } = await open();
  const ask = network.validators.bind(network);
  let answer = () => {};
  network.validators = async () => {
    const answered = await ask();
    await new Promise<void>((resolve) => (answer = resolve));
    return answered;
  };
  await pass(30_500);
  vi.setSystemTime(Date.now() + HOUR);
  await pass(1_500);
  const before = live.shown!.validators[0].signed;

  answer();
  await pass(1_500);
  expect(live.shown!.validators[0].signed).toBe(before);
});

test('stopped, it leaves nothing running', async () => {
  const { live, stop } = await open();
  await pass(1_000);
  stop();
  await vi.advanceTimersByTimeAsync(200);
  const { shown } = live;
  await vi.advanceTimersByTimeAsync(20_000);

  expect(live.shown).toBe(shown);
  expect(vi.getTimerCount()).toBe(0);
});
