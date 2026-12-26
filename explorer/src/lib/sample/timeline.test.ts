import { expect, test } from 'vitest';
import type { Situation } from './situation.ts';
import { BIRTH, Timeline } from './timeline.ts';

const CYCLE = 1_024_000;
const situations: (Situation | undefined)[] = [undefined, 'idle', 'busy', 'empty'];

test.each(situations)('rounds follow each other at a steady pace (%s)', (situation) => {
  const timeline = new Timeline(1, situation);
  const first = timeline.roundAt(BIRTH + 3 * CYCLE) - 1_000;

  for (let round = first; round < first + 2_000; round++) {
    const pace = 1_000 / timeline.lengthOf(round);
    expect(pace).toBeGreaterThan(1.7);
    expect(pace).toBeLessThan(20.5);
  }
});

test.each(situations)('a moment and a round find each other, across cycles (%s)', (situation) => {
  const timeline = new Timeline(1, situation);

  for (const time of [BIRTH, BIRTH + CYCLE - 1, BIRTH + CYCLE, BIRTH + 5 * CYCLE + 123_456]) {
    const round = timeline.roundAt(time);
    expect(timeline.startOf(round)).toBeLessThanOrEqual(time);
    expect(timeline.startOf(round + 1)).toBeGreaterThan(time);
  }
});

test('a transaction and its round find each other', () => {
  const timeline = new Timeline(1);
  const start = timeline.transactionsBefore(timeline.roundAt(BIRTH + 2 * CYCLE) - 200);

  for (let transaction = start; transaction < start + 2_000; transaction++) {
    const round = timeline.roundOf(transaction);
    expect(timeline.transactionsBefore(round)).toBeLessThanOrEqual(transaction);
    expect(timeline.transactionsBefore(round + 1)).toBeGreaterThan(transaction);
  }
});

test('the traffic is the one of a small network', () => {
  const timeline = new Timeline(1);
  const until = (second: number) => timeline.transactionsBefore(timeline.roundAt(BIRTH + second * 1_000));

  expect(until(1_024) / 1_024).toBeGreaterThan(35);
  expect(until(1_024) / 1_024).toBeLessThan(41);

  for (let second = 0; second < 1_000; second += 20) {
    const average = (until(second + 20) - until(second)) / 20;
    expect(average).toBeGreaterThan(18);
    expect(average).toBeLessThan(62);
  }
});
