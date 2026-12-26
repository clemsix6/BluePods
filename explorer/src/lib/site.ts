import { createContext } from 'svelte';
import type { Chain } from './chain/types.ts';
import type { Live } from './live/live.svelte.ts';

/** What the site around the pages gives them. They know nothing else of it. */
export interface Site {
  chain: Chain;
  live: Live;
  /** How to write a link to a page, such as `/rounds/12`. */
  link(path: string): string;
  /** Opens a page. */
  go(path: string): void;
}

export const [useSite, provideSite] = createContext<Site>();
