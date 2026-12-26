/** How long the clock goes on without an arrival, in milliseconds: longer than a quiet network rests. */
const ALONE = 2_000;

/**
 * The clock of the node, told by what it received and by the time passed since. The clock of the visitor may be
 * wrong and is never read: only a stopwatch is.
 */
export class NodeClock {
  /** What to add to the stopwatch to get the clock of the node, `null` before anything arrived. */
  #offset: number | null = null;
  /** The latest arrival, in milliseconds. */
  #arrivedAt = -Infinity;
  #stoppedAt: number | null = null;

  /**
   * Learns that something had been received at a moment, in milliseconds. News travels for a while, more or less
   * long, so the one that travelled least is right.
   */
  observe(receivedAt: number): void {
    this.#offset = Math.max(this.#offset ?? -Infinity, receivedAt - performance.now());
    this.#arrivedAt = Math.max(this.#arrivedAt, receivedAt);
  }

  /** Without an arrival it soon stands still: nothing is dated much later than what is known. */
  now(): number {
    if (this.#stoppedAt !== null) return this.#stoppedAt;

    return this.#offset === null ? this.#running() : Math.min(this.#running(), this.#arrivedAt + ALONE);
  }

  /** The time left before the next multiple of a step, in milliseconds. It goes on while the clock stands still. */
  until(step: number): number {
    return step - (this.#running() % step);
  }

  /** While nothing arrives, the time of the node is the one it had. */
  stop(): void {
    this.#stoppedAt = this.now();
  }

  /** Runs again from nothing: another node, with another clock, may be the one that answers. */
  restart(): void {
    this.#offset = null;
    this.#arrivedAt = -Infinity;
    this.#stoppedAt = null;
  }

  /** A node that has not received anything tells no time. That of the visitor is all there is. */
  #running(): number {
    return performance.now() + (this.#offset ?? performance.timeOrigin);
  }
}
