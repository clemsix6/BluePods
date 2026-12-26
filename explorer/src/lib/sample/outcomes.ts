import type { Outcome } from '../chain/types.ts';
import { CHILDREN, copiesOf, objects } from './catalog.ts';
import { GROUP_SIZES, placeOf, refusalOf, transactionAt } from './pattern.ts';

const HUNDRED = 100;

/** How long the nodes that keep an object take to say how a transaction ended, in milliseconds. */
export const ANSWER_TIME = 800;

/** The change by another program that fails in each hundred, and the first that can be asked about. */
const FAILED_RANK = 20;
const ASKED_FROM = 30;

/** The change, always the same in its hundred, that gives an object to someone. */
export const GIVEN_RANK = 11;

/** Changes of an even rank call another program, the others the system pod. */
export function byOtherProgram(rank: number): boolean {
  return rank % 2 === 0;
}

/** Whether a change of the system group is a declared operation, which every node applies. */
export function isDeclared(rank: number, object: number): boolean {
  return !byOtherProgram(rank) && (rank === GIVEN_RANK || CHILDREN.includes(object));
}

/** How a decided transaction ended, `age` milliseconds after it was final. */
export function outcomeOf(transaction: number, age: number): Outcome {
  const reason = refusalOf(transaction);
  if (reason !== null) return { kind: 'refused', reason };

  const hundred = Math.floor(transaction / HUNDRED);
  const place = placeOf(transaction);
  if (place.group === 'change' && place.rank === FAILED_RANK) return { kind: 'failed' };
  if (askedIn(hundred) !== transaction) return { kind: 'succeeded' };
  if (age < ANSWER_TIME) return { kind: 'unknown', reason: 'asking' };

  return answered(hundred);
}

/** What remains of an outcome once the details are forgotten. */
export function outcomeForgotten(transaction: number): Outcome {
  const reason = refusalOf(transaction);
  if (reason !== null) return { kind: 'refused', reason };

  return isEntrusted(transaction) ? { kind: 'unknown', reason: 'forgotten' } : { kind: 'succeeded' };
}

/** The transactions asked about, from one transaction to another, excluded. */
export function askedBetween(first: number, end: number): number[] {
  const asked: number[] = [];

  for (let hundred = Math.floor(first / HUNDRED); hundred * HUNDRED < end; hundred++) {
    const transaction = askedIn(hundred);
    if (transaction !== null && transaction >= first && transaction < end) asked.push(transaction);
  }

  return asked;
}

/** Once in ten the nodes do not answer, once in ten they do not agree. */
function answered(hundred: number): Outcome {
  if (hundred % 10 === 3) return { kind: 'unknown', reason: 'silent' };
  if (hundred % 10 === 7) return { kind: 'unknown', reason: 'disagree' };

  return { kind: 'succeeded' };
}

/** The one transaction of a hundred that only the nodes that keep its object can tell about. */
function askedIn(hundred: number): number | null {
  for (let rank = ASKED_FROM; rank < GROUP_SIZES.change; rank++) {
    const transaction = transactionAt('change', hundred * GROUP_SIZES.change + rank);
    if (isEntrusted(transaction)) return transaction;
  }

  return null;
}

/** Whether only the nodes that keep its object ran a transaction. */
function isEntrusted(transaction: number): boolean {
  const { group, rank, number } = placeOf(transaction);
  if (group !== 'change') return false;

  const object = objects.memberAt(number);

  return copiesOf(object) > 0 && !isDeclared(rank, object);
}
