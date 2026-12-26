<script lang="ts" generics="T">
  import { untrack, type Snippet } from 'svelte';
  import { codeOf, type ErrorCode } from '#lib/chain/errors.ts';
  import type { Answer } from '#lib/chain/types.ts';
  import { Retry } from '#lib/live/retry.ts';
  import { sleep } from '#lib/live/sleep.ts';
  import { untilVisible } from '#lib/live/visible.ts';
  import { trouble } from '#lib/words/trouble.ts';
  import Situation from './Situation.svelte';

  interface Props {
    /** The question. It is asked again when what it reads changes. */
    ask: () => Promise<Answer<T>>;
    /** Whether an answer holds nothing to show. */
    empty?: (value: T) => boolean;
    /** When to ask again, in milliseconds, `null` when the answer is the last one. */
    again?: (value: T) => number | null;
    /** The height kept while waiting, in pixels: that of the answer, so that nothing jumps. */
    height?: number;
    children: Snippet<[Answer<T>]>;
    none: Snippet;
  }

  let { ask, empty = (value) => value === null, again = () => null, height = 200, children, none }: Props = $props();

  let answer = $state.raw<Answer<T> | null>(null);
  let error = $state<ErrorCode | null>(null);
  let hidden = $state(typeof document !== 'undefined' && document.hidden);
  let retry = new Retry();

  $effect(() => {
    answer = null;
    error = null;
    retry = new Retry();

    // Only a question that waits for the page to be visible follows it.
    if (untrack(() => hidden) && hidden) return;

    const question = new AbortController();
    void follow(question.signal, retry);

    return () => question.abort();
  });

  /** Asks until the last answer. The first call is made at once, for the effect to see what the question reads. */
  async function follow(signal: AbortSignal, retry: Retry): Promise<void> {
    while (!signal.aborted) {
      try {
        const received = await ask();
        if (signal.aborted) return;

        answer = received;
        error = null;
        retry.succeeded();

        const delay = again(received.value);
        if (delay === null) return;
        await sleep(delay, signal);
      } catch (thrown) {
        if (signal.aborted) return;
        error = codeOf(thrown);
        await retry.wait(signal);
      }

      await untilVisible(signal);
    }
  }
</script>

<svelte:document onvisibilitychange={() => (hidden = document.hidden)} />

{#if answer !== null}
  {#if empty(answer.value)}
    {@render none()}
  {:else}
    {@render children(answer)}
  {/if}
{/if}

{#if error !== null}
  {const { title, sentence } = $derived(trouble(error))}
  <Situation {title} {sentence}>
    <button class="button" type="button" onclick={() => retry.now()}>Try now</button>
  </Situation>
{:else if answer === null}
  <div class="waiting" style:height="{height}px" aria-busy="true"></div>
{/if}

<style>
  .waiting {
    border-radius: var(--radius-card);
    background: var(--panel);
  }
</style>
