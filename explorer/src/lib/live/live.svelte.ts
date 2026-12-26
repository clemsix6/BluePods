import { ChainError, codeOf, type ErrorCode } from '../chain/errors.ts';
import type { Chain, News, Round, Status, Tx, Validator } from '../chain/types.ts';
import { NodeClock } from './clock.ts';
import { Memory } from './memory.ts';
import { bySecond, type Second } from './seconds.ts';
import { sleep } from './sleep.ts';

/** What a page shows of the network. It is replaced whole, so its parts never contradict each other. */
export interface Shown {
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

/** The pace of the strip. `shown` moves on one step out of four, when the clock of the node changes second. */
const STEP = 250;

/** What updates do not carry is asked for, at this pace. */
const STATUS_EVERY = 5_000;
const VALIDATORS_EVERY = 30_000;

/** Without news for this long, the feed is cut. */
const SILENCE = 10_000;

/** The waits before each new attempt. The last one repeats. */
const WAITS = [1_000, 2_000, 4_000, 8_000];

/** How many pages of rounds are asked for, at most, to complete a snapshot. */
const PAGES = 5;

/**
 * The network as it lives on the screen. What arrives is remembered at once, and shown at the pace of the screen:
 * the network speaks faster than anyone can read.
 */
export class Live {
  readonly #chain: Chain;
  readonly #clock = new NodeClock();
  #memory = new Memory();

  #shown = $state.raw<Shown | null>(null);
  #seconds = $state.raw<Second[]>([]);
  #state = $state<LiveState>('connecting');
  #error = $state<ErrorCode | null>(null);

  /** How many parts of the page ask that nothing moves. */
  #holders = 0;
  /** Stops the work in progress, `null` when there is none. */
  #work: AbortController | null = null;
  /** The next step of the screen. */
  #step: ReturnType<typeof setTimeout> | undefined;
  /** Ends the wait before the next attempt. */
  #hurry: (() => void) | null = null;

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
    follow();

    return () => {
      document.removeEventListener('visibilitychange', follow);
      this.#rest();
    };
  }

  /** Keeps the screen still until as many calls to `release`. */
  hold(): void {
    this.#holders++;
  }

  release(): void {
    this.#holders = Math.max(0, this.#holders - 1);
    this.#show();
  }

  /** Tries again now, when an attempt is being waited for. */
  retry(): void {
    this.#hurry?.();
  }

  #wake(): void {
    if (this.#work !== null) return;

    this.#work = new AbortController();
    void this.#keepFollowing(this.#work.signal);
  }

  #rest(): void {
    this.#work?.abort();
    this.#work = null;
    clearTimeout(this.#step);
  }

  /** Follows the feed, and starts again each time it is lost. */
  async #keepFollowing(signal: AbortSignal): Promise<void> {
    for (let failures = 0; !signal.aborted; failures++) {
      try {
        await this.#follow(signal, () => (failures = 0));
      } catch (error) {
        if (!signal.aborted) this.#lose(codeOf(error));
      }
      if (signal.aborted) return;

      const wait = new AbortController();
      this.#hurry = () => wait.abort();
      await sleep(WAITS[Math.min(failures, WAITS.length - 1)], AbortSignal.any([signal, wait.signal]));
      this.#hurry = null;
    }
  }

  /** Records what the feed says until it is lost. */
  async #follow(work: AbortSignal, onNews: () => void): Promise<void> {
    const feed = this.#chain.live()[Symbol.asyncIterator]();
    const ended = new AbortController();
    const signal = AbortSignal.any([work, ended.signal]);
    signal.addEventListener('abort', () => void feed.return?.().catch(() => {}));

    void this.#every(STATUS_EVERY, signal, async () => {
      const { value } = await this.#chain.status();
      if (!signal.aborted) this.#memory.setStatus(value);
    });
    void this.#every(VALIDATORS_EVERY, signal, async () => {
      const { value } = await this.#chain.validators();
      if (!signal.aborted) this.#memory.setValidators(value);
    });

    try {
      while (true) {
        const news = await nextOf(feed);
        if (signal.aborted) return;
        onNews();
        this.#take(news, signal);
      }
    } finally {
      ended.abort();
    }
  }

  async #every(delay: number, signal: AbortSignal, ask: () => Promise<void>): Promise<void> {
    while (true) {
      await sleep(delay, signal);
      if (signal.aborted) return;

      // The feed is what tells that the network is lost. Here, the next answer will do.
      await ask().catch(() => {});
    }
  }

  #take(news: News, signal: AbortSignal): void {
    // The former memory may still be filled by an answer that comes late: a snapshot starts another one.
    if (news.kind === 'snapshot') this.#memory = new Memory();
    this.#memory.take(news);
    if (this.#memory.arrivedAt !== null) this.#clock.observe(this.#memory.arrivedAt);
    this.#clock.resume();
    this.#memory.drop(this.#firstSecond() * 1_000);

    this.#state = 'live';
    this.#error = null;

    if (news.kind === 'snapshot') {
      this.#show();
      this.#scheduleStep();
      void this.#complete(this.#memory, signal);
    }
  }

  #lose(code: ErrorCode): void {
    clearTimeout(this.#step);
    this.#clock.stop();
    this.#error = code;
    this.#state = this.#shown === null ? 'unreachable' : 'cut';
  }

  /** Asks for the rounds that a snapshot leaves out and that the strip needs. */
  async #complete(memory: Memory, signal: AbortSignal): Promise<void> {
    for (let page = 0; page < PAGES && memory.since > this.#firstSecond() * 1_000; page++) {
      if (memory.oldest === null) return;

      const answer = await this.#chain.rounds(memory.oldest).catch(() => null);
      if (answer === null || signal.aborted || memory !== this.#memory) return;

      memory.addOlder(answer.value.items);
      if (answer.value.next === null) return;
    }
  }

  /** The oldest second of the strip. */
  #firstSecond(): number {
    return Math.floor(this.#clock.now() / 1_000) - SECONDS + 1;
  }

  /** The steps follow the clock of the node, so that all that moves on a second moves together. */
  #scheduleStep(): void {
    clearTimeout(this.#step);
    this.#step = setTimeout(
      () => {
        this.#move();
        this.#scheduleStep();
      },
      STEP - (this.#clock.now() % STEP),
    );
  }

  #move(): void {
    const second = Math.floor(this.#clock.now() / 1_000);
    const shown = this.#shown === null ? null : Math.floor(this.#shown.at / 1_000);

    if (second !== shown) this.#show();
    else if (this.#holders === 0) this.#seconds = this.#latestSeconds();
  }

  /** Shows the latest state, unless something holds the screen. */
  #show(): void {
    const { status } = this.#memory;
    if (this.#holders > 0 || status === null) return;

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
    return bySecond(this.#memory.rounds(), this.#memory.since, this.#clock.now(), SECONDS);
  }
}

/** The next news of a feed. One that says nothing for too long, or that ends, is lost. */
function nextOf(feed: AsyncIterator<News>): Promise<News> {
  return new Promise((resolve, reject) => {
    const lost = () => reject(new ChainError('unreachable'));
    const timer = setTimeout(lost, SILENCE);

    feed
      .next()
      .then(({ done, value }) => (done ? lost() : resolve(value)), reject)
      .finally(() => clearTimeout(timer));
  });
}
