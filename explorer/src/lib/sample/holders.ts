import type { SampleNode } from './nodes.ts';
import { draw, pick, purposes } from './random.ts';

/** The share of the holders of an object that has to sign for it. */
const QUORUM = 0.67;

/** The nodes that must keep an object, all of them when it has no fixed number of copies. */
export function holdersOf(seed: number, object: number, copies: number, nodes: SampleNode[]): string[] {
  if (copies === 0) return nodes.map((node) => node.key);

  const first = pick(nodes.length, draw(seed, purposes.holders, object));

  // Seven shares no factor with the number of nodes, so the steps meet each node once.
  return Array.from({ length: Math.min(copies, nodes.length) }, (_, index) => {
    return nodes[(first + 7 * index) % nodes.length].key;
  });
}

export function quorumOf(copies: number): number {
  return Math.ceil(copies * QUORUM);
}
