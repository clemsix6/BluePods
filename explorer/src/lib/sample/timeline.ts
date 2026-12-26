import { draw, purposes } from './random.ts';
import type { Situation } from './situation.ts';

/** When the network was born, in milliseconds. */
export const BIRTH = Date.UTC(2026, 11, 20);

/** In seconds. A power of two, so that the waves of the traffic meet again at the end. */
const CYCLE = 1_024;
const CYCLE_MS = CYCLE * 1_000;

/** Rounds per second of a network with nothing to do. */
const SLOWEST = 2;

/** How far the length of a round strays from what the pace asks. */
const JITTER = 0.12;

/**
 * When each round starts and how many transactions come before it. A cycle is computed once, and cycles follow
 * each other from the birth of the network, so any round of any day is a lookup.
 */
export class Timeline {
  /** Start of each round of a cycle, in milliseconds. */
  readonly #starts: number[];
  /** Transactions of the cycle before each of its rounds. */
  readonly #before: number[];
  /** Transactions in a whole cycle. */
  readonly #total: number;

  constructor(seed: number, situation?: Situation) {
    const traffic = trafficOf(seed, situation);
    const fastest = situation === 'busy' ? 18 : 8.4;

    this.#starts = starts(seed, traffic, fastest);

    const since = transactionsSince(traffic);
    this.#before = this.#starts.map((start) => since(start / 1_000));
    this.#total = since(CYCLE);
  }

  /** In milliseconds. */
  startOf(round: number): number {
    const cycle = Math.floor(round / this.#starts.length);

    return BIRTH + cycle * CYCLE_MS + this.#starts[round - cycle * this.#starts.length];
  }

  lengthOf(round: number): number {
    return this.startOf(round + 1) - this.startOf(round);
  }

  roundAt(time: number): number {
    const cycle = Math.floor((time - BIRTH) / CYCLE_MS);

    return cycle * this.#starts.length + lastAtMost(this.#starts, time - BIRTH - cycle * CYCLE_MS);
  }

  transactionsBefore(round: number): number {
    const cycle = Math.floor(round / this.#starts.length);

    return cycle * this.#total + this.#before[round - cycle * this.#starts.length];
  }

  /** The round that holds a transaction. */
  roundOf(transaction: number): number {
    const cycle = Math.floor(transaction / this.#total);

    return cycle * this.#starts.length + lastAtMost(this.#before, transaction - cycle * this.#total);
  }
}

/** Transactions per second, for each second of a cycle. */
function trafficOf(seed: number, situation?: Situation): number[] {
  if (situation === 'empty') return Array(CYCLE).fill(0);
  if (situation === 'idle') return Array(CYCLE).fill(0.25);
  if (situation === 'busy') return Array(CYCLE).fill(400);

  const phase = 2 * Math.PI * draw(seed, purposes.traffic, 0);
  const bursts = [1, 2, 3, 4].map((burst) => CYCLE * draw(seed, purposes.traffic, burst));

  return Array.from({ length: CYCLE }, (_, second) => {
    const turn = (2 * Math.PI * second) / CYCLE;
    const waves = 36 + 9 * Math.sin(turn + phase) + 4 * Math.sin(9 * turn + phase);
    const peaks = bursts.map((at) => 13 * Math.exp(-(((second - at) / 14) ** 2)));

    return Math.min(60, Math.max(20, waves + Math.max(...peaks)));
  });
}

/** A network with work goes as fast as its nodes can answer each other, whatever the amount of work. */
function paceFor(traffic: number, fastest: number): number {
  return SLOWEST + (fastest - SLOWEST) * (1 - Math.exp(-traffic / 3));
}

function starts(seed: number, traffic: number[], fastest: number): number[] {
  const paces = traffic.map((second) => paceFor(second, fastest));
  const result: number[] = [];
  let time = 0;

  while (time < CYCLE) {
    result.push(time);
    const stray = 1 + JITTER * (2 * draw(seed, purposes.pace, result.length) - 1);
    time += 1 / (paces[Math.floor(time)] * stray);
  }

  // The last round ends a little after the cycle. All of them give way, by less than can be seen.
  return result.map((start) => Math.round((start * CYCLE_MS) / time));
}

/** The number of transactions made since the start of the cycle, at any moment of it. */
function transactionsSince(traffic: number[]): (second: number) => number {
  const sums = [0];
  for (const amount of traffic) sums.push(sums[sums.length - 1] + amount);

  return (second) => {
    const whole = Math.min(Math.floor(second), CYCLE - 1);

    return Math.floor(sums[whole] + traffic[whole] * (second - whole));
  };
}

/** The index of the last value that is not above `limit`, in a list that never goes down. */
function lastAtMost(values: number[], limit: number): number {
  let low = 0;
  let high = values.length - 1;

  while (low < high) {
    const middle = Math.ceil((low + high) / 2);
    if (values[middle] <= limit) low = middle;
    else high = middle - 1;
  }

  return low;
}
