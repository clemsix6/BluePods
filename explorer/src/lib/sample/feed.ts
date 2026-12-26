import type { News } from '../chain/types.ts';
import type { Activity } from './activity.ts';
import { idOf } from './identity.ts';
import { ANSWER_TIME, askedBetween } from './outcomes.ts';
import type { Rounds } from './rounds.ts';
import type { Timeline } from './timeline.ts';

type Snapshot = Extract<News, { kind: 'snapshot' }>;
type Update = Extract<News, { kind: 'update' }>;

/** How often the node speaks, in milliseconds. */
export const FEED_STEP = 100;

/** After a silence longer than this, in milliseconds, the node starts again from a snapshot. */
const LONGEST_GAP = 2_000;

/** What a snapshot holds. */
const ROUNDS = 40;
const TRANSACTIONS = 20;

/** How many transactions an update describes. It counts the others. */
const DESCRIBED = 20;

/** What the node says by itself, computed from two moments. */
export class Feed {
  readonly #rounds: Rounds;
  readonly #activity: Activity;
  readonly #timeline: Timeline;

  constructor(rounds: Rounds, activity: Activity, timeline: Timeline) {
    this.#rounds = rounds;
    this.#activity = activity;
    this.#timeline = timeline;
  }

  /** Whether an update can join two moments. */
  follows(from: number, to: number): boolean {
    return to >= from && to - from <= LONGEST_GAP;
  }

  /** The latest rounds and transactions, newest first. */
  latest(since: number, time: number): Pick<Snapshot, 'rounds' | 'transactions'> {
    const signing = this.#rounds.signingAt(time);
    const count = Math.min(ROUNDS, signing - since + 1);
    const oldest = this.#timeline.transactionsBefore(since);

    return {
      rounds: Array.from({ length: count }, (_, index) => this.#rounds.view(signing - index, time)),
      transactions: this.#activity.newest(oldest, this.#activity.decidedAt(time), TRANSACTIONS, time),
    };
  }

  /** What happened after one moment, until another included, `null` when nothing did. */
  update(from: number, to: number): Update | null {
    const vertices = this.#rounds.arrivedBetween(from, to);
    const final = this.#finalBetween(from, to);
    const outcomes = this.#learnedBetween(from, to);
    if (vertices.length + final.length + outcomes.length === 0) return null;

    const first = this.#activity.decidedAt(from);
    const end = this.#activity.decidedAt(to);
    const transactions = this.#activity.newest(first, end, DESCRIBED, to);

    return {
      kind: 'update',
      round: BigInt(this.#rounds.decidedAt(to)),
      vertices,
      rounds: final.map((round) => this.#rounds.view(round, to)),
      transactions,
      omitted: end - first - transactions.length,
      outcomes,
      validators: [],
    };
  }

  /** The rounds that became final, newest first. */
  #finalBetween(from: number, to: number): number[] {
    const before = this.#rounds.decidedAt(from);
    const last = this.#rounds.decidedAt(to);

    return Array.from({ length: last - before }, (_, index) => last - index);
  }

  /** What the nodes asked about a transaction have answered. */
  #learnedBetween(from: number, to: number): Update['outcomes'] {
    const first = this.#activity.decidedAt(from - ANSWER_TIME);
    const end = this.#activity.decidedAt(to - ANSWER_TIME);

    return askedBetween(first, end).map((transaction) => ({
      hash: idOf('transaction', transaction),
      outcome: this.#activity.outcome(transaction, to),
    }));
  }
}
