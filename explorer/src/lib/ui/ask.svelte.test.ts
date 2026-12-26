// @vitest-environment jsdom
import { createRawSnippet, flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ChainError } from '../chain/errors.ts';
import type { Answer } from '../chain/types.ts';
import Ask from './Ask.svelte';

let hidden = false;
let page: Record<string, unknown> | null = null;

beforeEach(() => {
  vi.useFakeTimers();
  hidden = false;
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
});
afterEach(() => {
  if (page !== null) void unmount(page);
  page = null;
  vi.restoreAllMocks();
  vi.useRealTimers();
});

const told = (value: string | null): Answer<string | null> => ({ value, trust: 'told', round: 1n });

const children = createRawSnippet<[Answer<string | null>]>((answer) => ({
  render: () => '<p class="answer"></p>',
  setup: (element) => {
    $effect(() => {
      element.textContent = answer().value;
    });
  },
}));
const none = createRawSnippet(() => ({ render: () => '<p class="none">nothing</p>' }));

/** Shows a question on a page. */
function show(ask: () => Promise<Answer<string | null>>, options: { again?: () => number | null } = {}): void {
  page = mount(Ask<string | null>, { target: document.body, props: { ask, children, none, ...options } });
  flushSync();
}

/** Lets time pass, with what it brings to the page. */
async function pass(ms = 0): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms);
  flushSync();
}

async function setHidden(value: boolean): Promise<void> {
  hidden = value;
  document.dispatchEvent(new Event('visibilitychange'));
  await pass();
}

const text = (selector: string) => document.querySelector(selector)?.textContent ?? null;
const waiting = () => document.querySelector('[aria-busy]') !== null;

/** Questions whose answers are given by hand, in any order. */
function questions() {
  const asked: PromiseWithResolvers<Answer<string | null>>[] = [];
  const ask = () => {
    asked.push(Promise.withResolvers());
    return asked[asked.length - 1].promise;
  };

  return { asked, ask };
}

test('it waits, then shows the answer', async () => {
  const { asked, ask } = questions();
  show(ask);
  expect([waiting(), text('.answer')]).toEqual([true, null]);

  asked[0].resolve(told('one'));
  await pass();
  expect([waiting(), text('.answer')]).toEqual([false, 'one']);
});

test('it says when there is nothing', async () => {
  show(async () => told(null));
  await pass();
  expect([text('.none'), text('.answer'), waiting()]).toEqual(['nothing', null, false]);
});

test('after an error it says so, and tries again by itself, later each time', async () => {
  let attempts = 0;
  show(async () => {
    attempts++;
    if (attempts < 4) throw new ChainError('unreachable');
    return told('at last');
  });
  await pass();
  expect(document.body.textContent).toContain('The network cannot be reached');

  await pass(999);
  expect(attempts).toBe(1);
  await pass(1);
  expect(attempts).toBe(2);
  await pass(2_000);
  expect(attempts).toBe(3);
  await pass(3_999);
  expect(attempts).toBe(3);
  await pass(1);
  expect([text('.answer'), text('button')]).toEqual(['at last', null]);
});

test('the button does not wait', async () => {
  let reachable = false;
  show(async () => {
    if (!reachable) throw new ChainError('busy');
    return told('here');
  });
  await pass();

  reachable = true;
  document.querySelector('button')!.click();
  await pass();
  expect(text('.answer')).toBe('here');
});

test('an answer to a former question is dropped', async () => {
  const { asked, ask } = questions();
  let subject = $state('a');
  const subjects: string[] = [];
  show(() => {
    subjects.push(subject);
    return ask();
  });

  subject = 'b';
  flushSync();
  asked[1].resolve(told('about b'));
  await pass();
  asked[0].resolve(told('about a'));
  await pass();

  expect(subjects).toEqual(['a', 'b']);
  expect(text('.answer')).toBe('about b');
});

test('another question hides the answer to the former one', async () => {
  const { asked, ask } = questions();
  let subject = $state('a');
  show(() => {
    void subject;
    return ask();
  });
  asked[0].resolve(told('about a'));
  await pass();

  subject = 'b';
  flushSync();
  expect([text('.answer'), waiting()]).toEqual([null, true]);
});

test('it asks again after the delay, and keeps the answer meanwhile', async () => {
  let count = 0;
  show(async () => told(String(++count)), { again: () => (count < 3 ? 500 : null) });
  await pass();
  expect(text('.answer')).toBe('1');
  await pass(500);
  expect(text('.answer')).toBe('2');
  await pass(500);
  expect(text('.answer')).toBe('3');
  await pass(60_000);
  expect(count).toBe(3);
});

test('an answer stays when the next one does not come', async () => {
  let count = 0;
  show(
    async () => {
      if (++count > 1) throw new ChainError('unreachable');
      return told('first');
    },
    { again: () => 500 },
  );
  await pass(500);
  expect(text('.answer')).toBe('first');
  expect(document.body.textContent).toContain('The network cannot be reached');
});

test('a hidden page asks nothing', async () => {
  let count = 0;
  hidden = true;
  show(async () => told(String(++count)), { again: () => 500 });
  await pass(5_000);
  expect(count).toBe(0);

  await setHidden(false);
  expect(count).toBe(1);
  await setHidden(true);
  await pass(60_000);
  expect(count).toBe(1);
  await setHidden(false);
  expect(text('.answer')).toBe('2');
});

test('a page that comes back does not ask again what was answered for good', async () => {
  let count = 0;
  show(async () => told(String(++count)));
  await pass();
  await setHidden(true);
  await setHidden(false);
  expect(count).toBe(1);
});

test('once gone, it asks nothing more', async () => {
  let count = 0;
  show(async () => told(String(++count)), { again: () => 500 });
  await pass();
  await unmount(page!);
  page = null;
  await pass(5_000);
  expect(count).toBe(1);
});
