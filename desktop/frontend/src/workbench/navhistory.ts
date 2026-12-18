// 上一處 and 下一處: where you have been, like a browser's back and forward. Going
// somewhere new forgets what was ahead. Pure, so the rules are easy to test; it holds
// the tab itself, so a tab you closed opens again when you go back to it.

export interface Nav<T> {
  past: T[];
  now: T | null;
  future: T[];
}

export const NAV_LIMIT = 100;

export const emptyNav = <T>(): Nav<T> => ({ past: [], now: null, future: [] });

/** You are now at x. Being at the same place again is not a step. */
export function visit<T>(n: Nav<T>, x: T, key: (t: T) => string): Nav<T> {
  if (n.now !== null && key(n.now) === key(x)) return n.now === x ? n : { ...n, now: x };
  const past = n.now === null ? n.past : [...n.past, n.now];
  return { past: past.slice(-NAV_LIMIT), now: x, future: [] };
}

export function goBack<T>(n: Nav<T>): Nav<T> {
  if (n.past.length === 0 || n.now === null) return n;
  return { past: n.past.slice(0, -1), now: n.past[n.past.length - 1], future: [n.now, ...n.future] };
}

export function goForward<T>(n: Nav<T>): Nav<T> {
  if (n.future.length === 0 || n.now === null) return n;
  return { past: [...n.past, n.now], now: n.future[0], future: n.future.slice(1) };
}
