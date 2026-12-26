import { untrack } from 'svelte';
import { codeOf, type ErrorCode } from '../chain/errors.ts';
import type { Chain, News, Round, Status, Tx, Validator } from '../chain/types.ts';
import { NodeClock } from './clock.ts';
import { Memory } from './memory.ts';
import { nextOf } from './next.ts';
import { Pace } from './pace.ts';
import { Retry } from './retry.ts';
import { bySecond, type Second } from './seconds.ts';
import { sleep } from './sleep.ts';

/**
 * What a page shows of the network. It is replaced whole, so its parts never contradict each other.
 *
 * An age is counted from `at` for what a node received (`receivedAt`), and from `status.decidedAt` for all that
 * has a date in network time: rounds, transactions, objects, the points of the curve, the ends of names. The two
 * are never mixed.
 */
export interface Shown {
  /** `signing`, `decided` and `decidedAt` are those of `rounds`, which know them sooner. */
  status: Status;
  /** `lastSigned` moves on with the vertices that arrive. */
  validators: Validator[];
  /** Newest first, the last 40 at least. */
  rounds: Round[];
  /** Newest first, 100 at most. */
  transactions: Tx[];
  /** The clock of the node when this was shown, in milliseconds. */
  at: number;
  /** The network is catching up after a stop. */
  late: boolean;
}

export type LiveState = 'connecting' | 'live' | 'cut' | 'unreachable';

/** How many seconds the strip shows. */
const SECONDS = 14;

// All the times below are in milliseconds.

/** What updates do not carry is asked for, at this pace. */
const STATUS_EVERY = 5_000;
const VALIDATORS_EVERY = 30_000;

/** Without news for this long, the feed is cut. */
const SILENCE = 10_000;

/** How many pages of rounds are asked for, at most, to complete a snapshot. */
const PAGES = 5;

/**
 * The network as it lives on the screen. What arrives is remembered at once, and shown at the pace of the screen:
 * the network speaks faster than anyone can read.
 */
