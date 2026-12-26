import type { Status, Validator } from '../chain/types.ts';

/** Decided rounds a node can miss in a row, a slow vertex or two, before it is called silent. */
const MISSES_ALLOWED = 10n;

/**
 * Whether a node that should sign has stopped. One that has not joined the committee yet is not silent, and the
 * node that answers cannot tell before it remembers enough rounds itself.
 */
export function silent(validator: Validator, status: Status): boolean {
  if (!validator.inCommittee) return false;
  if (status.decided - status.since + 1n < MISSES_ALLOWED) return false;

  return validator.lastSigned === null || status.decided - validator.lastSigned > MISSES_ALLOWED;
}

/** The word that goes with a node. */
export function standing(validator: Validator, status: Status): 'Active' | 'Silent' | 'Joining' {
  if (!validator.inCommittee) return 'Joining';

  return silent(validator, status) ? 'Silent' : 'Active';
}

/**
 * How long ago a node last signed, in milliseconds of network time, read from the curve. `null` when that is
 * before the first point of the curve: all that can be said then is that it lasted longer.
 */
export function silentFor(validator: Validator, status: Status): number | null {
  if (validator.lastSigned === null || status.decidedAt === null) return null;

  let end = status.decidedAt.getTime();
  let missed = Number(status.decided - validator.lastSigned);
  if (missed <= 0) return 0;

  for (const point of status.curve.toReversed()) {
    const start = point.at.getTime();
    if (missed < point.rounds) {
      const signedAt = end - ((end - start) * missed) / point.rounds;
      return status.decidedAt.getTime() - signedAt;
    }

    missed -= point.rounds;
    end = start;
  }

  return null;
}
