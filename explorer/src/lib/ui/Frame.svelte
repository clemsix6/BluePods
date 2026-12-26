<script lang="ts">
  import type { Snippet } from 'svelte';
  import { useSite } from '#lib/site.ts';
  import { interrupted } from '#lib/words/trouble.ts';
  import Icon from './Icon.svelte';

  interface Props {
    /** The address of the page shown. */
    path: string;
    /** Where the figures come from. */
    source: string;
    children: Snippet;
  }

  let { path, source, children }: Props = $props();

  const { live, link } = useSite();

  const sections = [
    { path: '/', name: 'Overview' },
    { path: '/rounds', name: 'Rounds' },
    { path: '/transactions', name: 'Transactions' },
    { path: '/objects', name: 'Objects' },
    { path: '/nodes', name: 'Nodes' },
    { path: '/names', name: 'Names' },
  ];

  const LATE = 'The network was stopped and is catching up. Dates are late meanwhile, and nothing is lost.';

  const warning = $derived.by(() => {
    if (live.state === 'cut') return interrupted(live.error);

    return live.shown?.late ? LATE : null;
  });

  /** `page` for the page itself, `true` for the pages under it. */
  function current(section: string): 'page' | 'true' | undefined {
    const address = link(section);
    if (path === address) return 'page';

    return section !== '/' && path.startsWith(`${address}/`) ? 'true' : undefined;
  }
</script>

<div class="app">
  <div class="page">
    <header>
      <a class="brand" href={link('/')}>
        <svg
          width="28"
          height="28"
          viewBox="0 0 28 28"
          fill="none"
          stroke="var(--blue)"
          stroke-width="5"
          stroke-linecap="round"
          aria-hidden="true"
        >
          <path d="M7 3.5v21" />
          <circle cx="15.5" cy="14" r="8" />
        </svg>
        BluePods
      </a>

      <nav aria-label="Network">
        {#each sections as section (section.path)}
          <a href={link(section.path)} aria-current={current(section.path)}>{section.name}</a>
        {/each}
      </nav>

      <form role="search" onsubmit={(event) => event.preventDefault()}>
        <label>
          <Icon name="search" />
          <input type="search" aria-label="Search" placeholder="Transaction, object, name or node" />
        </label>
      </form>
    </header>

    <div role="status">
      {#if warning}<p class="warning">{warning}</p>{/if}
    </div>

    {@render children()}

    <footer>{source}</footer>
  </div>
</div>

<style>
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px 28px;
    min-height: 92px;
    padding: 16px 0;
  }

  .brand {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    font: var(--text-brand);
    letter-spacing: -0.02em;
  }

  nav {
    display: flex;
    gap: 4px;
  }

  nav a {
    padding: 10px 14px;
    border-radius: var(--radius-pill);
    color: var(--soft);
    font-weight: 500;
    white-space: nowrap;
  }

  nav a:hover,
  nav a[aria-current] {
    color: var(--ink);
  }

  nav a[aria-current] {
    background: var(--panel-raised);
  }

  form {
    flex: 0 1 360px;
    margin-left: auto;
  }

  label {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 46px;
    padding: 0 18px;
    border-radius: var(--radius-pill);
    background: var(--panel);
    color: var(--soft);
  }

  /* The ring goes around the whole field. */
  label:has(:focus-visible) {
    outline: 2px solid var(--blue-text);
    outline-offset: 2px;
  }

  input {
    flex: 1;
    min-width: 0;
    padding: 0;
    border: 0;
    outline: none;
    background: none;
    color: var(--ink);
    font: var(--text-small);
    appearance: none;
  }

  input::placeholder {
    color: var(--soft);
    opacity: 1;
  }

  .warning {
    padding: 12px 18px;
    border-radius: 12px;
    background: var(--amber);
    color: var(--on-amber);
    font-weight: 500;
  }

  footer {
    margin-top: 32px;
    color: var(--soft);
    font: var(--text-fine);
  }

  @container app (max-width: 720px) {
    /* The links leave the frame on both sides, so that the last one is seen to go on. */
    nav {
      flex: 1 1 100%;
      margin: 0 calc(-1 * var(--page-side-phone));
      padding: 0 var(--page-side-phone);
      overflow-x: auto;
      scrollbar-width: none;
    }

    form {
      flex: 1 1 100%;
    }
  }
</style>
