import { expect, test } from 'vitest';
import type { Round } from '../chain/types.ts';
import { bySecond } from './seconds.ts';

/** Rounds that start at a steady pace from the second 100. The last `open` ones are not final. */
function rounds(perSecond: number, count: number, open = 0): Round[] {
  return Array.from({ length: count }, (_, index) => ({
    number: BigInt(index),
    vertices: [{ receivedAt: new Date(100_000 + (index * 1_000) / perSecond) }],
    finalWith: index < count - open ? BigInt(index + 1) : null,
    applied: index < count - open ? 3 : null,
  })) as unknown as Round[];
}

/** What is known from a moment on, with something that arrived much later. */
const since = (moment: number) => ({ since: moment, until: 200_000 });

test.each([2, 20])('at %i rounds per second, each second holds its own', (pace) => {
  const seconds = bySecond(rounds(pace, 4 * pace), since(100_000), 104_000, 5);

  expect(seconds.map((one) => one.second)).toEqual([100, 101, 102, 103, 104]);
  expect(seconds.map((one) => one.rounds)).toEqual([pace, pace, pace, pace, 0]);
  expect(seconds[0]).toEqual({
    second: 100,
    rounds: pace,
    last: BigInt(pace - 1),
    share: 1,
    applied: 3 * pace,
    state: 'final',
  });
});

test('a second waits for the last of its rounds', () => {
  const [, last] = bySecond(rounds(4, 8, 1), since(100_000), 102_500, 3);
  expect(last).toMatchObject({ rounds: 4, share: 0.75, applied: 9, state: 'confirming' });
});

test('nothing is applied until one round is final', () => {
  const [, last] = bySecond(rounds(4, 8, 4), since(100_000), 102_500, 3);
  expect(last).toMatchObject({ share: 0, applied: null, state: 'confirming' });
});

test('the second in progress counts against the one before, and is never full', () => {
  const half = bySecond(rounds(4, 6), since(100_000), 101_500, 2);
  expect(half[1]).toMatchObject({ rounds: 2, share: 0.5, state: 'now' });

  const whole = bySecond(rounds(4, 8), since(100_000), 101_990, 2);
  expect(whole[1]).toMatchObject({ rounds: 4, share: 0.92, state: 'now' });
});

test('a second that was not asked is not an empty one', () => {
  const seconds = bySecond(rounds(4, 4), since(100_000), 103_000, 5);

  expect(seconds.map((one) => one.state)).toEqual(['unknown', 'final', 'final', 'final', 'now']);
  expect(seconds[2]).toEqual({ second: 101, rounds: 0, last: null, share: 1, applied: null, state: 'final' });
});

test('a second that nothing followed yet is not an empty one', () => {
  const states = (until: number) =>
    bySecond(rounds(4, 4), { since: 100_000, until }, 103_000, 4).map((one) => one.state);

  expect(states(101_999)).toEqual(['final', 'unknown', 'unknown', 'now']);
  expect(states(102_000)).toEqual(['final', 'final', 'unknown', 'now']);
});

test('a second known from its middle only is unknown', () => {
  const seconds = bySecond(rounds(4, 8), since(100_250), 102_000, 3);
  expect(seconds.map((one) => one.state)).toEqual(['unknown', 'final', 'now']);
});

test('a round that the node cannot date is left out', () => {
  const undated = [{ number: 1n, vertices: [{ receivedAt: null }], finalWith: null }] as unknown as Round[];
  expect(bySecond(undated, since(100_000), 101_000, 1)[0].rounds).toBe(0);
});
