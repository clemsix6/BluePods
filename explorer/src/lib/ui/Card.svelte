<script lang="ts">
  import type { Snippet } from 'svelte';
  import { useSite } from '#lib/site.ts';

  interface Props {
    title: string;
    /** The one figure of the card, already in words. */
    figure?: string;
    /** What the figure means, beside it. */
    note?: string;
    /** The page that says more. */
    more?: { label: string; path: string };
    children?: Snippet;
  }

  let { title, figure, note, more, children }: Props = $props();

  const { link } = useSite();
</script>

<section class="card">
  <div class="head">
    <h2>{title}</h2>
    {#if more}
      <a class="link" href={link(more.path)}>{more.label}</a>
    {/if}
  </div>

  {#if figure !== undefined}
    <p class="figure">
      <span class="digits">{figure}</span>
      {#if note}<span class="note">{note}</span>{/if}
    </p>
  {/if}

  {#if children}
    <div class="body">{@render children()}</div>
  {/if}
</section>

<style>
  .card {
    display: flex;
    flex-direction: column;
    min-width: 0;
    padding: var(--card-side);
    border-radius: var(--radius-card);
    background: var(--panel);
  }

  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: var(--gap);
  }

  h2 {
    font: var(--text-heading);
  }

  .link {
    font: var(--text-small);
    font-weight: 500;
    white-space: nowrap;
  }

  .figure {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 10px;
    margin-top: 2px;
    font: var(--text-figure);
    letter-spacing: var(--tight);
  }

  .note {
    color: var(--soft);
    font: var(--text-body);
    letter-spacing: 0;
  }

  .body {
    display: flex;
    flex: 1;
    flex-direction: column;
    justify-content: flex-end;
    padding-top: 18px;
  }

  @container app (max-width: 720px) {
    .card {
      padding: var(--card-side-phone);
    }
  }
</style>
