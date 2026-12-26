import { expect, test } from 'vitest';
import type { Status, Validator } from '../chain/types.ts';
import { silent, silentFor, standing } from './node.ts';

const MINUTE = 60_000;
const now = Date.parse('2026-12-26T12:00:00Z');

/** Three points of one minute and a hundred rounds each, the last one just over. */
const curve = [3, 2, 1].map((minutes) => ({
  at: new Date(now - minutes * MINUTE),
  rounds: 100,
  applied: 0,
  refused: 0,
  timeToFinal: null,
}));

const status = { since: 1n, decided: 1_000n, decidedAt: new Date(now), curve } as unknown as Status;

function node(lastSigned: bigint | null, inCommittee = true): Validator {
  return { lastSigned, inCommittee } as Validator;
}

test('ten decided rounds without a signature are fine, eleven are not', () => {
  expect(silent(node(1_002n), status)).toBe(false);
  expect(silent(node(990n), status)).toBe(false);
  expect(silent(node(989n), status)).toBe(true);
  expect(silent(node(null), status)).toBe(true);
});

test('a node that has not joined yet is not silent', () => {
  expect(silent(node(null, false), status)).toBe(false);
  expect(standing(node(null, false), status)).toBe('Joining');
  expect(standing(node(989n), status)).toBe('Silent');
  expect(standing(node(999n), status)).toBe('Active');
});

test('a node that has just started calls nobody silent', () => {
  const young = (remembered: bigint) => ({ ...status, since: status.decided - remembered + 1n });

  for (const remembered of [0n, 1n, 9n]) {
    expect(silent(node(null), young(remembered))).toBe(false);
    expect(standing(node(null), young(remembered))).toBe('Active');
  }
  expect(silent(node(null), young(10n))).toBe(true);
  expect(standing(node(null), young(10n))).toBe('Silent');
});

test('the length of a silence is read from the curve', () => {
  expect(silentFor(node(1_000n), status)).toBe(0);
  expect(silentFor(node(950n), status)).toBe(MINUTE / 2);
  expect(silentFor(node(850n), status)).toBe(1.5 * MINUTE);
});

test('a silence older than the curve has no length', () => {
  expect(silentFor(node(701n), status)).toBeLessThan(3 * MINUTE);
  expect(silentFor(node(700n), status)).toBeNull();
  expect(silentFor(node(1n), status)).toBeNull();
  expect(silentFor(node(null), status)).toBeNull();
});

test('while the network catches up, a silence is counted in its own time', () => {
  const hours = 2 * 60 * MINUTE;
  const late = {
    ...status,
    decidedAt: new Date(now - hours),
    curve: curve.map((point) => ({ ...point, at: new Date(point.at.getTime() - hours) })),
  };

  expect(silentFor(node(950n), late)).toBe(MINUTE / 2);
});
