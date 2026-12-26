<script lang="ts">
  import '@fontsource-variable/figtree/wght.css';
  import '#lib/styles/tokens.css';
  import '#lib/styles/base.css';
  import type { Snippet } from 'svelte';
  import { browser } from '$app/env';
  import { goto } from '$app/navigation';
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { Live } from '#lib/live/live.svelte.ts';
  import { SampleNetwork } from '#lib/sample/network.ts';
  import { situationOf } from '#lib/sample/situation.ts';
  import { provideSite } from '#lib/site.ts';
  import Frame from '#lib/ui/Frame.svelte';

  let { children }: { children: Snippet } = $props();

  // While the pages are written ahead there is no address to read, and no network to ask.
  const situation = browser ? situationOf(new URL(location.href)) : 'unreachable';
  const chain = new SampleNetwork({ situation });
  const live = new Live(chain);

  // The pages write their addresses themselves, which the types of the router cannot follow.
  const link = (path: string): string => resolve(path as '/');

  provideSite({ chain, live, link, go: (path) => void goto(link(path)) });

  $effect(() => live.start());
</script>

<Frame path={page.url.pathname} source="Sample network">
  {@render children()}
</Frame>
