import type { News, Round, Status, Tx, Validator, Vertex } from '../chain/types.ts';
import { merge, mergeTransactions, oldestOf } from './merge.ts';
import { type Known, startOf } from './seconds.ts';

/** How many of the latest rounds are always kept. */
const ROUNDS = 40;

/** How far the network can be behind its nodes, in milliseconds, before it is said to be catching up. */
const LATE_AFTER = 60_000;

/** All that is known of the network, up to date with the last news, whatever the screen shows. */
export class Memory {
  readonly #rounds = new Map<bigint, Round>();
  #transactions: Tx[] = [];
  #status: Status | null = null;
  #validators: Validator[] = [];
  /** The last round each node signed, from the vertices that arrived. */
  readonly #signed = new Map<string, bigint>();
  /** The latest arrival, on the clock of the node. */
  #arrivedAt: number | null = null;
  /** The moment from which all rounds are known, on the same clock. */
  #since = Infinity;

  /** The figures, with the position of the rounds, which say it sooner. */
  status(): Status | null {
    if (this.#status === null) return null;
    const rounds = this.rounds();
    const final = rounds.find((round) => round.finalWith !== null);

    return {
      ...this.#status,
      signing: rounds[0]?.number ?? this.#status.signing,
      decided: final?.number ?? this.#status.decided,
      decidedAt: final?.decidedAt ?? this.#status.decidedAt,
    };
  }

  get arrivedAt(): number | null {
    return this.#arrivedAt;
  }

  get since(): number {
    return this.#since;
  }

  /** All the rounds of this stretch are known. */
  get known(): Known {
    return { since: this.#since, until: this.#arrivedAt ?? -Infinity };
  }

  /** Where older rounds go on, `null` when the node has none it can date: it started since, or knows no round. */
  get askBefore(): bigint | null {
    return this.#firstStart() === Infinity ? null : oldestOf(this.#rounds);
  }

  get transactions(): Tx[] {
    return this.#transactions;
  }

  /** Newest first. */
  rounds(): Round[] {
    return [...this.#rounds.values()].sort((a, b) => Number(b.number - a.number));
  }

  /** The validators, each with the last round it is known to have signed. */
  validators(): Validator[] {
    return this.#validators.map((validator) => {
      const seen = this.#signed.get(validator.key);
      const later = seen !== undefined && (validator.lastSigned === null || seen > validator.lastSigned);

      return later ? { ...validator, lastSigned: seen } : validator;
    });
  }

  take(news: News): void {
    merge(this.#rounds, news);
    this.#transactions = mergeTransactions(this.#transactions, news);

    if (news.kind === 'snapshot') this.#startAgain(news);
    else this.#follow(news.vertices, news.validators);
  }

  /** Older rounds, asked to complete a snapshot. */
  addOlder(rounds: Round[]): void {
    for (const round of rounds) {
      if (!this.#rounds.has(round.number)) this.#rounds.set(round.number, round);
    }
    this.#since = Math.min(this.#since, this.#firstStart());
  }

  setStatus(status: Status): void {
    // Another node may answer, late on what is known.
    if (this.#status === null || status.decided >= this.#status.decided) this.#status = status;
  }

  setValidators(validators: Validator[]): void {
    this.#validators = validators;
  }

  /** Drops the rounds that started before a moment, but never the latest ones. */
  drop(before: number): void {
    for (const round of this.rounds().slice(ROUNDS)) {
      if ((startOf(round) ?? 0) < before) this.#rounds.delete(round.number);
    }
  }

  /** Whether the network, stopped for a while, is still deciding what happened long ago. */
  isLate(): boolean {
    const decidedAt = this.status()?.decidedAt?.getTime() ?? null;

    return decidedAt !== null && this.#arrivedAt !== null && this.#arrivedAt - decidedAt > LATE_AFTER;
  }

  #startAgain(snapshot: Extract<News, { kind: 'snapshot' }>): void {
    this.#status = snapshot.status;
    this.#validators = snapshot.validators;
    this.#signed.clear();
    this.#arrivedAt = null;
    this.#arrive(snapshot.rounds.flatMap((round) => round.vertices));
    this.#since = this.#firstStart();
  }

  #follow(vertices: Vertex[], validators: Validator[]): void {
    this.#arrive(vertices);
    // A node that has just started remembers nothing it can date. From its first arrival on, it misses nothing.
    if (this.#since === Infinity) this.#since = firstArrival(vertices);

    const known = new Set(this.#validators.map((validator) => validator.key));
    const added = validators.filter((validator) => !known.has(validator.key));
    if (added.length > 0) this.#validators = [...this.#validators, ...added];
  }

  #arrive(vertices: Vertex[]): void {
    for (const { producer, round, receivedAt } of vertices) {
      if (round > (this.#signed.get(producer) ?? -1n)) this.#signed.set(producer, round);
      if (receivedAt !== null) this.#arrivedAt = Math.max(this.#arrivedAt ?? 0, receivedAt.getTime());
    }
  }

  /** When the oldest round known started. */
  #firstStart(): number {
    const oldest = oldestOf(this.#rounds);
    const round = oldest === null ? undefined : this.#rounds.get(oldest);

    return (round && startOf(round)) ?? Infinity;
  }
}

/** The first moment at which some vertices arrived, `Infinity` when the node does not know. */
function firstArrival(vertices: Vertex[]): number {
  return Math.min(...vertices.map(({ receivedAt }) => receivedAt?.getTime() ?? Infinity));
}
