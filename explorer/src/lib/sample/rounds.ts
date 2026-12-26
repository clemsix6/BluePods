import type { Round, Vertex } from '../chain/types.ts';
import { remember } from './cache.ts';
import { idOf } from './identity.ts';
import { misses, type SampleNode } from './nodes.ts';
import { refusedBefore } from './pattern.ts';
import { draw, drawer, pick, purposes } from './random.ts';
import type { Timeline } from './timeline.ts';

/** The share of a round during which its vertices arrive. */
const ARRIVALS = 0.6;
const QUORUM = 2 / 3;

/** One anchor in this many is skipped. */
const SKIPPED = 16;

/** The anchor of a round commits with the quorum of the round this far above it. */
const COMMIT_DEPTH = 2;

/** One round in this many gets its last vertex after it is final, and how long after, in milliseconds. */
const LATE = 200;
const LATE_BY = 2_000;

/** Enough rounds to be sure that the latest ones waiting for a committed anchor are among them. */
const LONGEST_WAIT = 40;

/** The most copies of other vertices' transactions a vertex carries, plus one. */
const COPIES = 4;

/** Room for the rounds of a screen and of the medians, which are asked again and again. */
const REMEMBERED = 2_048;

/** A vertex slot of one round. It fits in the index of an identifier beside the round. */
const SLOTS = 64;

interface Arrival {
  node: number;
  at: number;
}

/** What a round is, whatever the moment: who signs it, when each vertex arrives, and when the quorum is there. */
interface Shape {
  arrivals: Arrival[];
  /** Arrives long after the others. */
  late: number | null;
  quorumAt: number;
}

export class Rounds {
  readonly #seed: number;
  readonly #timeline: Timeline;
  readonly #nodes: SampleNode[];
  readonly #weight: number;
  /** How far the time of the network is behind the clock of the node, in milliseconds. */
  readonly #lag: number;
  readonly #shape: (round: number) => Shape;

  constructor(seed: number, timeline: Timeline, nodes: SampleNode[], lag: number) {
    this.#seed = seed;
    this.#timeline = timeline;
    this.#nodes = nodes;
    this.#weight = nodes.reduce((sum, node) => sum + node.weight, 0);
    this.#lag = lag;
    this.#shape = remember(REMEMBERED, (round) => this.#build(round));
  }

  /** The round being signed: the last one that has a vertex. */
  signingAt(time: number): number {
    const round = this.#timeline.roundAt(time);

    return this.#shape(round).arrivals[0].at <= time ? round : round - 1;
  }

  /** The last round that is final. */
  decidedAt(time: number): number {
    let round = this.#timeline.roundAt(time);
    while (round >= 0 && this.finalAt(round) > time) round--;

    return round;
  }

