import type { Outcome, Page, Position, Tx, TxDetail } from '../chain/types.ts';
import { ChainError } from '../chain/errors.ts';
import { isMerge, type Request, requestOf } from './actions.ts';
import { coins, copiesOf, createdCopies, delegations, objects, type Ring } from './catalog.ts';
import { holdersOf, quorumOf } from './holders.ts';
import { type IdentityKind, idOf } from './identity.ts';
import type { SampleNode } from './nodes.ts';
import { outcomeForgotten, outcomeOf } from './outcomes.ts';
import { type Group, placeOf } from './pattern.ts';
import type { Rounds } from './rounds.ts';
import type { Timeline } from './timeline.ts';

const PAGE = 100;

/** How long before its decision a transaction is known to be on its way, in milliseconds. */
const PENDING = 2_000;

/** How long a node remembers that a transaction was decided, in milliseconds. */
const REMEMBERED = 6 * 60 * 60_000;

/** The objects that each group of transactions changes. The others change nothing that exists. */
const changedBy: Partial<Record<Group, { ring: Ring; kind: IdentityKind }>> = {
  change: { ring: objects, kind: 'object' },
  payment: { ring: coins, kind: 'coin' },
  stake: { ring: delegations, kind: 'delegation' },
};

/** The transactions of the network, each computed from its number alone. */
export class Activity {
  readonly #seed: number;
  readonly #timeline: Timeline;
  readonly #rounds: Rounds;
  readonly #nodes: SampleNode[];

  constructor(seed: number, timeline: Timeline, rounds: Rounds, nodes: SampleNode[]) {
    this.#seed = seed;
    this.#timeline = timeline;
    this.#rounds = rounds;
    this.#nodes = nodes;
  }

  /** How many transactions are decided at a given moment. */
  decidedAt(time: number): number {
    return this.#timeline.transactionsBefore(this.#rounds.decidedAt(time) + 1);
  }

  outcome(transaction: number, time: number): Outcome {
    return outcomeOf(transaction, time - this.#finalAt(transaction));
  }

  request(transaction: number): Request {
    return requestOf(this.#seed, transaction, this.#nodes.length);
  }

  /** A decided transaction, as a list shows it. */
  view(transaction: number, time: number): Tx {
    const round = this.#timeline.roundOf(transaction);
    const { action, sender, object } = this.request(transaction);

    return {
      hash: idOf('transaction', transaction),
      round: BigInt(round),
      finalWith: BigInt(this.#rounds.finalWith(round)),
      at: this.#rounds.dateOf(round),
      sender,
      payer: transaction % 12 === 0 ? idOf('key', 0) : sender,
      action,
      object,
      fee: 2_100n + BigInt((transaction * 7) % 40) * 100n,
      outcome: this.outcome(transaction, time),
    };
  }

  /** The newest transactions from one number to another, excluded, up to `limit`. */
  newest(first: number, end: number, limit: number, time: number): Tx[] {
    const from = Math.max(first, end - limit);

    return Array.from({ length: Math.max(0, end - from) }, (_, index) => this.view(end - 1 - index, time));
  }

  /** A page of what is remembered since a round, in a single round when `within` says so. */
  page(since: number, time: number, within?: number, before?: Position): Page<Tx> {
    const oldest = this.#timeline.transactionsBefore(Math.max(since, within ?? since));
    const newest = within === undefined ? Infinity : this.#timeline.transactionsBefore(within + 1);
    const end = Math.min(this.decidedAt(time), newest, before === undefined ? Infinity : numberOf(before));
    const items = this.newest(oldest, end, PAGE, time);

    return { items, next: end - items.length > oldest ? String(end - items.length) : null };
  }

  /** What the node says of a transaction, `null` when it never heard of it, or no longer remembers it. */
  detail(transaction: number, since: number, time: number): TxDetail | null {
    const hash = idOf('transaction', transaction);
    const finalAt = this.#finalAt(transaction);

    if (time < finalAt - PENDING || time > finalAt + REMEMBERED) return null;
    if (time < finalAt) return { state: 'pending', hash, copyRefused: transaction % 10 === 0 };
    if (this.#timeline.roundOf(transaction) < since) {
      return { state: 'forgotten', hash, outcome: outcomeForgotten(transaction) };
    }

    return this.#decided(transaction, time);
  }

  #decided(transaction: number, time: number): TxDetail {
    const view = this.view(transaction, time);
    const { pod } = this.request(transaction);
    const producer = this.#rounds.producerOf(transaction, Number(view.round));
    const known = view.outcome.kind !== 'unknown';

    return {
      ...view,
      state: 'decided',
      producer: this.#nodes[producer].key,
      pod: pod === null ? null : idOf('pod', pod),
      changed: known && view.outcome.kind !== 'refused' ? this.#changed(transaction) : [],
      created: view.outcome.kind === 'succeeded' ? this.#created(transaction) : [],
      attested: known ? this.#attested(transaction) : [],
    };
  }

  #changed(transaction: number): { object: string; before: bigint; after: bigint }[] {
    const { group, number } = placeOf(transaction);
    const target = changedBy[group];
    if (target === undefined) return [];

    const { ring, kind } = target;
    const after = BigInt(ring.versionAfter(number));

    return [{ object: idOf(kind, ring.memberAt(number)), before: after - 1n, after }];
  }

  #created(transaction: number): { object: string; copies: number }[] {
    const { group, number } = placeOf(transaction);
    if (group === 'creation') {
      return [{ object: idOf('object', objects.size + number), copies: createdCopies(number) }];
    }
    if (group === 'payment' && !isMerge(number)) return [{ object: idOf('coin', coins.size + number), copies: 0 }];

    return [];
  }

  #attested(transaction: number): { object: string; copies: number; holders: string[] }[] {
    const { group, number } = placeOf(transaction);
    if (group !== 'change') return [];

    const member = objects.memberAt(number);
    const copies = copiesOf(member);
    if (copies === 0) return [];

    const holders = holdersOf(this.#seed, member, copies, this.#nodes).slice(0, quorumOf(copies));

    return [{ object: idOf('object', member), copies, holders }];
  }

  #finalAt(transaction: number): number {
    return this.#rounds.finalAt(this.#timeline.roundOf(transaction));
  }
}

/** A position is only ever given back, so one that is not a number was made up. */
function numberOf(position: Position): number {
  if (!/^\d{1,15}$/.test(position)) throw new ChainError('refused');

  return Number(position);
}
