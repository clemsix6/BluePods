<script lang="ts">
  import { page } from '$app/state';
  import { useSite } from '#lib/site.ts';
  import Situation from '#lib/ui/Situation.svelte';

  const { link } = useSite();

  const missing = $derived(page.status === 404);
  const title = $derived(missing ? 'Nothing at this address' : 'This page stopped working');
</script>

<svelte:head>
  <title>{title} · BluePods explorer</title>
</svelte:head>

<main>
  <div class="page-head">
    <h1 class="title">{title}</h1>
  </div>

  <Situation
    title={missing ? `${page.url.pathname} leads to nothing.` : 'It is a fault of the page, not of the network.'}
    sentence={missing ? 'The address may be cut short, or have a letter too many.' : 'Reloading it may be enough.'}
  >
    <a class="button" href={link('/')}>Go to the overview</a>
  </Situation>
</main>
