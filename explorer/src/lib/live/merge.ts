import type { News, Round, Tx, Vertex } from '../chain/types.ts';

/** How many transactions are kept, the newest ones. */
const TRANSACTIONS = 100;

type Update = Extract<News, { kind: 'update' }>;

/** Brings the known rounds up to date. A round that changes is replaced, never modified: a page may show it. */
export function merge(rounds: Map<bigint, Round>, news: News): void {
  if (news.kind === 'snapshot') {
    rounds.clear();
    for (const round of news.rounds) rounds.set(round.number, round);
    return;
  }

  const oldest = oldestOf(rounds) ?? 0n;
  for (const round of news.rounds) {
    if (round.number >= oldest) rounds.set(round.number, round);
  }
  for (const vertex of news.vertices) {
    // An older round was dropped. It would come back with this vertex alone.
    if (vertex.round >= oldest) addVertex(rounds, vertex);
  }
}

/** The transactions once the news is known, newest first. */
export function mergeTransactions(known: Tx[], news: News): Tx[] {
  if (news.kind === 'snapshot') return news.transactions;

  const added = new Set(news.transactions.map((tx) => tx.hash));
  const all = [...news.transactions, ...known.filter((tx) => !added.has(tx.hash))].slice(0, TRANSACTIONS);

  return news.outcomes.length === 0 ? all : withOutcomes(all, news.outcomes);
}

export function oldestOf(rounds: Map<bigint, Round>): bigint | null {
  let oldest: bigint | null = null;
  for (const number of rounds.keys()) {
    if (oldest === null || number < oldest) oldest = number;
  }

  return oldest;
}

function addVertex(rounds: Map<bigint, Round>, vertex: Vertex): void {
  const round = rounds.get(vertex.round) ?? blank(vertex.round);
  if (round.vertices.some((known) => known.producer === vertex.producer)) return;

  rounds.set(vertex.round, {
    ...round,
    vertices: [...round.vertices, vertex],
    signedShare: Math.max(round.signedShare, vertex.signedShare),
  });
}

function blank(number: bigint): Round {
  return {
    number,
    vertices: [],
    signedShare: 0,
    skipped: false,
    finalWith: null,
    decidedAt: null,
    timeToFinal: null,
    applied: null,
    refused: null,
  };
}

function withOutcomes(transactions: Tx[], outcomes: Update['outcomes']): Tx[] {
  const learned = new Map(outcomes.map(({ hash, outcome }) => [hash, outcome]));

  return transactions.map((tx) => {
    const outcome = learned.get(tx.hash);

    return outcome === undefined ? tx : { ...tx, outcome };
  });
}
