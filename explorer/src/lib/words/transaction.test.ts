import { expect, test } from 'vitest';
import type { Action, Operation, OperationKind, Outcome, Tx } from '../chain/types.ts';
import { describe, headline } from './transaction.ts';

const id = (start: string, end: string) => start + '0'.repeat(56) + end;
const sender = id('5e5e', '0005');
const object = id('0b0b', '0001');
const key = id('a41c', '7f02');
const node = id('90de', '0009');

const [S, O, K, N] = ['5e5e…0005', '0b0b…0001', 'a41c…7f02', '90de…0009'];

/** Numbers as Borsh writes them. */
function bytes(value: bigint, size: number): string {
  const pairs = value.toString(16).padStart(2 * size, '0').match(/../g) ?? [];
  return pairs.reverse().join('');
}

const u64 = (value: bigint) => bytes(value, 8);

function tx(action: Action, { of = object as string | null, outcome = { kind: 'succeeded' } as Outcome } = {}): Tx {
  return {
    hash: id('7be1', '40c2'),
    round: 1n,
    finalWith: 2n,
    at: new Date(0),
    sender,
    payer: sender,
    action,
    object: of,
    fee: 0n,
    outcome,
  };
}

const call = (name: string, args = '', system = true): Action => ({ kind: 'call', system, function: name, args });

const calls: [string, string, string[]][] = [
  ['split', u64(250_000_000n) + key, ['coins', 'Transfer', `250 to ${K}`, `250 sent to ${K}`, '250 not sent']],
  ['merge', '', ['coins', 'Coins merged', `into ${O}`, `Coins merged into ${O}`, 'Coins not merged']],
  [
    'create_object',
    key + bytes(10n, 2),
    ['created', 'Object created', `for ${K}, on 10 nodes`, `Object created for ${K}`, 'Object not created'],
  ],
  ['set_object', '', ['changed', 'Object changed', O, `${O} changed`, `${O} not changed`]],
  [
    'delegate',
    node + u64(5_000_000_000n),
    ['stake', 'Stake delegated', `5,000 to ${N}`, `5,000 staked behind ${N}`, '5,000 not staked'],
  ],
  [
    'undelegate',
    node,
    ['stake', 'Stake taken back', `from ${N}`, `Stake taken back from ${N}`, 'Stake not taken back'],
  ],
  [
    'bond',
    u64(5_000_000_000n),
    ['stake', 'Stake added', `5,000 to ${S}`, `5,000 added to the stake of ${S}`, '5,000 not added'],
  ],
  [
    'unbond',
    u64(5_000_000_000n),
    ['stake', 'Stake removed', `5,000 from ${S}`, `5,000 taken out of the stake of ${S}`, '5,000 not taken out'],
  ],
  ['register_validator', '', ['other', 'Node registered', S, `Node ${S} registered`, `Node ${S} not registered`]],
  [
    'deregister_validator',
    '',
    ['other', 'Node leaving', S, `Node ${S} asked to leave`, `Node ${S} did not ask to leave`],
  ],
];

test.each(calls)('a call to %s', (name, args, expected) => {
  expect(Object.values(describe(tx(call(name, args))))).toEqual(expected);
});

type Details = Partial<Omit<Operation, 'kind'>>;

const toKey: Details = { target: { kind: 'key', id: key } };
const toObject: Details = { target: { kind: 'object', id: key } };

