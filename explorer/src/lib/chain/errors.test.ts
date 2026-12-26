import { expect, test } from 'vitest';
import { ChainError, codeOf } from './errors.ts';

test('an error of the network keeps its code', () => {
  const error = new ChainError('busy');

  expect(error).toBeInstanceOf(Error);
  expect(error.message).toBe('busy');
  expect(codeOf(error)).toBe('busy');
});

test('anything else is an internal error', () => {
  expect(codeOf(new TypeError('x is not a function'))).toBe('internal');
  expect(codeOf(undefined)).toBe('internal');
});