  /** The round whose anchor makes another one final: the first above it that is not skipped. */
  finalWith(round: number): number {
    let anchor = round + 1;
    while (this.#skipped(anchor)) anchor++;

    return anchor;
  }

  /** When a round becomes final, on the clock of the node. */
  finalAt(round: number): number {
    return this.#shape(this.finalWith(round) + COMMIT_DEPTH).quorumAt;
  }

  /** The same moment, in the time of the network. */
  dateOf(round: number): Date {
    return new Date(this.finalAt(round) - this.#lag);
  }

  /** How long the node waited for a round, from its first vertex until it was final. */
  timeToFinal(round: number): number {
    return this.finalAt(round) - this.#shape(round).arrivals[0].at;
  }

  /** The node whose vertex carries a transaction. A late vertex only holds copies. */
  producerOf(transaction: number, round: number): number {
    const { arrivals } = this.#shape(round);

    return arrivals[pick(arrivals.length, draw(this.#seed, purposes.producer, transaction))].node;
  }

  /** The last round a node signed, `null` when that is before `since`. */
  lastSigned(node: number, time: number, since: number): number | null {
    const stopped = Math.min(time, this.#nodes[node].silentSince);
    const latest = Math.min(this.signingAt(time), this.#timeline.roundAt(stopped));

    for (let round = latest; round >= since; round--) {
      if (this.#arrivals(round, time).some((arrival) => arrival.node === node)) return round;
    }

    return null;
  }

  /** A round as the node knows it at a given moment. */
  view(round: number, time: number): Round {
    const vertices = this.#vertices(round, time);
    const final = this.finalAt(round) <= time;
    const first = this.#timeline.transactionsBefore(round);
    const next = this.#timeline.transactionsBefore(round + 1);
    const refused = refusedBefore(next) - refusedBefore(first);

    return {
      number: BigInt(round),
      vertices,
      signedShare: vertices.at(-1)?.signedShare ?? 0,
      skipped: final && this.#skipped(round),
      finalWith: final ? BigInt(this.finalWith(round)) : null,
      decidedAt: final ? this.dateOf(round) : null,
      timeToFinal: final ? this.timeToFinal(round) : null,
      applied: final ? next - first - refused : null,
      refused: final ? refused : null,
    };
  }

  /** The vertices that arrived after `from`, until `to` included, in the order they did. */
  arrivedBetween(from: number, to: number): Vertex[] {
    const recent = this.#timeline.roundAt(from);
    const latest = this.#timeline.roundAt(to);
    const found: Vertex[] = [];

    for (let round = this.#timeline.roundAt(from - LATE_BY) - LONGEST_WAIT; round <= latest; round++) {
      if (round < 0 || (round < recent && !this.#isLate(round))) continue;

      found.push(...this.#vertices(round, to).filter((vertex) => vertex.receivedAt!.getTime() > from));
    }

    return found.sort((a, b) => a.receivedAt!.getTime() - b.receivedAt!.getTime());
  }

  /** The identifier of the vertex a node made in a round. */
  vertexId(round: number, node: number): string {
    return idOf('vertex', round * SLOTS + node);
  }

  /** Whether the vertex an identifier stands for has arrived. */
  hasVertex(index: number, time: number, since: number): boolean {
    const round = Math.floor(index / SLOTS);
    if (round < since || round > this.signingAt(time)) return false;

    return this.#arrivals(round, time).some((arrival) => arrival.node === index % SLOTS);
  }

  #vertices(round: number, time: number): Vertex[] {
    const busy = this.#timeline.transactionsBefore(round + 1) > this.#timeline.transactionsBefore(round);
    const own = busy ? this.#ownTransactions(round) : null;
    let weight = 0;

    return this.#arrivals(round, time).map(({ node, at }) => {
      weight += this.#nodes[node].weight;
      const copies = own ? pick(COPIES, draw(this.#seed, purposes.copies, round, node)) : 0;

      return {
        round: BigInt(round),
        producer: this.#nodes[node].key,
        transactions: (own?.get(node) ?? 0) + copies,
        receivedAt: new Date(at),
        signedShare: weight / this.#weight,
      };
    });
  }

  /** How many transactions of a round each node was the one to bring. */
  #ownTransactions(round: number): Map<number, number> {
    const counts = new Map<number, number>();
    const end = this.#timeline.transactionsBefore(round + 1);

    for (let transaction = this.#timeline.transactionsBefore(round); transaction < end; transaction++) {
      const node = this.producerOf(transaction, round);
      counts.set(node, (counts.get(node) ?? 0) + 1);
    }

    return counts;
  }

  /** The vertices that have arrived at a given moment, in order. */
  #arrivals(round: number, time: number): Arrival[] {
    const { arrivals, late } = this.#shape(round);
    const lateAt = this.finalAt(round) + LATE_BY;
    const all = late === null || lateAt > time ? arrivals : [...arrivals, { node: late, at: lateAt }];

    return all.filter((arrival) => arrival.at <= time);
  }

  #build(round: number): Shape {
    const start = this.#timeline.startOf(round);
    const window = ARRIVALS * this.#timeline.lengthOf(round);
    const share = drawer(this.#seed, purposes.arrival, round);
    const arrivals: Arrival[] = [];

    this.#nodes.forEach((node, index) => {
      if (start >= node.silentSince || misses(node, round)) return;
      arrivals.push({ node: index, at: start + Math.ceil(window * share(index)) });
    });
    arrivals.sort((a, b) => a.at - b.at);

    const late = this.#isLate(round) ? arrivals.pop()!.node : null;

    return { arrivals, late, quorumAt: this.#quorumAt(arrivals) };
  }

  #quorumAt(arrivals: Arrival[]): number {
    let weight = 0;
    const last = arrivals.find((arrival) => (weight += this.#nodes[arrival.node].weight) >= QUORUM * this.#weight);

    return (last ?? arrivals[arrivals.length - 1]).at;
  }

  #skipped(round: number): boolean {
    return draw(this.#seed, purposes.skipped, round) < 1 / SKIPPED;
  }

  #isLate(round: number): boolean {
    return draw(this.#seed, purposes.late, round) < 1 / LATE;
  }
}
