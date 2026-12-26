import { mix } from './random.ts';

// An identifier says by itself what it is: this is what lets any address be opened directly. Its first twelve
// characters hold the kind and the index, scrambled by a multiplication that can be undone. The others are drawn
// from them, so an identifier nobody gave is known to be nothing.

const KINDS = ['key', 'validator', 'pod', 'object', 'coin', 'delegation', 'transaction', 'vertex'] as const;

export type IdentityKind = (typeof KINDS)[number];

const HEAD_LENGTH = 12;
const TAIL_WORDS = 7;
const MODULUS = 2n ** 48n;
const KIND_VALUES = 16n;

/** Odd, so that the multiplication modulo a power of two can be undone. */
const FACTOR = 0x9e37_79b9_7f4bn;
const INVERSE = inverse(FACTOR);

/** The last index an identifier can hold. */
export const LAST_INDEX = Number(MODULUS / KIND_VALUES - 1n);

export function idOf(kind: IdentityKind, index: number): string {
  // Kinds count from one: zero would stay zero through the multiplication.
  const plain = BigInt(index) * KIND_VALUES + BigInt(KINDS.indexOf(kind) + 1);

  return complete(((plain * FACTOR) % MODULUS).toString(16).padStart(HEAD_LENGTH, '0'));
}

/** What an identifier stands for, `null` when the sample never gave it. */
export function whatIs(id: string): { kind: IdentityKind; index: number } | null {
  if (!/^[0-9a-f]{64}$/.test(id)) return null;

  const head = id.slice(0, HEAD_LENGTH);
  if (complete(head) !== id) return null;

  const plain = (BigInt(`0x${head}`) * INVERSE) % MODULUS;
  const kind = KINDS[Number(plain % KIND_VALUES) - 1];

  return kind === undefined ? null : { kind, index: Number(plain / KIND_VALUES) };
}

function complete(head: string): string {
  let state = mix(parseInt(head.slice(0, 6), 16)) ^ parseInt(head.slice(6), 16);
  let id = head;

  for (let word = 0; word < TAIL_WORDS; word++) {
    state = mix(state + 0x9e3779b9);
    id += (state >>> 0).toString(16).padStart(8, '0');
  }

  return id.slice(0, 64);
}

/** Each step doubles the number of right bits, from the three that any odd number already has. */
function inverse(odd: bigint): bigint {
  let result = odd;
  for (let bits = 3; bits < 48; bits *= 2) {
    result = BigInt.asUintN(48, result * (2n - odd * result));
  }

  return result;
}
