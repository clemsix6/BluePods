import type { Tx } from '../chain/types.ts';
import { systemCalls } from './calls.ts';
import { plain, short } from './format.ts';
import { operations } from './operations.ts';

export type Family = 'coins' | 'changed' | 'created' | 'names' | 'stake' | 'other';

/** A transaction in words: what it is, on what, and how to say that it happened or that it did not. */
export interface TxWords {
  family: Family;
  title: string;
  detail: string;
  done: string;
  undone: string;
}

/** How much of the name of a function is shown, in characters. */
const NAME_LENGTH = 24;

/** What a transaction does. An amount and a recipient are only ever read from a call to the system pod. */
export function describe(tx: Tx): TxWords {
  const { action } = tx;
  if (action.kind === 'operations') return operations(action.first, action.count);

  const read = action.system ? systemCalls.get(action.function) : undefined;

  return read?.(tx, action.args) ?? otherCall(tx, action.function);
}

/** What a transaction did, or did not do. */
export function headline(tx: Tx): string {
  const words = describe(tx);

  switch (tx.outcome.kind) {
    case 'succeeded':
      return words.done;
    case 'failed':
    case 'refused':
      return words.undone;
    case 'unknown':
      return words.title;
  }
}

/** A call to another program, or one that cannot be read. */
function otherCall(tx: Tx, name: string): TxWords {
  const called = `“${cut(plain(name))}”`;
  if (tx.object === null) {
    return {
      family: 'other',
      title: 'Program called',
      detail: called,
      done: `${called} called`,
      undone: `${called} not called`,
    };
  }

  const object = short(tx.object);

  return {
    family: 'changed',
    title: 'Object changed',
    detail: `${object}, by ${called}`,
    done: `${object} changed by ${called}`,
    undone: `${object} not changed`,
  };
}

/** Counts whole characters, so that none is split in two. */
function cut(name: string): string {
  const characters = [...name];

  return characters.length > NAME_LENGTH ? `${characters.slice(0, NAME_LENGTH).join('')}…` : name;
}
