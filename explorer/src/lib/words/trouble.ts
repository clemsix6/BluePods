import type { ErrorCode } from '../chain/errors.ts';

export interface Trouble {
  title: string;
  sentence: string;
}

/** What waiting cannot fix. */
const lasting: Partial<Record<ErrorCode, Trouble>> = {
  other_version: { title: 'This page is out of date.', sentence: 'Reload it.' },
  other_network: { title: 'This node belongs to another network.', sentence: '' },
};

/** What a page says instead of an answer that did not come. */
export function trouble(code: ErrorCode): Trouble {
  const sentence = 'Trying again by itself.';

  switch (code) {
    case 'unreachable':
      return { title: 'The network cannot be reached', sentence };
    case 'busy':
      return { title: 'This node is busy', sentence };
    default:
      return lasting[code] ?? { title: 'The network did not answer', sentence };
  }
}

/** What the top of the page says when the news stop. */
export function interrupted(code: ErrorCode | null): string {
  const cause = code === null ? undefined : lasting[code];

  return cause === undefined ? 'Live updates stopped. Trying again.' : `${cause.title} ${cause.sentence}`.trimEnd();
}
