import { expect, test } from 'vitest';
import { idOf, type IdentityKind, LAST_INDEX, whatIs } from './identity.ts';

const kinds: IdentityKind[] = ['key', 'validator', 'pod', 'object', 'coin', 'delegation', 'transaction', 'vertex'];

test.each(kinds)('an identifier of kind %s says what it is', (kind) => {
  for (const index of [0, 1, 12_345, LAST_INDEX]) {
    expect(idOf(kind, index)).toMatch(/^[0-9a-f]{64}$/);
    expect(whatIs(idOf(kind, index))).toEqual({ kind, index });
  }
});

test('a changed character makes it nothing', () => {
  const id = idOf('object', 7);

  for (let place = 0; place < id.length; place++) {
    const other = id[place] === '0' ? '1' : '0';
    expect(whatIs(id.slice(0, place) + other + id.slice(place + 1))).toBeNull();
  }
});

test('anything else is nothing', () => {
  expect(whatIs('harbor')).toBeNull();
  expect(whatIs('')).toBeNull();
  expect(whatIs('0'.repeat(64))).toBeNull();
});

test('neighbours look nothing like each other', () => {
  const starts = Array.from({ length: 1_000 }, (_, index) => idOf('validator', index).slice(0, 4));
  expect(new Set(starts).size).toBeGreaterThan(950);
});