const operations: [string, OperationKind, Details, string[]][] = [
  [
    'reparent to a key',
    'reparent',
    { object, ...toKey },
    ['changed', 'Object given', `${O} to ${K}`, `${O} given to ${K}`, `${O} not given`],
  ],
  [
    'reparent to an object',
    'reparent',
    { object, ...toObject },
    ['changed', 'Object moved', `${O} into ${K}`, `${O} moved into ${K}`, `${O} not moved`],
  ],
  ['delete', 'delete', { object }, ['changed', 'Object deleted', O, `${O} deleted`, `${O} not deleted`]],
  [
    'domain_register',
    'domain_register',
    { name: 'harbor', days: 30, ...toObject },
    ['names', 'Name registered', 'harbor, for 30 days', 'harbor registered for 30 days', 'harbor not registered'],
  ],
  [
    'domain_renew',
    'domain_renew',
    { name: 'harbor', days: 30 },
    ['names', 'Name renewed', 'harbor, for 30 more days', 'harbor renewed for 30 days', 'harbor not renewed'],
  ],
  [
    'domain_update',
    'domain_update',
    { name: 'harbor', ...toObject },
    ['names', 'Name redirected', `harbor, to ${K}`, `harbor now points to ${K}`, 'harbor not redirected'],
  ],
  [
    'domain_transfer',
    'domain_transfer',
    { name: 'harbor', ...toKey },
    ['names', 'Name given', `harbor to ${K}`, `harbor given to ${K}`, 'harbor not given'],
  ],
  [
    'domain_delete',
    'domain_delete',
    { name: 'harbor' },
    ['names', 'Name deleted', 'harbor', 'harbor deleted', 'harbor not deleted'],
  ],
];

function declared(kind: OperationKind, details: Details, count = 1): Action {
  return { kind: 'operations', first: { kind, object: null, target: null, name: null, days: null, ...details }, count };
}

test.each(operations)('%s', (_, kind, details, expected) => {
  expect(Object.values(describe(tx(declared(kind, details))))).toEqual(expected);
});

test('several operations say how many follow', () => {
  expect(describe(tx(declared('delete', { object }, 3))).detail).toBe(`${O}, and 2 more`);
});

test('an operation that a node only half describes still reads as a sentence', () => {
  expect(describe(tx(declared('reparent', {}))).done).toBe('an object given to a key');
  expect(describe(tx(declared('domain_register', { name: 'harbor' }))).done).toBe('harbor registered');
});

const transfer = u64(250_000_000n) + key;

test('a function of another pod is never read as a transfer', () => {
  expect(describe(tx(call('split', transfer, false)))).toEqual({
    family: 'changed',
    title: 'Object changed',
    detail: `${O}, by “split”`,
    done: `${O} changed by “split”`,
    undone: `${O} not changed`,
  });
});

test('a call that modifies nothing is a program called', () => {
  expect(describe(tx(call('play', transfer, false), { of: null }))).toEqual({
    family: 'other',
    title: 'Program called',
    detail: '“play”',
    done: '“play” called',
    undone: '“play” not called',
  });
});

test('bytes that are too short give neither an amount nor a recipient', () => {
  const short = tx(call('split', transfer.slice(0, 2 * 39)));

  expect(describe(short).family).toBe('changed');
  expect(JSON.stringify(describe(short))).not.toMatch(/250|a41c/);
});

test('an unknown function of the system pod is an ordinary call', () => {
  expect(describe(tx(call('constructor'))).detail).toBe(`${O}, by “constructor”`);
});

test('the largest amount is exact', () => {
  const most = 18_446_744_073_709_551_615n;
  expect(describe(tx(call('split', u64(most) + key))).detail).toBe(`18,446,744,073,709.551615 to ${K}`);
});

test('an object kept by every node says so', () => {
  expect(describe(tx(call('create_object', key + bytes(0n, 2)))).detail).toBe(`for ${K}, on every node`);
});

test('the name of a function is text, and is cut', () => {
  const name = `<img src=x>${'a'.repeat(200)}`;
  expect(describe(tx(call(name, '', false))).detail).toBe(`${O}, by “<img src=x>${'a'.repeat(13)}…”`);
});

test('a name is cut between two characters, never inside one', () => {
  expect(describe(tx(call('🂡'.repeat(30), '', false))).detail).toBe(`${O}, by “${'🂡'.repeat(24)}…”`);
});

test('the headline follows the outcome', () => {
  const ended = (outcome: Outcome) => headline(tx(call('split', transfer), { outcome }));

  expect(ended({ kind: 'succeeded' })).toBe(`250 sent to ${K}`);
  expect(ended({ kind: 'failed' })).toBe('250 not sent');
  expect(ended({ kind: 'refused', reason: 'fee' })).toBe('250 not sent');
  expect(ended({ kind: 'unknown', reason: 'asking' })).toBe('Transfer');
});
