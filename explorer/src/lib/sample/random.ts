/**
 * A number from 0 to 1, always the same for the same arguments. Nothing in the sample keeps a generator going:
 * any round and any transaction can then be drawn alone, in any order.
 */
export function draw(seed: number, purpose: number, index: number, part = 0): number {
  return drawer(seed, purpose, index)(part);
}

/** The same numbers, when many parts of one thing are drawn. */
export function drawer(seed: number, purpose: number, index: number): (part: number) => number {
  let state = mix(seed ^ Math.imul(purpose + 1, 0x9e3779b1));
  state = mix(state ^ (index >>> 0));
  state = mix(state ^ Math.floor(index / 2 ** 32));

  return (part) => (mix(state ^ Math.imul(part + 1, 0x85ebca6b)) >>> 0) / 2 ** 32;
}

/** A whole number from 0 to `below`, excluded. */
export function pick(below: number, share: number): number {
  return Math.floor(share * below);
}

/** Spreads every bit of a 32-bit number over all the others. */
export function mix(value: number): number {
  let state = value | 0;
  state = Math.imul(state ^ (state >>> 16), 0x45d9f3b);
  state = Math.imul(state ^ (state >>> 15), 0x119de1f3);

  return state ^ (state >>> 16);
}

/** What each draw is for, so that two of them never follow each other. */
export const purposes = {
  pace: 1,
  traffic: 2,
  skipped: 3,
  arrival: 4,
  late: 5,
  copies: 6,
  producer: 7,
  person: 8,
  amount: 9,
  object: 10,
  holders: 11,
  node: 12,
} as const;
