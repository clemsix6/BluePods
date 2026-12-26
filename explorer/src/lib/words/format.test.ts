import { expect, test } from 'vitest';
import { ago, coins, count, day, inTime, percent, plain, plural, seconds, short } from './format.ts';

test('coins are exact to the last unit', () => {
  expect(coins(250_000_000n)).toBe('250');
  expect(coins(3_100n)).toBe('0.0031');
  expect(coins(9_007_199_254_740_993n)).toBe('9,007,199,254.740993');
  expect(coins(1n)).toBe('0.000001');
  expect(coins(0n)).toBe('0');
});

test('numbers are written by thousands, however large', () => {
  expect(count(4_182_958)).toBe('4,182,958');
  expect(count(18_446_744_073_709_551_615n)).toBe('18,446,744,073,709,551,615');
});

test('an identifier is shortened, a name is not', () => {
  expect(short('a41c' + '0'.repeat(56) + '7f02')).toBe('a41c…7f02');
  expect(short('harbor')).toBe('harbor');
});

test('a share below one never reads as the whole', () => {
  expect([1, 0.9997, 0.57, 0.082, 0.0004, 0].map(percent)).toEqual(['100%', '99.9%', '57%', '8.2%', '0%', '0%']);
});

test('how long ago', () => {
  expect([400, 12_400, 840_000, -500].map(ago)).toEqual(['now', '12 s ago', '14 min ago', 'now']);
  expect([999, 1_000, 59_999, 60_000].map(ago)).toEqual(['now', '1 s ago', '59 s ago', '1 min ago']);
  expect([2 * 3_600_000, 86_400_000, 5 * 86_400_000].map(ago)).toEqual(['2 h ago', '1 day ago', '5 days ago']);
});

test('short durations', () => {
  expect([1_240, 80, 420].map(seconds)).toEqual(['1.2 s', '0.1 s', '0.4 s']);
  expect(seconds(2_000)).toBe('2.0 s');
});

test('days to come', () => {
  expect([5 * 3_600_000, 26 * 86_400_000].map(inTime)).toEqual(['today', 'in 26 days']);
  expect([86_400_000, -5 * 86_400_000].map(inTime)).toEqual(['in 1 day', '5 days ago']);
});

test('a date is the same in every time zone', () => {
  expect(day(new Date('2027-01-09T23:59:59Z'))).toBe('Jan 9, 2027');
});

test('one thing and several', () => {
  expect([plural(1, 'day'), plural(30, 'day')]).toEqual(['1 day', '30 days']);
});

test('a text keeps its letters and loses what cannot be seen', () => {
  expect(plain('caf\u00e9 <b>\u202egnp\u0000\n')).toBe('café <b>gnp');
});
