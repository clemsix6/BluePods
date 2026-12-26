import { UNITS_PER_COIN } from '../words/format.ts';
import { idOf } from './identity.ts';
import { draw, pick, purposes } from './random.ts';

export interface SampleNode {
  key: string;
  address: string;
  ownStake: bigint;
  delegatedStake: bigint;
  /** In whole coins. */
  weight: number;
  /** When it stopped signing, in milliseconds. */
  silentSince: number;
  /** Together, they choose the rounds it misses. */
  step: number;
  offset: number;
}

const NODE_COUNT = 54;
const MINUTE = 60_000;

/** Which nodes stopped, and how long before the network was built. */
const SILENCES = new Map([
  [4, 14 * MINUTE],
  [37, 2 * 24 * 60 * MINUTE],
]);

/** Out of each thousand rounds, how many a healthy node misses. */
const MISSED = 12;
const THOUSAND = 1_000;

/** The ranges set aside for documentation (RFC 5737): no real machine answers there. */
const RANGES = ['192.0.2', '198.51.100', '203.0.113'];

/** The nodes, by decreasing weight. */
export function buildNodes(seed: number, builtAt: number): SampleNode[] {
  return Array.from({ length: NODE_COUNT }, (_, index) => {
    const weight = Math.round(24_000_000 / (1 + index * 0.17) + 900_000 * draw(seed, purposes.node, index));
    const own = Math.round(weight * (0.1 + 0.4 * draw(seed, purposes.node, index, 1)));
    const silence = SILENCES.get(index);

    return {
      key: idOf('validator', index),
      address: `${RANGES[index % RANGES.length]}.${10 + index}:9000`,
      ownStake: BigInt(own) * UNITS_PER_COIN,
      delegatedStake: BigInt(weight - own) * UNITS_PER_COIN,
      weight,
      silentSince: silence === undefined ? Infinity : builtAt - silence,
      step: stepOf(pick(160, draw(seed, purposes.node, index, 2))),
      offset: pick(THOUSAND, draw(seed, purposes.node, index, 3)),
    };
  }).sort((a, b) => b.weight - a.weight);
}

/**
 * Without a common factor with a thousand, so that each thousand rounds holds as many misses, and large enough
 * for two misses never to follow each other.
 */
function stepOf(rank: number): number {
  return 100 + 10 * Math.floor(rank / 4) + [1, 3, 7, 9][rank % 4];
}

export function misses(node: SampleNode, round: number): boolean {
  return (round * node.step + node.offset) % THOUSAND < MISSED;
}

/** How many rounds of a stretch a node misses, both ends included. */
export function missedBetween(node: SampleNode, first: number, last: number): number {
  const length = Math.max(0, last - first + 1);
  const thousands = Math.floor(length / THOUSAND);
  let missed = thousands * MISSED;

  for (let round = first + thousands * THOUSAND; round <= last; round++) {
    if (misses(node, round)) missed++;
  }

  return missed;
}
