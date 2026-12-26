/** Waits until the page is visible, or until the signal says that waiting is useless. */
export function untilVisible(signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const check = () => {
      if (document.hidden && !signal.aborted) return;
      document.removeEventListener('visibilitychange', check);
      signal.removeEventListener('abort', check);
      resolve();
    };

    document.addEventListener('visibilitychange', check);
    signal.addEventListener('abort', check);
    check();
  });
}
