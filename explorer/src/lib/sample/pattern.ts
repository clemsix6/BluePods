import type { Refusal } from '../chain/types.ts';

// What each transaction is follows a pattern of one hundred that repeats for ever. How many transactions of one
// group come before any other is then a lookup, and so is how many were refused.

/** Transactions of a group are numbered from the birth of the network. */
export type Group = 'change' | 'payment' | 'creation' | 'name' | 'stake';

/** Where a transaction stands in its group. */
export interface Place {
  group: Group;
  /** From the birth of the network. */
  number: number;
  /** In its hundred. */
  rank: number;
}

const HUNDRED = 100;

/** How many transactions of each hundred belong to each group. */
export const GROUP_SIZES: Record<Group, number> = { change: 46, payment: 27, creation: 14, name: 8, stake: 5 };

/** Without a common factor with a hundred: it spreads each group over the whole hundred. */
const SPREAD = 37;

/** The groups by slot, and the slots of each group in order. */
const groups = spread();
const slots = slotsByGroup(groups);
const ranks = groups.map((group, slot) => slots[group].indexOf(slot));

/** The reasons for a refusal, taken in turn, with the transactions that can meet each of them. */
const REFUSALS: [Refusal, number[]][] = [
  ['conflict', [slots.payment[3], slots.change[7]]],
  ['owner', [slots.change[13]]],
  ['operation', [slots.name[0]]],
  ['stake', [slots.stake[0]]],
  ['fee', [slots.payment[9], slots.creation[5]]],
];
const REFUSED_PER_HUNDRED = 2;

/** After this many hundreds, the same transactions are refused for the same reasons. */
export const REFUSAL_PERIOD = 5;

export function placeOf(transaction: number): Place {
  const slot = transaction % HUNDRED;
  const group = groups[slot];
  const rank = ranks[slot];

  return { group, rank, number: Math.floor(transaction / HUNDRED) * GROUP_SIZES[group] + rank };
}

/** The transaction that holds a place in a group. */
export function transactionAt(group: Group, number: number): number {
  const size = GROUP_SIZES[group];

  return Math.floor(number / size) * HUNDRED + slots[group][number % size];
}

/** How many transactions of a group come before another transaction. */
export function countBefore(group: Group, transaction: number): number {
  const slot = transaction % HUNDRED;
  const inHundred = slots[group].filter((own) => own < slot).length;

  return Math.floor(transaction / HUNDRED) * GROUP_SIZES[group] + inHundred;
}

export function refusalOf(transaction: number): Refusal | null {
  const slot = transaction % HUNDRED;

  return refusalsIn(Math.floor(transaction / HUNDRED)).find((refusal) => refusal.slot === slot)?.reason ?? null;
}

/** How many transactions were refused before another one. */
export function refusedBefore(transaction: number): number {
  const hundred = Math.floor(transaction / HUNDRED);
  const inHundred = refusalsIn(hundred).filter((refusal) => refusal.slot < transaction % HUNDRED).length;

  return hundred * REFUSED_PER_HUNDRED + inHundred;
}

function refusalsIn(hundred: number): { slot: number; reason: Refusal }[] {
  return Array.from({ length: REFUSED_PER_HUNDRED }, (_, index) => {
    const turn = hundred * REFUSED_PER_HUNDRED + index;
    const [reason, candidates] = REFUSALS[turn % REFUSALS.length];

    return { reason, slot: candidates[Math.floor(turn / REFUSALS.length) % candidates.length] };
  });
}

function spread(): Group[] {
  const blocks = (Object.keys(GROUP_SIZES) as Group[]).flatMap((group) => Array<Group>(GROUP_SIZES[group]).fill(group));

  return blocks.map((_, slot) => blocks[(slot * SPREAD) % HUNDRED]);
}

function slotsByGroup(groups: Group[]): Record<Group, number[]> {
  const result: Record<Group, number[]> = { change: [], payment: [], creation: [], name: [], stake: [] };
  groups.forEach((group, slot) => result[group].push(slot));

  return result;
}
