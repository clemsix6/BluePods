import type { Tx } from '../chain/types.ts';
import { identifierAt, numberAt } from './borsh.ts';
import { coins, plural, short } from './format.ts';
import type { TxWords } from './transaction.ts';

/** `null` when the transaction does not hold what the sentence needs. */
type Reader = (tx: Tx, args: string) => TxWords | null;

/**
 * The calls to the system pod, by function. Looking a name up in a map, and not in an object, keeps a function
 * called `constructor` from finding something.
 */
export const systemCalls = new Map<string, Reader>([
  ['split', split],
  ['merge', merge],
  ['create_object', createObject],
  ['set_object', setObject],
  ['delegate', delegate],
  ['undelegate', undelegate],
  ['bond', bond],
  ['unbond', unbond],
  ['register_validator', registerValidator],
  ['deregister_validator', deregisterValidator],
]);

function amountAt(args: string, offset: number): string | null {
  const units = numberAt(args, offset, 8);

  return units === null ? null : coins(units);
}

function keyAt(args: string, offset: number): string | null {
  const key = identifierAt(args, offset);

  return key === null ? null : short(key);
}

function split(_: Tx, args: string): TxWords | null {
  const amount = amountAt(args, 0);
  const owner = keyAt(args, 8);
  if (amount === null || owner === null) return null;

  return {
    family: 'coins',
    title: 'Transfer',
    detail: `${amount} to ${owner}`,
    done: `${amount} sent to ${owner}`,
    undone: `${amount} not sent`,
  };
}

function merge(tx: Tx): TxWords | null {
  if (tx.object === null) return null;
  const coin = short(tx.object);

  return {
    family: 'coins',
    title: 'Coins merged',
    detail: `into ${coin}`,
    done: `Coins merged into ${coin}`,
    undone: 'Coins not merged',
  };
}

function createObject(_: Tx, args: string): TxWords | null {
  const owner = keyAt(args, 0);
  const copies = numberAt(args, 32, 2);
  if (owner === null || copies === null) return null;
  const nodes = copies === 0n ? 'every node' : plural(Number(copies), 'node');

  return {
    family: 'created',
    title: 'Object created',
    detail: `for ${owner}, on ${nodes}`,
    done: `Object created for ${owner}`,
    undone: 'Object not created',
  };
}

function setObject(tx: Tx): TxWords | null {
  if (tx.object === null) return null;
  const object = short(tx.object);

  return {
    family: 'changed',
    title: 'Object changed',
    detail: object,
    done: `${object} changed`,
    undone: `${object} not changed`,
  };
}

function delegate(_: Tx, args: string): TxWords | null {
  const node = keyAt(args, 0);
  const amount = amountAt(args, 32);
  if (node === null || amount === null) return null;

  return {
    family: 'stake',
    title: 'Stake delegated',
    detail: `${amount} to ${node}`,
    done: `${amount} staked behind ${node}`,
    undone: `${amount} not staked`,
  };
}

function undelegate(_: Tx, args: string): TxWords | null {
  const node = keyAt(args, 0);
  if (node === null) return null;

  return {
    family: 'stake',
    title: 'Stake taken back',
    detail: `from ${node}`,
    done: `Stake taken back from ${node}`,
    undone: 'Stake not taken back',
  };
}

function bond(tx: Tx, args: string): TxWords | null {
  const amount = amountAt(args, 0);
  if (amount === null) return null;
  const sender = short(tx.sender);

  return {
    family: 'stake',
    title: 'Stake added',
    detail: `${amount} to ${sender}`,
    done: `${amount} added to the stake of ${sender}`,
    undone: `${amount} not added`,
  };
}

function unbond(tx: Tx, args: string): TxWords | null {
  const amount = amountAt(args, 0);
  if (amount === null) return null;
  const sender = short(tx.sender);

  return {
    family: 'stake',
    title: 'Stake removed',
    detail: `${amount} from ${sender}`,
    done: `${amount} taken out of the stake of ${sender}`,
    undone: `${amount} not taken out`,
  };
}

function registerValidator(tx: Tx): TxWords {
  const node = short(tx.sender);

  return {
    family: 'other',
    title: 'Node registered',
    detail: node,
    done: `Node ${node} registered`,
    undone: `Node ${node} not registered`,
  };
}

function deregisterValidator(tx: Tx): TxWords {
  const node = short(tx.sender);

  return {
    family: 'other',
    title: 'Node leaving',
    detail: node,
    done: `Node ${node} asked to leave`,
    undone: `Node ${node} did not ask to leave`,
  };
}
