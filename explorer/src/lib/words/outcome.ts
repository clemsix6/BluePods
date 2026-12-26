import type { Outcome, Refusal, Trust } from '../chain/types.ts';

export interface OutcomeWords {
  word: string;
  tone: 'good' | 'bad' | 'plain';
  sentence: string;
}

type Unknown = Extract<Outcome, { kind: 'unknown' }>['reason'];

const refusals: Record<Refusal, string> = {
  conflict: 'Something else changed the same object first.',
  fee: 'The coin that had to pay the fee could not.',
  owner: 'It tried to change something its sender does not own.',
  operation: 'The rules of the network do not allow it, for example when a name is already taken.',
  registration: 'The network did not accept this node.',
  stake: 'The network did not accept this move of stake.',
};

const unknowns: Record<Unknown, { word: string; sentence: string }> = {
  asking: { word: 'Checking', sentence: 'The nodes that keep this object are being asked.' },
  silent: { word: 'Not known', sentence: 'Too few of the nodes that keep this object answered.' },
  disagree: { word: 'Not known', sentence: 'The nodes that keep this object do not agree.' },
  forgotten: { word: 'Not known', sentence: 'This node no longer remembers how it ended.' },
};

const trusts: Record<Trust, string> = {
  proved: 'Proved by the network',
  signed: 'Signed by the nodes that keep it',
  told: 'Told by one node',
};

/** How a transaction ended, in one word and in one sentence. */
export function tell(outcome: Outcome): OutcomeWords {
  switch (outcome.kind) {
    case 'succeeded':
      return { word: 'Succeeded', tone: 'good', sentence: 'What it did can never be undone.' };
    case 'failed':
      return {
        word: 'Failed',
        tone: 'bad',
        sentence: 'The program stopped, so nothing changed. The fee was kept.',
      };
    case 'refused':
      return { word: 'Rejected', tone: 'bad', sentence: refusals[outcome.reason] };
    case 'unknown':
      return { ...unknowns[outcome.reason], tone: 'plain' };
  }
}

/** What an answer rests on. */
export function checked(trust: Trust): string {
  return trusts[trust];
}
