import type { Round } from '../chain/types.ts';

/** The rounds that started during one second, on the clock of the node. */
export interface Second {
  /** Since 1970. */
  second: number;
  rounds: number;
  /** The newest of them. */
  last: bigint | null;
  /** Of its rounds that are final, from 0 to 1. */
  share: number;
  /** Transactions applied by those that are final, `null` until one of them is. */
  applied: number | null;
  /** `unknown` is not the same as empty: the rounds of that second have not been asked yet. */
  state: 'unknown' | 'now' | 'confirming' | 'final';
}

/** What the second in progress never exceeds: it is not over, so it is never shown full. */
const MOST_IN_PROGRESS = 0.92;

/** When the first vertex of a round arrived, in milliseconds, `null` when the node does not know. */
export function startOf(round: Round): number | null {
  return round.vertices[0]?.receivedAt?.getTime() ?? null;
}

/**
 * The last `count` seconds, oldest first. `at` is the clock of the node, and `since` the moment from which all
 * rounds are known, both in milliseconds.
 */
export function bySecond(rounds: Round[], since: number, at: number, count: number): Second[] {
  const current = Math.floor(at / 1_000);
  const groups = groupBySecond(rounds);

  return Array.from({ length: count }, (_, index) => {
    const second = current - count + 1 + index;
    if (second * 1_000 < since) return unknown(second);

    const group = groups.get(second) ?? [];

    return second === current ? inProgress(second, group, groups.get(second - 1) ?? []) : over(second, group);
  });
}

function groupBySecond(rounds: Round[]): Map<number, Round[]> {
  const groups = new Map<number, Round[]>();

  for (const round of rounds) {
    const start = startOf(round);
    if (start === null) continue;

    const second = Math.floor(start / 1_000);
    const group = groups.get(second);
    if (group === undefined) groups.set(second, [round]);
    else group.push(round);
  }

  return groups;
}

function unknown(second: number): Second {
  return { second, rounds: 0, last: null, share: 0, applied: null, state: 'unknown' };
}

/** How many rounds this second will hold is not known, so the one before stands for it. */
function inProgress(second: number, group: Round[], before: Round[]): Second {
  const expected = Math.max(before.length, group.length, 1);
  const share = Math.min(MOST_IN_PROGRESS, finalOf(group).length / expected);

  return { ...counted(second, group), share, state: 'now' };
}

/** A second without a round has nothing left to wait for. */
function over(second: number, group: Round[]): Second {
  const share = group.length === 0 ? 1 : finalOf(group).length / group.length;

  return { ...counted(second, group), share, state: share === 1 ? 'final' : 'confirming' };
}

function counted(second: number, group: Round[]): Pick<Second, 'second' | 'rounds' | 'last' | 'applied'> {
  const final = finalOf(group);

  return {
    second,
    rounds: group.length,
    last: group.reduce<bigint | null>((last, { number }) => (last === null || number > last ? number : last), null),
    applied: final.length === 0 ? null : final.reduce((sum, round) => sum + (round.applied ?? 0), 0),
  };
}

function finalOf(group: Round[]): Round[] {
  return group.filter((round) => round.finalWith !== null);
}
