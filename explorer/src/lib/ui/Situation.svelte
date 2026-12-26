<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    /** What happens. */
    title: string;
    sentence?: string;
    /** What to do: a button or a link. */
    children?: Snippet;
  }

  let { title, sentence, children }: Props = $props();
</script>

<!-- What a part of a page shows when it has nothing else to show. -->
<div class="situation">
  <p class="what">{title}</p>
  {#if sentence}<p class="soft">{sentence}</p>{/if}
  {#if children}<div class="action">{@render children()}</div>{/if}
</div>

<style>
  .situation {
    padding: var(--card-side);
    border-radius: var(--radius-card);
    background: var(--panel);
    overflow-wrap: anywhere;
  }

  .what {
    font: var(--text-heading);
  }

  .action {
    margin-top: var(--gap);
  }
</style>
