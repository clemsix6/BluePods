import { UNITS_PER_COIN } from '../words/format.ts';
import { idOf } from './identity.ts';
import { GROUP_SIZES, refusalOf, REFUSAL_PERIOD, transactionAt, type Group } from './pattern.ts';
import { draw, pick, purposes } from './random.ts';

// What exists since the birth of the network: keys, programs, and the objects that transactions keep changing.

export const SYSTEM_POD = idOf('pod', 0);

/** The keys of people, as opposed to those of nodes. */
export const PEOPLE = 200;

/** The nodes, by index, that also own a coin: a key can be several things at once. */
export const NODES_WITH_COINS = 3;

/** The first object holds the few that follow it. */
export const PARENT = 0;
export const CHILDREN = [1, 2, 3, 4, 5];

/**
 * A set of objects that the transactions of one group change in turn. The version of an object counts the times
 * it was changed: refused transactions do not count, failed ones do.
 */
export class Ring {
  readonly group: Group;
  readonly size: number;
  /** After this many transactions of the group, the same objects meet the same refusals. */
  readonly #period: number;
  /** For each transaction of a period, how many were refused so far on the same object, itself included. */
  readonly #refused: number[] = [];

  constructor(group: Group, size: number) {
    this.group = group;
    this.size = size;
    this.#period = leastCommonMultiple(GROUP_SIZES[group] * REFUSAL_PERIOD, size);

    for (let number = 0; number < this.#period; number++) {
      const refused = refusalOf(transactionAt(group, number)) === null ? 0 : 1;
      this.#refused.push((this.#refused[number - size] ?? 0) + refused);
    }
  }

  /** The object that a transaction of the group changes. */
  memberAt(number: number): number {
    return number % this.size;
  }

  /** The version of that object once the transaction is decided. */
  versionAfter(number: number): number {
    const periods = Math.floor(number / this.#period);
    const last = this.#period - this.size + (number % this.size);
    const refused = periods * this.#refused[last] + this.#refused[number % this.#period];

    return 2 + Math.floor(number / this.size) - refused;
  }

  /** The last transaction of the group that tried to change an object, among the first `count`. */
  lastChange(member: number, count: number): number | null {
    const turns = Math.floor((count - 1 - member) / this.size);

    return count > member ? turns * this.size + member : null;
  }
}

export const objects = new Ring('change', 400);
export const coins = new Ring('payment', 270);
export const delegations = new Ring('stake', 30);

/** On how many nodes an object is kept, zero for all of them. */
export function copiesOf(object: number): number {
  const tenth = object % 10;
  if (tenth === 9) return 0;

  return tenth === 8 ? 50 : 10;
}

/** The same, for the object that a creation makes. */
export function createdCopies(creation: number): number {
  return [10, 10, 50, 10, 0][creation % 5];
}

export function ownerOfObject(object: number): string {
  return idOf('key', 3 + ((object * 7) % (PEOPLE - 3)));
}

export function ownerOfCoin(coin: number): string {
  return coin < NODES_WITH_COINS ? idOf('validator', coin) : idOf('key', coin % PEOPLE);
}

/** The last two stake transactions of each hundred move what a node staked on itself. */
export function isOwnStake(rank: number): boolean {
  return rank >= 3;
}

export function ownerOfDelegation(delegation: number): string {
  const own = isOwnStake(delegation % GROUP_SIZES.stake);

  return own ? idOf('validator', delegation) : idOf('key', 20 + delegation);
}

/** Far more than any payment of the sample, so that a coin is never seen to pay what it does not hold. */
export function balanceOf(seed: number, coin: number): bigint {
  return BigInt(5_000 + pick(90_000, draw(seed, purposes.amount, coin, 1))) * UNITS_PER_COIN + 3_100n * BigInt(coin);
}

function leastCommonMultiple(a: number, b: number): number {
  let [high, low] = [a, b];
  while (low > 0) [high, low] = [low, high % low];

  return (a * b) / high;
}
