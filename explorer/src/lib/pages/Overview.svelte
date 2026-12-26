<script lang="ts">
  import { pause } from '#lib/live/pause.ts';
  import { useSite } from '#lib/site.ts';
  import Card from '#lib/ui/Card.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Situation from '#lib/ui/Situation.svelte';
  import { count, seconds, short } from '#lib/words/format.ts';
  import { standing } from '#lib/words/node.ts';
  import { trouble } from '#lib/words/trouble.ts';

  const { live, link } = useSite();

  const shown = $derived(live.shown);
  const final = $derived(shown?.rounds.find((round) => round.finalWith !== null) ?? null);
  const nodes = $derived.by(() => {
    if (shown === null) return [];
    const { validators, status } = shown;

    return validators.map((validator) => ({ key: validator.key, standing: standing(validator, status) }));
  });
  const active = $derived(nodes.filter((node) => node.standing === 'Active').length);
  const silent = $derived(nodes.filter((node) => node.standing === 'Silent').length);

  const title = $derived.by(() => {
    if (shown === null || live.state !== 'live') return 'The network';

    return shown.late ? 'The network is catching up' : 'The network is running normally';
  });

  /** A figure and what it means, or what stands in their place until the node can tell. */
  function known<T>(value: T | null | undefined, write: (value: T) => string, note: string) {
    if (value !== null && value !== undefined) return { figure: write(value), note };

    return { figure: '…', note: shown === null ? undefined : 'not known yet' };
  }
</script>

<main>
  <div class="page-head">
    <h1 class="title">{title}</h1>
    <p class="lead">
      {#if final}
        Round <a class="round digits" href={link(`/rounds/${final.number}`)}>{count(final.number)}</a> is final.
        Nothing before it will ever change.
      {:else}
        What it decides, as it decides it.
      {/if}
    </p>
  </div>

  {#if live.state === 'unreachable' && live.error !== null}
    {const { title, sentence } = $derived(trouble(live.error))}
    <Situation {title} {sentence}>
      <button class="button" type="button" onclick={() => live.retry()}>Try now</button>
    </Situation>
  {:else}
    <div class="grid" {@attach pause(live)}>
      <Card
        title="Transactions per second"
        {...known(shown?.status.transactionsPerSecond, (value) => count(Math.round(value)), 'now')}
        more={{ label: 'See all', path: '/transactions' }}
      />
      <Card title="Time to final" {...known(shown?.status.timeToFinal, seconds, 'for the latest rounds')} />
      <Card
        title="Nodes"
        {...known(shown && active, count, silent > 0 ? `active, ${silent} silent` : 'active')}
        more={{ label: 'See all', path: '/nodes' }}
      >
        <div class="squares">
          {#each nodes as node (node.key)}
            {const name = $derived(`${short(node.key)}, ${node.standing.toLowerCase()}`)}
            <a
              class={['square', node.standing.toLowerCase()]}
              href={link(`/nodes/${node.key}`)}
              title={name}
              aria-label={name}
            >
              {#if node.standing === 'Silent'}<Icon name="cross" stroke={2.6} />{/if}
            </a>
          {/each}
        </div>
      </Card>
    </div>
  {/if}
</main>

<style>
  .round {
    color: var(--ink);
    font-weight: 500;
  }

  .round:hover {
    text-decoration: underline;
    text-underline-offset: 4px;
  }

  .squares {
    display: grid;
    grid-template-columns: repeat(18, minmax(0, 1fr));
    gap: 5px;
    /* The place of the three rows, before the nodes are known. */
    min-height: 60px;
  }

  .square {
    display: grid;
    place-items: center;
    aspect-ratio: 1;
    overflow: hidden;
    border-radius: var(--radius-square);
    background: var(--blue-rest);
    color: var(--on-red);
  }

  .square :global(svg) {
    width: 100%;
    height: 100%;
  }

  .square:hover {
    filter: brightness(1.18);
  }

  .active {
    background: var(--blue);
  }

  .silent {
    background: var(--red);
  }

  @container app (max-width: 1180px) {
    .squares {
      grid-template-columns: repeat(9, minmax(0, 1fr));
    }
  }
</style>
