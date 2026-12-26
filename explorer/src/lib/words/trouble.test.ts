import { expect, test } from 'vitest';
import { interrupted, trouble } from './trouble.ts';

test('the line at the top of the page', () => {
  expect(interrupted('unreachable')).toBe('Live updates stopped. Trying again.');
  expect(interrupted(null)).toBe('Live updates stopped. Trying again.');
  expect(interrupted('other_version')).toBe('This page is out of date. Reload it.');
  expect(interrupted('other_network')).toBe('This node belongs to another network.');
});

test('what stands in place of an answer', () => {
  expect(trouble('unreachable').title).toBe('The network cannot be reached');
  expect(trouble('busy').title).toBe('This node is busy');
  expect(trouble('internal')).toEqual({ title: 'The network did not answer', sentence: 'Trying again by itself.' });
  expect(trouble('other_version').sentence).toBe('Reload it.');
});
