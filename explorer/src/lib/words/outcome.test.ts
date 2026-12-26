import { expect, test } from 'vitest';
import type { Outcome } from '../chain/types.ts';
import { checked, tell } from './outcome.ts';

const table: [Outcome, string, string, string][] = [
  [{ kind: 'succeeded' }, 'Succeeded', 'good', 'What it did can never be undone.'],
  [{ kind: 'failed' }, 'Failed', 'bad', 'The program stopped, so nothing changed. The fee was kept.'],
  [{ kind: 'refused', reason: 'conflict' }, 'Rejected', 'bad', 'Something else changed the same object first.'],
  [{ kind: 'refused', reason: 'fee' }, 'Rejected', 'bad', 'The coin that had to pay the fee could not.'],
  [{ kind: 'refused', reason: 'owner' }, 'Rejected', 'bad', 'It tried to change something its sender does not own.'],
  [
    { kind: 'refused', reason: 'operation' },
    'Rejected',
    'bad',
    'The rules of the network do not allow it, for example when a name is already taken.',
  ],
  [{ kind: 'refused', reason: 'registration' }, 'Rejected', 'bad', 'The network did not accept this node.'],
  [{ kind: 'refused', reason: 'stake' }, 'Rejected', 'bad', 'The network did not accept this move of stake.'],
  [{ kind: 'unknown', reason: 'asking' }, 'Checking', 'plain', 'The nodes that keep this object are being asked.'],
  [{ kind: 'unknown', reason: 'silent' }, 'Not known', 'plain', 'Too few of the nodes that keep this object answered.'],
  [{ kind: 'unknown', reason: 'disagree' }, 'Not known', 'plain', 'The nodes that keep this object do not agree.'],
  [{ kind: 'unknown', reason: 'forgotten' }, 'Not known', 'plain', 'This node no longer remembers how it ended.'],
];

test.each(table)('%o', (outcome, word, tone, sentence) => {
  expect(tell(outcome)).toEqual({ word, tone, sentence });
});

test('no two outcomes share a sentence', () => {
  expect(new Set(table.map(([outcome]) => tell(outcome).sentence)).size).toBe(table.length);
});

test('what an answer rests on', () => {
  expect(checked('proved')).toBe('Proved by the network');
  expect(checked('signed')).toBe('Signed by the nodes that keep it');
  expect(checked('told')).toBe('Told by one node');
});
