import type { Operation } from '../chain/types.ts';
import { plain, plural, short } from './format.ts';
import type { TxWords } from './transaction.ts';

/** Declared operations: the first one in words, and how many follow. */
export function operations(first: Operation, count: number): TxWords {
  const words = operation(first);

  return count > 1 ? { ...words, detail: `${words.detail}, and ${count - 1} more` } : words;
}

function operation(op: Operation): TxWords {
  switch (op.kind) {
    case 'reparent':
      return op.target?.kind === 'object' ? moved(op) : given(op);
    case 'delete':
      return deleted(op);
    case 'domain_register':
      return nameRegistered(op);
    case 'domain_renew':
      return nameRenewed(op);
    case 'domain_update':
      return nameRedirected(op);
    case 'domain_transfer':
      return nameGiven(op);
    case 'domain_delete':
      return nameDeleted(op);
  }
}

// What a node leaves out is named by what it is, so that the sentence still holds.
const objectOf = (op: Operation) => short(op.object ?? 'an object');
const nameOf = (op: Operation) => plain(op.name ?? 'a name');
const targetOf = (op: Operation, otherwise: string) => short(op.target?.id ?? otherwise);

function given(op: Operation): TxWords {
  const object = objectOf(op);
  const key = targetOf(op, 'a key');

  return {
    family: 'changed',
    title: 'Object given',
    detail: `${object} to ${key}`,
    done: `${object} given to ${key}`,
    undone: `${object} not given`,
  };
}

function moved(op: Operation): TxWords {
  const object = objectOf(op);
  const parent = targetOf(op, 'an object');

  return {
    family: 'changed',
    title: 'Object moved',
    detail: `${object} into ${parent}`,
    done: `${object} moved into ${parent}`,
    undone: `${object} not moved`,
  };
}

function deleted(op: Operation): TxWords {
  const object = objectOf(op);

  return {
    family: 'changed',
    title: 'Object deleted',
    detail: object,
    done: `${object} deleted`,
    undone: `${object} not deleted`,
  };
}

function nameRegistered(op: Operation): TxWords {
  const name = nameOf(op);

  return {
    family: 'names',
    title: 'Name registered',
    detail: op.days === null ? name : `${name}, for ${plural(op.days, 'day')}`,
    done: op.days === null ? `${name} registered` : `${name} registered for ${plural(op.days, 'day')}`,
    undone: `${name} not registered`,
  };
}

function nameRenewed(op: Operation): TxWords {
  const name = nameOf(op);

  return {
    family: 'names',
    title: 'Name renewed',
    detail: op.days === null ? name : `${name}, for ${plural(op.days, 'more day')}`,
    done: op.days === null ? `${name} renewed` : `${name} renewed for ${plural(op.days, 'day')}`,
    undone: `${name} not renewed`,
  };
}

function nameRedirected(op: Operation): TxWords {
  const name = nameOf(op);
  const object = targetOf(op, 'an object');

  return {
    family: 'names',
    title: 'Name redirected',
    detail: `${name}, to ${object}`,
    done: `${name} now points to ${object}`,
    undone: `${name} not redirected`,
  };
}

function nameGiven(op: Operation): TxWords {
  const name = nameOf(op);
  const key = targetOf(op, 'a key');

  return {
    family: 'names',
    title: 'Name given',
    detail: `${name} to ${key}`,
    done: `${name} given to ${key}`,
    undone: `${name} not given`,
  };
}

function nameDeleted(op: Operation): TxWords {
  const name = nameOf(op);

  return {
    family: 'names',
    title: 'Name deleted',
    detail: name,
    done: `${name} deleted`,
    undone: `${name} not deleted`,
  };
}
