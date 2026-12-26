import { ChainError } from '../chain/errors.ts';
import type {
  Answer,
  Chain,
  Kinds,
  NameView,
  News,
  ObjectView,
  Outcome,
  Page,
  Position,
  Round,
  Status,
  Trust,
  Tx,
  TxDetail,
  Validator,
} from '../chain/types.ts';
import { Activity } from './activity.ts';
import { NODES_WITH_COINS, PEOPLE } from './catalog.ts';
import { Feed, FEED_STEP } from './feed.ts';
import { whatIs } from './identity.ts';
import { resolveName } from './names.ts';
import { buildNodes, type SampleNode } from './nodes.ts';
import { Objects } from './objects.ts';
import { Rounds } from './rounds.ts';
import type { Situation } from './situation.ts';
import { Figures } from './status.ts';
import { BIRTH, Timeline } from './timeline.ts';

/** How many decided rounds the node remembers, and how many it gives at once. */
const WINDOW = 9_600;
const PAGE = 64;

const MINUTE = 60_000;

/** How far behind the network is, in `late`, and for how long the node of `new` has been running. */
const LAG = 120 * MINUTE;
const YOUNG = 2 * MINUTE;

/** In `cut`: how long after the feed is opened everything stops, and for how long. */
const CUT_AFTER = 4_000;
const CUT_FOR = 8_000;

export interface SampleOptions {
  seed?: number;
  /** The clock, in milliseconds. */
  now?: () => number;
  situation?: Situation;
}

/** A network that does not exist and answers like a real one. The library replaces it. */
export class SampleNetwork implements Chain {
  readonly #now: () => number;
  readonly #situation: Situation | undefined;
  readonly #builtAt: number;
  /** When the node that answers started, `-Infinity` when it was always there. */
  readonly #startedAt: number;
  readonly #lag: number;
  readonly #nodes: SampleNode[];
  readonly #timeline: Timeline;
  readonly #rounds: Rounds;
  readonly #activity: Activity;
  readonly #objects: Objects;
  readonly #figures: Figures;
  readonly #feed: Feed;
  /** When the feed was first opened. */
  #openedAt: number | null = null;

