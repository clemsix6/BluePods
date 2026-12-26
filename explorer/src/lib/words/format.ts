/** What one coin is on screen. The protocol does not fix it, so it is written here and nowhere else. */
export const UNITS_PER_COIN = 1_000_000n;

const SECOND = 1_000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

const numbers = new Intl.NumberFormat('en-US');
const days = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeZone: 'UTC' });

/** An amount in coins, exact to the last unit. */
export function coins(units: bigint): string {
  const digits = UNITS_PER_COIN.toString().length - 1;
  const rest = (units % UNITS_PER_COIN).toString().padStart(digits, '0').replace(/0+$/, '');
  const whole = count(units / UNITS_PER_COIN);

  return rest === '' ? whole : `${whole}.${rest}`;
}

export function count(value: number | bigint): string {
  return numbers.format(value);
}

/** The two ends of an identifier. Anything else, such as a name, stays whole. */
export function short(id: string): string {
  return /^[0-9a-f]{64}$/i.test(id) ? `${id.slice(0, 4)}…${id.slice(-4)}` : id;
}

/** A share from 0 to 1. Below one it never reads 100%. Add shares before writing them, never after. */
export function percent(share: number): string {
  const tenths = Math.round(share * 1_000);
  const shown = share < 1 ? Math.min(tenths, 999) : tenths;

  return `${shown / 10}%`;
}

/** How long ago something happened. A clock slightly ahead reads as now. */
export function ago(ms: number): string {
  if (ms < SECOND) return 'now';
  if (ms < MINUTE) return `${Math.floor(ms / SECOND)} s ago`;
  if (ms < HOUR) return `${Math.floor(ms / MINUTE)} min ago`;
  if (ms < DAY) return `${Math.floor(ms / HOUR)} h ago`;

  return `${plural(Math.floor(ms / DAY), 'day')} ago`;
}

/** A short duration, always with one decimal so that a live figure keeps its width. */
export function seconds(ms: number): string {
  return `${(ms / SECOND).toFixed(1)} s`;
}

/** A date, the same for every visitor wherever they are. */
export function day(date: Date): string {
  return days.format(date);
}

/** How far away a day is. One that has passed reads as `ago` says it. */
export function inTime(ms: number): string {
  if (ms < 0) return ago(-ms);

  return ms < DAY ? 'today' : `in ${plural(Math.floor(ms / DAY), 'day')}`;
}

/** A number of things: "1 day", "30 days". */
export function plural(value: number, one: string): string {
  return `${count(value)} ${one}${value === 1 ? '' : 's'}`;
}

/** A text chosen by a stranger, without the invisible characters that could turn the words around it over. */
export function plain(text: string): string {
  return text.replace(/\p{C}/gu, '');
}
