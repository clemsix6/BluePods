import type { CurvePoint, Status, Validator } from '../chain/types.ts';
import { UNITS_PER_COIN } from '../words/format.ts';
import type { Activity } from './activity.ts';
import { SYSTEM_POD } from './catalog.ts';
import { missedBetween, type SampleNode } from './nodes.ts';
import type { Objects } from './objects.ts';
import { refusedBefore } from './pattern.ts';
import type { Rounds } from './rounds.ts';
import type { Timeline } from './timeline.ts';

const EPOCH_LENGTH = 50_000;
const SUPPLY = 1_000_000_000n * UNITS_PER_COIN;

/** The curve: how long a point lasts, in milliseconds, and how many there are. */
const POINT = 30_000;
const POINTS = 30;

/** Rounds taken to find the median of a point, and of the latest rounds. */
const SAMPLED = 16;
const LATEST = 100;

/** How long the pace is averaged over, in milliseconds. */
const PACE_OVER = 10_000;

export interface Parts {
  timeline: Timeline;
  rounds: Rounds;
  activity: Activity;
  objects: Objects;
  nodes: SampleNode[];
  /** When the node that answers started, in milliseconds. */
  startedAt: number;
  /** How far the time of the network is behind the clock of the node, in milliseconds. */
  lag: number;
}

/** The figures of the network. */
export class Figures {
  readonly #parts: Parts;
  /** The points of the curve that are over, by the moment they started. */
  readonly #over = new Map<number, CurvePoint>();

  constructor(parts: Parts) {
    this.#parts = parts;
  }

  status(since: number, time: number): Status {
    const { rounds, activity, objects, nodes, lag } = this.#parts;
    const decided = rounds.decidedAt(time);

    return {
      signing: BigInt(rounds.signingAt(time)),
      decided: BigInt(decided),
      since: BigInt(since),
      decidedAt: rounds.dateOf(decided),
      epoch: this.epochAt(time),
      epochLength: BigInt(EPOCH_LENGTH),
      systemPod: SYSTEM_POD,
      ...this.#pace(decided, time),
      timeToFinal: lag > 0 ? null : this.#median(Math.max(since, decided - LATEST + 1), decided, LATEST),
      liveObjects: BigInt(objects.countAfter(activity.decidedAt(time))),
      supply: SUPPLY,
      registered: nodes.length,
      committee: nodes.length,
      curve: this.#curve(time),
    };
  }

  epochAt(time: number): bigint {
    return BigInt(Math.floor(this.#parts.rounds.decidedAt(time) / EPOCH_LENGTH));
  }

  validators(since: number, time: number): Validator[] {
    const { nodes, rounds, timeline } = this.#parts;
    const decided = rounds.decidedAt(time);

    return nodes.map((node, index) => {
      const last = Math.min(decided, timeline.roundAt(Math.min(node.silentSince - 1, time)));
      const lastSigned = rounds.lastSigned(index, time, since);

      return {
        key: node.key,
        address: node.address,
        ownStake: node.ownStake,
        delegatedStake: node.delegatedStake,
        weight: node.ownStake + node.delegatedStake,
        jailed: false,
        inCommittee: true,
        lastSigned: lastSigned === null ? null : BigInt(lastSigned),
        signed: Math.max(0, last - since + 1) - missedBetween(node, since, last),
        decided: Math.max(0, decided - since + 1),
      };
    });
  }

  #pace(decided: number, time: number): Pick<Status, 'roundsPerSecond' | 'transactionsPerSecond'> {
    const { rounds, activity, startedAt } = this.#parts;
    if (time - startedAt < PACE_OVER) return { roundsPerSecond: null, transactionsPerSecond: null };

    const from = time - PACE_OVER;
    const seconds = PACE_OVER / 1_000;

    return {
      roundsPerSecond: (decided - rounds.decidedAt(from)) / seconds,
      transactionsPerSecond: (activity.decidedAt(time) - activity.decidedAt(from)) / seconds,
    };
  }

  #curve(time: number): CurvePoint[] {
    const { startedAt } = this.#parts;
    const current = Math.floor(time / POINT) * POINT;
    const points: CurvePoint[] = [];

    for (let start = current - (POINTS - 1) * POINT; start <= current; start += POINT) {
      if (start + POINT <= startedAt) continue;
      points.push(start < current ? this.#finished(start) : this.#point(start, time));
    }

    return points;
  }

  #finished(start: number): CurvePoint {
    const known = this.#over.get(start);
    if (known !== undefined) return known;

    const point = this.#point(start, start + POINT);
    this.#over.set(start, point);
    if (this.#over.size > POINTS) this.#over.delete(Math.min(...this.#over.keys()));

    return point;
  }

  /** What was decided from one moment to another. */
  #point(start: number, end: number): CurvePoint {
    const { rounds, timeline, startedAt, lag } = this.#parts;
    const from = Math.max(start, startedAt);
    const first = rounds.decidedAt(from) + 1;
    const last = rounds.decidedAt(end);
    const before = timeline.transactionsBefore(first);
    const after = timeline.transactionsBefore(last + 1);
    const refused = refusedBefore(after) - refusedBefore(before);

    return {
      at: new Date(from - lag),
      rounds: last - first + 1,
      applied: after - before - refused,
      refused,
      timeToFinal: this.#median(first, last, SAMPLED),
    };
  }

  /** The median time to final of some rounds, taken on a few of them evenly spread. */
  #median(first: number, last: number, sampled: number): number | null {
    const count = Math.min(sampled, last - first + 1);
    if (count <= 0) return null;

    const step = (last - first + 1) / count;
    const times = Array.from({ length: count }, (_, index) => {
      return this.#parts.rounds.timeToFinal(first + Math.floor(index * step));
    });

    return times.sort((a, b) => a - b)[Math.floor(count / 2)];
  }
}