export class Live {
  readonly #chain: Chain;
  readonly #clock = new NodeClock();
  /** `seconds` moves on every step, and `shown` on one step out of four, when the clock of the node changes second. */
  readonly #pace = new Pace(
    this.#clock,
    () => this.#move(),
    () => this.#wakeUp(),
  );
  readonly #retry = new Retry();

  #memory = new Memory();
  /** What the last snapshot started, until something shows that the network moves. */
  #coming: Memory | null = null;
  /** The last decided round that was news. */
  #newest: bigint | null = null;

  #shown = $state.raw<Shown | null>(null);
  #seconds = $state.raw<Second[]>([]);
  #state = $state<LiveState>('connecting');
  #error = $state<ErrorCode | null>(null);

  /** How many parts of the page ask that nothing moves. */
  #holders = 0;
  /** Stops the work in progress, `null` when there is none. */
  #work: AbortController | null = null;
  /** Leaves the feed that is being followed. */
  #feed: AbortController | null = null;

  constructor(chain: Chain) {
    this.#chain = chain;
  }

  get shown(): Shown | null {
    return this.#shown;
  }

  /** The last seconds, oldest first. */
  get seconds(): Second[] {
    return this.#seconds;
  }

  get state(): LiveState {
    return this.#state;
  }

  /** Why the feed is cut, `null` while it is not. */
  get error(): ErrorCode | null {
    return this.#error;
  }

  /** Follows the network while the page is visible. Returns what stops it. */
  start(): () => void {
    const follow = () => (document.hidden ? this.#rest() : this.#wake());
    document.addEventListener('visibilitychange', follow);
    // An effect may call this. What is read on the way must not make it start again.
    untrack(follow);

    return () => {
      document.removeEventListener('visibilitychange', follow);
      this.#rest();
    };
  }

  /** Keeps the screen still until as many calls to `release`, once something is there to keep. */
  hold(): void {
    this.#holders++;
  }

  release(): void {
    this.#holders = Math.max(0, this.#holders - 1);
    this.#show();
  }

  /** Tries again now, when an attempt is being waited for. */
  retry(): void {
    this.#retry.now();
  }

  #wake(): void {
    if (this.#work !== null) return;

    this.#work = new AbortController();
    void this.#keepFollowing(this.#work.signal);
  }

  #rest(): void {
    this.#work?.abort();
    this.#work = null;
    this.#pace.stop();
  }

  /** Follows the feed, and starts again each time it is lost. */
  async #keepFollowing(signal: AbortSignal): Promise<void> {
    while (!signal.aborted) {
      try {
        await this.#follow(signal);
      } catch (error) {
        if (signal.aborted) return;
        this.#lose(codeOf(error));
        await this.#retry.wait(signal);
      }
    }
  }

  /** Records what the feed says until it is lost, or left. */
  async #follow(work: AbortSignal): Promise<void> {
    const feed = this.#chain.live()[Symbol.asyncIterator]();
    const left = new AbortController();
    const signal = AbortSignal.any([work, left.signal]);
    signal.addEventListener('abort', () => void feed.return?.().catch(() => {}));
    this.#feed = left;
    this.#askTheRest(signal);

    try {
      let heardAt = performance.now();
      while (true) {
        const news = await nextOf(feed, SILENCE - (performance.now() - heardAt), signal);
        if (news === null) return;
        if (!this.#take(news, signal)) continue;

        heardAt = performance.now();
        this.#retry.succeeded();
      }
    } finally {
      left.abort();
    }
  }

  /** Asks for what updates do not carry. An answer goes to the memory it was asked for, replaced since or not. */
  #askTheRest(signal: AbortSignal): void {
    void this.#every(STATUS_EVERY, signal, async () => {
      const memory = this.#memory;
      const { value } = await this.#chain.status();
      if (!signal.aborted) memory.setStatus(value);
    });
    void this.#every(VALIDATORS_EVERY, signal, async () => {
      const memory = this.#memory;
      const { value } = await this.#chain.validators();
      if (!signal.aborted) memory.setValidators(value);
    });
  }

  async #every(delay: number, signal: AbortSignal, ask: () => Promise<void>): Promise<void> {
    while (true) {
      await sleep(delay, signal);
      if (signal.aborted) return;

      // The feed is what tells that the network is lost. Here, the next answer will do.
      await ask().catch(() => {});
    }
  }

  /** Records the news. Returns whether it is some: a network that stopped only repeats what is known. */
  #take(news: News, signal: AbortSignal): boolean {
    if (news.kind === 'snapshot') this.#coming = new Memory();
    const memory = this.#coming ?? this.#memory;
    memory.take(news);
    if (news.kind === 'snapshot' && this.#newest !== null && news.round <= this.#newest) return false;

    const opens = this.#coming !== null;
    if (opens) this.#clock.restart();
    this.#coming = null;
    this.#memory = memory;
    this.#newest = news.round;
    if (memory.arrivedAt !== null) this.#clock.observe(memory.arrivedAt);
    memory.drop(this.#firstSecond() * 1_000);
    this.#state = 'live';
    this.#error = null;
    if (opens) this.#open(signal);

    return true;
  }

  /** Shows what a snapshot started. */
  #open(signal: AbortSignal): void {
    this.#show();
    this.#pace.start();
    void this.#complete(this.#memory, signal);
  }

  #lose(code: ErrorCode): void {
    this.#pace.stop();
    this.#clock.stop();
    this.#error = code;
    this.#state = this.#shown === null ? 'unreachable' : 'cut';
  }

  /** After the computer slept, the connection may be dead without saying so. Another one is opened at once. */
  #wakeUp(): void {
    this.#lose('unreachable');
    this.#feed?.abort();
  }

  /** Asks for the rounds that a snapshot leaves out and that the strip needs. */
  async #complete(memory: Memory, signal: AbortSignal): Promise<void> {
    for (let page = 0; page < PAGES && memory.since > this.#firstSecond() * 1_000; page++) {
      const before = memory.askBefore;
      if (before === null) return;

      const answer = await this.#chain.rounds(before).catch(() => null);
      if (answer === null || signal.aborted || memory !== this.#memory) return;

      memory.addOlder(answer.value.items);
      if (answer.value.next === null) return;
    }
  }

  /** The oldest second of the strip. */
  #firstSecond(): number {
    return Math.floor(this.#clock.now() / 1_000) - SECONDS + 1;
  }

  #move(): void {
    const second = Math.floor(this.#clock.now() / 1_000);
    const shown = this.#shown === null ? null : Math.floor(this.#shown.at / 1_000);

    if (second !== shown) this.#show();
    else if (this.#holders === 0) this.#seconds = this.#latestSeconds();
  }

  /** Shows the latest state, unless something holds the screen. What was never shown cannot be held. */
  #show(): void {
    const status = this.#memory.status();
    if (status === null || (this.#holders > 0 && this.#shown !== null)) return;

    this.#seconds = this.#latestSeconds();
    this.#shown = {
      status,
      validators: this.#memory.validators(),
      rounds: this.#memory.rounds(),
      transactions: this.#memory.transactions,
      at: this.#clock.now(),
      late: this.#memory.isLate(),
    };
  }

  #latestSeconds(): Second[] {
    return bySecond(this.#memory.rounds(), this.#memory.known, this.#clock.now(), SECONDS);
  }
}
