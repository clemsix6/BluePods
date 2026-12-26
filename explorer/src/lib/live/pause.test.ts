// @vitest-environment jsdom
import { beforeEach, expect, test, vi } from 'vitest';
import type { Live } from './live.svelte.ts';
import { pause } from './pause.ts';

let element: HTMLElement;
let held: number;
let detach: () => void;

beforeEach(() => {
  document.body.innerHTML = '<button id="before"></button><div id="part"><a href="/a">a</a><a href="/b">b</a></div>';
  element = document.getElementById('part')!;
  held = 0;
  const live = { hold: () => held++, release: () => held-- } as unknown as Live;
  detach = pause(live)(element) as () => void;
});

/** jsdom does not know which kind of pointer an event comes from. */
function pointer(name: string, pointerType: string): void {
  element.dispatchEvent(Object.assign(new Event(name), { pointerType }));
}

const link = (index: number) => element.querySelectorAll('a')[index];

/** The browser decides whether the focus comes from the keyboard. */
function fromKeyboard(is: boolean): void {
  for (const one of element.querySelectorAll('a')) vi.spyOn(one, 'matches').mockReturnValue(is);
}

test('a mouse holds while it is over the element', () => {
  pointer('pointerenter', 'mouse');
  expect(held).toBe(1);
  pointer('pointerleave', 'mouse');
  expect(held).toBe(0);
});

test('a finger never holds', () => {
  pointer('pointerenter', 'touch');
  expect(held).toBe(0);
  pointer('pointerleave', 'touch');
  expect(held).toBe(0);
});

test('the keyboard holds while it is in the element, from one link to the next', () => {
  fromKeyboard(true);
  link(0).focus();
  expect(held).toBe(1);
  link(1).focus();
  expect(held).toBe(1);
  document.getElementById('before')!.focus();
  expect(held).toBe(0);
});

test('the focus that a click leaves behind does not hold', () => {
  fromKeyboard(false);
  link(0).focus();
  expect(held).toBe(0);
});

test('the mouse and the keyboard hold together, once', () => {
  fromKeyboard(true);
  pointer('pointerenter', 'mouse');
  link(0).focus();
  expect(held).toBe(1);
  pointer('pointerleave', 'mouse');
  expect(held).toBe(1);
  link(0).blur();
  expect(held).toBe(0);
});

test('an element that goes away lets go, once', () => {
  pointer('pointerenter', 'mouse');
  detach();
  expect(held).toBe(0);
  pointer('pointerleave', 'mouse');
  expect(held).toBe(0);
});
