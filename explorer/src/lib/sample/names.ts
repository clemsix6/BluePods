import type { NameView } from '../chain/types.ts';
import { idOf } from './identity.ts';

export const DAY = 24 * 60 * 60_000;

/** After its end, how long a name can still be renewed by its owner alone. The next epoch then frees it. */
const RENEWAL = 30 * DAY;

export interface SampleName {
  name: string;
  object: number;
  owner: string;
  /** Days between the network being built and the end of the name. */
  left: number;
}

const list: [name: string, object: number, owner: number, left: number][] = [
  ['poker', 0, 0, 58],
  ['table7.poker', 1, 0, 58],
  ['lobby.poker', 2, 0, 41],
  ['harbor', 10, 1, 26],
  ['map.harbor', 11, 1, 26],
  ['tides.harbor', 12, 1, 33],
  ['quartz', 20, 2, 47],
  ['garden', 21, 2, 52],
  ['seeds.garden', 22, 2, 22],
  ['lantern', 23, 2, 39],
  ['compass', 13, 1, 6],
  ['old-mill', 24, 2, -5],
];

export const names: SampleName[] = list.map(([name, object, owner, left]) => ({
  name,
  object,
  owner: idOf('key', owner),
  left,
}));

/** Those that their owners keep renewing: the end of the others is near, or past, because nobody does. */
export const renewed = names.filter((name) => name.left >= 20);

/**
 * A name as the network knows it, `null` when anyone can take it. `time` is that of the network, and `epochAt`
 * gives the epoch of any such time.
 */
export function resolveName(
  name: string,
  builtAt: number,
  time: number,
  epochAt: (time: number) => bigint,
): NameView | null {
  const found = names.find((candidate) => candidate.name === name);
  if (found === undefined) return null;

  const endsAt = (Math.floor(builtAt / DAY) + found.left) * DAY;
  if (epochAt(time) > epochAt(endsAt + RENEWAL)) return null;

  return {
    name,
    object: time < endsAt ? idOf('object', found.object) : null,
    owner: found.owner,
    endsAt: new Date(endsAt),
  };
}