  constructor({ seed = 1, now = Date.now, situation }: SampleOptions = {}) {
    this.#now = now;
    this.#situation = situation;
    this.#builtAt = this.#time();
    this.#startedAt = situation === 'new' ? this.#builtAt - YOUNG : -Infinity;
    this.#lag = situation === 'late' ? LAG : 0;

    this.#nodes = buildNodes(seed, this.#builtAt);
    this.#timeline = new Timeline(seed, situation);
    this.#rounds = new Rounds(seed, this.#timeline, this.#nodes, this.#lag);
    this.#activity = new Activity(seed, this.#timeline, this.#rounds, this.#nodes);
    this.#objects = new Objects(seed, this.#activity, this.#nodes);
    this.#figures = new Figures({
      timeline: this.#timeline,
      rounds: this.#rounds,
      activity: this.#activity,
      objects: this.#objects,
      nodes: this.#nodes,
      startedAt: Math.max(this.#startedAt, BIRTH),
      lag: this.#lag,
    });
    this.#feed = new Feed(this.#rounds, this.#activity, this.#timeline);
  }

  async status(): Promise<Answer<Status>> {
    return this.#answer('told', (time) => this.#figures.status(this.#since(time), time));
  }

  async validators(): Promise<Answer<Validator[]>> {
    return this.#answer('proved', (time) => this.#figures.validators(this.#since(time), time));
  }

  async rounds(before?: bigint): Promise<Answer<Page<Round>>> {
    return this.#answer('told', (time) => this.#roundsBefore(before, PAGE, time));
  }

  async round(number: bigint): Promise<Answer<Round | null>> {
    return this.#answer('told', (time) => {
      if (number < this.#since(time) || number > this.#rounds.signingAt(time)) return null;

      const round = this.#rounds.view(Number(number), time);
      const vertices = round.vertices.map((vertex) => ({
        ...vertex,
        hash: this.#rounds.vertexId(Number(number), this.#indexOf(vertex.producer)),
      }));

      return { ...round, vertices };
    });
  }

  async transactions({ round, before }: { round?: bigint; before?: Position }): Promise<Answer<Page<Tx>>> {
    return this.#answer('told', (time) => {
      const since = this.#since(time);
      const known = round === undefined || (round >= since && round <= this.#rounds.signingAt(time));
      if (!known) return { items: [], next: null };

      return this.#activity.page(since, time, round === undefined ? undefined : Number(round), before);
    });
  }

  async transaction(hash: string): Promise<Answer<TxDetail | null>> {
    return this.#answer('told', (time) => {
      const index = this.#transactionIndex(hash, time);

      return index === null ? null : this.#activity.detail(index, this.#since(time), time);
    });
  }

  async outcomes(hashes: string[]): Promise<Answer<(Outcome | null)[]>> {
    return this.#answer('told', (time) =>
      hashes.map((hash) => {
        const index = this.#transactionIndex(hash, time);
        const detail = index === null ? null : this.#activity.detail(index, this.#since(time), time);

        return detail === null || detail.state === 'pending' ? null : detail.outcome;
      }),
    );
  }

  async object(id: string): Promise<Answer<ObjectView | null>> {
    const { value, round } = this.#answer('told', (time) => this.#objects.view(id, time));

    return { value, round, trust: value !== null && value.copies > 0 ? 'signed' : 'told' };
  }

  async children(id: string): Promise<Answer<string[]>> {
    return this.#answer('proved', () => this.#objects.children(id));
  }

  async resolve(name: string): Promise<Answer<NameView | null>> {
    const epochAt = (networkTime: number) => this.#figures.epochAt(networkTime + this.#lag);

    return this.#answer('proved', (time) => resolveName(name, this.#builtAt, time - this.#lag, epochAt));
  }

  async identify(id: string): Promise<Answer<Kinds>> {
    return this.#answer('told', (time) => {
      const { kind, index } = whatIs(id) ?? { kind: null, index: 0 };
      const since = this.#since(time);
      const transaction = this.#transactionIndex(id, time);

      return {
        object: this.#objects.view(id, time) !== null,
        transaction: transaction !== null && this.#activity.detail(transaction, since, time) !== null,
        vertex: kind === 'vertex' && this.#rounds.hasVertex(index, time, since),
        validator: this.#indexOf(id) >= 0,
        owner: (kind === 'key' && index < PEOPLE) || (kind === 'validator' && index < NODES_WITH_COINS),
      };
    });
  }

  async *live(): AsyncGenerator<News> {
    this.#openedAt ??= this.#time();
    let last = this.#checkedTime();
    yield this.#snapshot(last);

    while (true) {
      await new Promise((resolve) => setTimeout(resolve, FEED_STEP));
      const time = this.#checkedTime();
      const news = this.#feed.follows(last, time) ? this.#feed.update(last, time) : this.#snapshot(time);
      if (news === null) continue;

      last = time;
      yield news;
    }
  }

  #snapshot(time: number): News {
    return {
      kind: 'snapshot',
      round: BigInt(this.#rounds.decidedAt(time)),
      status: this.#figures.status(this.#since(time), time),
      validators: this.#figures.validators(this.#since(time), time),
      ...this.#feed.latest(this.#since(time), time),
    };
  }

  #roundsBefore(before: bigint | undefined, limit: number, time: number): Page<Round> {
    const since = this.#since(time);
    const newest = this.#rounds.signingAt(time);
    const last = before === undefined || before > newest ? newest : Number(before) - 1;
    const first = Math.max(since, last - limit + 1);
    const items: Round[] = [];

    for (let round = last; round >= first; round--) items.push(this.#rounds.view(round, time));

    return { items, next: items.length > 0 && first > since ? BigInt(first) : null };
  }

  #answer<T>(trust: Trust, read: (time: number) => T): Answer<T> {
    const time = this.#checkedTime();

    return { value: read(time), trust, round: BigInt(this.#rounds.decidedAt(time)) };
  }

  /** The clock, unless the situation is that nothing answers. */
  #checkedTime(): number {
    const time = this.#time();
    const cutAt = this.#openedAt === null ? Infinity : this.#openedAt + CUT_AFTER;
    const cut = this.#situation === 'cut' && time >= cutAt && time < cutAt + CUT_FOR;
    if (cut || this.#situation === 'unreachable') throw new ChainError('unreachable');

    return time;
  }

  /** The clock of a visitor can be wrong. Before its first minute, the network stays at its first minute. */
  #time(): number {
    return Math.max(this.#now(), BIRTH + MINUTE);
  }

  /** The first round the node remembers. */
  #since(time: number): number {
    const kept = this.#rounds.decidedAt(time) - WINDOW;
    const started = this.#startedAt === -Infinity ? 0 : this.#rounds.decidedAt(this.#startedAt) + 1;

    return Math.max(0, kept, started);
  }

  /** The number of a transaction, `null` for an identifier that cannot be one yet. */
  #transactionIndex(hash: string, time: number): number | null {
    const identity = whatIs(hash);
    const end = this.#timeline.transactionsBefore(this.#rounds.signingAt(time) + 1);

    return identity?.kind === 'transaction' && identity.index < end ? identity.index : null;
  }

  #indexOf(key: string): number {
    return this.#nodes.findIndex((node) => node.key === key);
  }
}
