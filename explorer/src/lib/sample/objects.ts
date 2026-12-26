import type { ObjectView } from '../chain/types.ts';
import type { Activity } from './activity.ts';
import { isMerge } from './actions.ts';
import {
  balanceOf,
  CHILDREN,
  coins,
  copiesOf,
  createdCopies,
  delegations,
  objects,
  ownerOfCoin,
  ownerOfDelegation,
  ownerOfObject,
  PARENT,
  type Ring,
} from './catalog.ts';
import { holdersOf } from './holders.ts';
import { type IdentityKind, idOf, whatIs } from './identity.ts';
import type { SampleNode } from './nodes.ts';
import { countBefore, transactionAt } from './pattern.ts';
import { draw, pick, purposes } from './random.ts';
import { identifierAt, numberAt } from '../words/borsh.ts';
import { BIRTH } from './timeline.ts';

/** One created object in this many is deleted, and how many transactions later. */
const DELETED = 7;
const DELETED_AFTER = 1_000;

const HOUR = 60 * 60_000;

/** What each kind of object weighs, in bytes. */
const COIN_SIZE = 72;
const DELEGATION_SIZE = 112;

/** Units kept aside for each byte of an object, given back when it goes. */
const DEPOSIT_PER_BYTE = 20n;

/** The objects of the network, each computed from its number and from the transactions that changed it. */
export class Objects {
  readonly #seed: number;
  readonly #activity: Activity;
  readonly #nodes: SampleNode[];

  constructor(seed: number, activity: Activity, nodes: SampleNode[]) {
    this.#seed = seed;
    this.#activity = activity;
    this.#nodes = nodes;
  }

  /** An object as it is at a given moment, `null` when it does not exist, or no longer. */
  view(id: string, time: number): ObjectView | null {
    const identity = whatIs(id);
    if (identity === null) return null;
    const { kind, index } = identity;

    switch (kind) {
      case 'object':
        return index < objects.size ? this.#object(index, time) : this.#createdObject(index - objects.size, time);
      case 'coin':
        return index < coins.size ? this.#coin(index, time) : this.#createdCoin(index - coins.size, time);
      case 'delegation':
        return index < delegations.size ? this.#delegation(index, time) : null;
      default:
        return null;
    }
  }

  children(id: string): string[] {
    return id === idOf('object', PARENT) ? CHILDREN.map((child) => idOf('object', child)) : [];
  }

  /** How many objects exist once a number of transactions are decided. */
  countAfter(decided: number): number {
    const created = countBefore('creation', decided);
    const deleted = Math.floor(countBefore('creation', Math.max(0, decided - DELETED_AFTER)) / DELETED);

    return objects.size + coins.size + delegations.size + countBefore('payment', decided) + created - deleted;
  }

  #object(index: number, time: number): ObjectView {
    const child = CHILDREN.includes(index);
    const copies = copiesOf(index);

    return {
      ...this.#ringed('object', index, objects, time),
      owner: child ? null : ownerOfObject(index),
      parent: child ? idOf('object', PARENT) : null,
      copies,
      holders: holdersOf(this.#seed, index, copies, this.#nodes),
      ...this.#weigh(index),
    };
  }

  #coin(index: number, time: number): ObjectView {
    return {
      ...this.#ringed('coin', index, coins, time),
      owner: ownerOfCoin(index),
      balance: balanceOf(this.#seed, index),
      ...weighing(COIN_SIZE),
    };
  }

  #delegation(index: number, time: number): ObjectView {
    return {
      ...this.#ringed('delegation', index, delegations, time),
      owner: ownerOfDelegation(index),
      ...weighing(DELEGATION_SIZE),
    };
  }

  #createdObject(creation: number, time: number): ObjectView | null {
    const transaction = transactionAt('creation', creation);
    const deleted = creation % DELETED === 3 && this.#activity.decidedAt(time) > transaction + DELETED_AFTER;
    const args = this.#argsOf(transaction, time);
    if (args === null || deleted) return null;

    const index = objects.size + creation;
    const copies = createdCopies(creation);

    return {
      ...this.#created('object', index, transaction, time),
      owner: identifierAt(args, 0),
      copies,
      holders: holdersOf(this.#seed, index, copies, this.#nodes),
      ...this.#weigh(index),
    };
  }

  #createdCoin(payment: number, time: number): ObjectView | null {
    const transaction = transactionAt('payment', payment);
    const args = isMerge(payment) ? null : this.#argsOf(transaction, time);
    if (args === null) return null;

    return {
      ...this.#created('coin', coins.size + payment, transaction, time),
      owner: identifierAt(args, 8),
      balance: numberAt(args, 0, 8),
      ...weighing(COIN_SIZE),
    };
  }

  /** What an object that existed from the start shares with the others. */
  #ringed(kind: IdentityKind & ObjectView['kind'], index: number, ring: Ring, time: number): ObjectView {
    const count = countBefore(ring.group, this.#activity.decidedAt(time));
    const last = ring.lastChange(index, count);
    const createdAt = new Date(BIRTH + ((index * 13) % 100) * 60_000);

    return {
      ...this.#blank(kind, index),
      version: last === null ? 1n : BigInt(ring.versionAfter(last)),
      createdAt,
      updatedAt: this.#lastSuccess(ring, last, time) ?? createdAt,
    };
  }

  /** What an object made by a transaction shares with the others. Nothing changes it afterwards. */
  #created(kind: IdentityKind & ObjectView['kind'], index: number, transaction: number, time: number): ObjectView {
    const { at } = this.#activity.view(transaction, time);

    return { ...this.#blank(kind, index), createdAt: at, updatedAt: at };
  }

  /** Every node keeps an object unless something else is said. */
  #blank(kind: IdentityKind & ObjectView['kind'], index: number): ObjectView {
    return {
      id: idOf(kind, index),
      kind,
      version: 1n,
      owner: null,
      parent: null,
      copies: 0,
      holders: holdersOf(this.#seed, index, 0, this.#nodes),
      balance: null,
      createdAt: null,
      updatedAt: null,
      ...weighing(0),
    };
  }

  /** When a transaction last moved the content of an object. One that failed or was refused did not. */
  #lastSuccess(ring: Ring, last: number | null, time: number): Date | null {
    for (let number = last; number !== null && number >= 0; number -= ring.size) {
      const transaction = transactionAt(ring.group, number);
      const { outcome, at } = this.#activity.view(transaction, time);
      if (outcome.kind === 'succeeded') return at;
    }

    return null;
  }

  /** The arguments of a transaction that succeeded, `null` for any other and for one that is not decided. */
  #argsOf(transaction: number, time: number): string | null {
    if (transaction >= this.#activity.decidedAt(time)) return null;

    const { outcome, action } = this.#activity.view(transaction, time);

    return outcome.kind === 'succeeded' && action.kind === 'call' ? action.args : null;
  }

  #weigh(index: number): Pick<ObjectView, 'size' | 'deposit'> {
    return weighing(120 + pick(2_400, draw(this.#seed, purposes.object, index)));
  }
}

function weighing(size: number): Pick<ObjectView, 'size' | 'deposit'> {
  return { size, deposit: BigInt(size) * DEPOSIT_PER_BYTE };
}
