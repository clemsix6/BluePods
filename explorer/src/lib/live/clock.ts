/** Below this, in milliseconds, an arrival that seems to go back only means that the network was quiet. */
const QUIET = 2_000;

/**
 * The clock of the node, told by what it received and by the time passed since. The clock of the visitor may be
 * wrong and is never read: only a stopwatch is.
 */
export class NodeClock {
  /** What to add to the stopwatch to get the clock of the node, `null` before anything arrived. */
  #offset: number | null = null;
  #stoppedAt: number | null = null;

  /**
   * Learns that something had been received at a moment, in milliseconds. News travels for a while, more or less
   * long, so the one that travelled least is right.
   */
  observe(receivedAt: number): void {
    const offset = receivedAt - performance.now();
    const back = this.#offset === null ? 0 : this.#offset - offset;
    if (this.#offset === null || back < 0 || back > QUIET) this.#offset = offset;
  }

  now(): number {
    return this.#stoppedAt ?? this.#running();
  }

  /** While nothing arrives, the time of the node is the one it had. */
  stop(): void {
    this.#stoppedAt ??= this.#running();
  }

  resume(): void {
    this.#stoppedAt = null;
  }

  /** A node that has not received anything tells no time. That of the visitor is all there is. */
  #running(): number {
    return performance.now() + (this.#offset ?? performance.timeOrigin);
  }
}
