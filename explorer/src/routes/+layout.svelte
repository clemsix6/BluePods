<script lang="ts">
  import '@fontsource-variable/figtree/wght.css';
  import '#lib/styles/tokens.css';
  import '#lib/styles/base.css';
  import type { Snippet } from 'svelte';

  let { children }: { children: Snippet } = $props();
</script>

<div class="app">
  <div class="page">
    {@render children()}
  </div>
</div>
