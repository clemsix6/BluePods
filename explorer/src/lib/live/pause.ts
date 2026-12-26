import type { Attachment } from 'svelte/attachments';
import type { Live } from './live.svelte.ts';

/** Keeps the screen still while a mouse is over an element, or the keyboard in it. A finger never does. */
export function pause(live: Live): Attachment<HTMLElement> {
  return (element) => {
    let over = false;
    let inside = false;
    let holding = false;

    const update = (): void => {
      const hold = over || inside;
      if (hold === holding) return;
      holding = hold;
      if (hold) live.hold();
      else live.release();
    };

    const listeners = new AbortController();
    const on = <K extends keyof HTMLElementEventMap>(name: K, react: (event: HTMLElementEventMap[K]) => void) => {
      element.addEventListener(
        name,
        (event) => {
          react(event);
          update();
        },
        { signal: listeners.signal },
      );
    };

    on('pointerenter', (event) => (over = event.pointerType !== 'touch'));
    on('pointerleave', () => (over = false));
    // A click also gives the focus, and would hold the page long after the mouse has left.
    on('focusin', (event) => (inside = (event.target as Element).matches(':focus-visible')));
    on('focusout', (event) => (inside = inside && element.contains(event.relatedTarget as Node | null)));

    return () => {
      listeners.abort();
      over = inside = false;
      update();
    };
  };
}
