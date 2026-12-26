import type { NodeClock } from './clock.ts';

/** How long a step of the screen lasts, in milliseconds. */
const STEP = 250;

/** Between two steps, more than this on the clock of the visitor means that the computer slept, in milliseconds. */
const ASLEEP = 10_000;

/** The steps of the screen. They follow the clock of the node, so that all that moves on a second moves together. */
export class Pace {
  readonly #clock: NodeClock;
  readonly #onStep: () => void;
  readonly #onSleep: () => void;
  #timer: ReturnType<typeof setTimeout> | undefined;
  /** The clock of the visitor at the last step. It is compared with itself only. */
  #readAt = 0;

  /** `onSleep` is called instead of `onStep` when the computer slept, and the steps then stop. */
  constructor(clock: NodeClock, onStep: () => void, onSleep: () => void) {
    this.#clock = clock;
    this.#onStep = onStep;
    this.#onSleep = onSleep;
  }

  start(): void {
    this.stop();
    this.#readAt = Date.now();
    this.#schedule();
  }

  stop(): void {
    clearTimeout(this.#timer);
  }

  #schedule(): void {
    this.#timer = setTimeout(() => this.#step(), this.#clock.until(STEP));
  }

  #step(): void {
    const before = this.#readAt;
    this.#readAt = Date.now();
    if (this.#readAt - before > ASLEEP) return this.#onSleep();

    this.#onStep();
    this.#schedule();
  }
}
