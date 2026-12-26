import type { Action, Operation } from '../chain/types.ts';
import { UNITS_PER_COIN } from '../words/format.ts';
import {
  CHILDREN,
  coins,
  createdCopies,
  delegations,
  objects,
  ownerOfCoin,
  ownerOfDelegation,
  ownerOfObject,
  PARENT,
  PEOPLE,
} from './catalog.ts';
import { idOf } from './identity.ts';
import { names, renewed } from './names.ts';
import { byOtherProgram, GIVEN_RANK } from './outcomes.ts';
import { type Place, placeOf, refusalOf } from './pattern.ts';
import { draw, pick, purposes } from './random.ts';

/** What a transaction asks for, and who asks. */
export interface Request {
  action: Action;
  sender: string;
  /** The first object it modifies. */
  object: string | null;
  /** The program called, `null` when it declares operations. */
  pod: number | null;
}

/** What two programs that are not the network's own can be asked to do. */
const PROGRAMS = [
  { pod: 1, function: 'play' },
  { pod: 2, function: 'post' },
  { pod: 2, function: 'vote' },
];

/** The payments that gather coins into one, instead of sending some. */
export function isMerge(payment: number): boolean {
  return payment % 9 === 4;
}

/** A node gives the first bytes of the arguments only, in hexadecimal. */
const SHOWN = 2 * 64;

export function requestOf(seed: number, transaction: number, nodeCount: number): Request {
  const place = placeOf(transaction);
  const share = (part: number) => draw(seed, purposes.person, transaction, part);

  switch (place.group) {
    case 'change':
      return changeOf(transaction, place, share);
    case 'payment':
      return paymentOf(place, share);
    case 'creation':
      return creationOf(place, share);
    case 'name':
      return nameOf(transaction, place, share);
    case 'stake':
      return stakeOf(place, share, nodeCount);
  }
}

/** Draws the same share each time for the same part of a transaction. */
type Shares = (part: number) => number;

function changeOf(transaction: number, { rank, number }: Place, share: Shares): Request {
  const member = objects.memberAt(number);
  const object = idOf('object', member);
  const stranger = personOf(share(0));
  const owner = ownerOfObject(CHILDREN.includes(member) ? PARENT : member);

  if (byOtherProgram(rank)) {
    const program = PROGRAMS[(rank / 2) % PROGRAMS.length];
    return { ...call(program.function, u64(BigInt(number)), program.pod), sender: stranger, object };
  }

  const sender = refusalOf(transaction) === 'owner' ? stranger : owner;
  if (CHILDREN.includes(member)) {
    const target = { kind: 'object', id: idOf('object', PARENT) } as const;
    return { ...declare({ kind: 'reparent', object, target }), sender, object };
  }
  if (rank === GIVEN_RANK) {
    return { ...declare({ kind: 'reparent', object, target: { kind: 'key', id: owner } }), sender: stranger, object };
  }

  return { ...call('set_object', object + u64(BigInt(number))), sender, object };
}

function paymentOf({ number }: Place, share: Shares): Request {
  const coin = coins.memberAt(number);
  const paid = { sender: ownerOfCoin(coin), object: idOf('coin', coin) };
  if (isMerge(number)) return { ...call('merge'), ...paid };

  return { ...call('split', u64(amountOf(share(1))) + personOf(share(0))), ...paid };
}

function creationOf({ number }: Place, share: Shares): Request {
  const args = personOf(share(0)) + u16(createdCopies(number));

  return { ...call('create_object', args), sender: personOf(share(1)), object: null };
}

function nameOf(transaction: number, { rank, number }: Place, share: Shares): Request {
  const stranger = personOf(share(0));
  if (refusalOf(transaction) === 'operation') {
    const taken = names[pick(names.length, share(1))].name;
    const target = { kind: 'object', id: idOf('object', objects.memberAt(number)) } as const;
    return { ...declare({ kind: 'domain_register', name: taken, days: 30, target }), sender: stranger, object: null };
  }

  const { name, owner, object } = renewed[number % renewed.length];
  if (rank === 6) {
    const target = { kind: 'key', id: owner } as const;
    return { ...declare({ kind: 'domain_transfer', name, target }), sender: stranger, object: null };
  }
  if (rank >= 4) {
    const target = { kind: 'object', id: idOf('object', object) } as const;
    return { ...declare({ kind: 'domain_update', name, target }), sender: owner, object: null };
  }

  const count = rank === 3 ? 3 : 1;

  return { ...declare({ kind: 'domain_renew', name, days: 1 + rank }, count), sender: owner, object: null };
}

function stakeOf({ rank, number }: Place, share: Shares, nodeCount: number): Request {
  const member = delegations.memberAt(number);
  const amount = u64(amountOf(share(1)) * 10n);
  const node = idOf('validator', member % nodeCount);
  const calls = [
    call('delegate', node + amount),
    call('delegate', node + amount),
    call('undelegate', node),
    call('bond', amount),
    call('unbond', amount),
  ];

  return { ...calls[rank], sender: ownerOfDelegation(member), object: idOf('delegation', member) };
}

function call(name: string, args = '', pod = 0): Pick<Request, 'action' | 'pod'> {
  return { action: { kind: 'call', system: pod === 0, function: name, args: args.slice(0, SHOWN) }, pod };
}

function declare(details: Partial<Operation> & Pick<Operation, 'kind'>, count = 1): Pick<Request, 'action' | 'pod'> {
  const first = { object: null, target: null, name: null, days: null, ...details };

  return { action: { kind: 'operations', first, count }, pod: null };
}

function personOf(share: number): string {
  return idOf('key', pick(PEOPLE, share));
}

/** Mostly round amounts, as people send them. */
function amountOf(share: number): bigint {
  const round = [5, 10, 20, 25, 50, 100, 120, 250, 400, 1_200][pick(10, share)];
  const cents = (share * 1_000) % 1 < 0.2 ? 250_000n : 0n;

  return BigInt(round) * UNITS_PER_COIN + cents;
}

function u64(value: bigint): string {
  return littleEndian(value, 8);
}

function u16(value: number): string {
  return littleEndian(BigInt(value), 2);
}

/** A number as Borsh writes it. */
function littleEndian(value: bigint, size: number): string {
  const pairs = value.toString(16).padStart(2 * size, '0').match(/../g) ?? [];

  return pairs.reverse().join('');
}
