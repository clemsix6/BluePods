<script lang="ts">
  interface Props {
    name: 'search' | 'cross';
    /** In pixels. */
    size?: number;
    /** Of the line, for a drawing of 24 on 24. */
    stroke?: number;
  }

  let { name, size = 20, stroke = 1.9 }: Props = $props();
</script>

<!-- Always beside a word or a label that says the same thing. -->
<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={stroke}
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  {#if name === 'search'}
    <circle cx="11" cy="11" r="6.5" />
    <path d="M20 20l-4.3-4.3" />
  {:else if name === 'cross'}
    <path d="M7 7l10 10M17 7L7 17" />
  {/if}
</svg>
