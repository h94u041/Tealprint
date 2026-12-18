// Notices (U4 of the 2026-11-20 plan): what an action did, said once in the
// corner like VS Code's notifications. A plain store so any screen can say
// something, and the corner shows it. Pure, so it is tested.

export type Tone = "ok" | "error" | "info";

export interface Notice {
  id: number;
  tone: Tone;
  /** What happened (an error: errorWords' string). */
  text: string;
  /** Takes it back (a removed button comes back). */
  undo?: () => Promise<unknown>;
  /** When it goes away by itself (ms after it came); errors stay until closed. */
  stay?: number;
}

const OK_STAY = 4000;
const UNDO_STAY = 8000;
const MAX = 4;

let list: Notice[] = [];
let next = 1;
const subs = new Set<() => void>();
const timers = new Map<number, ReturnType<typeof setTimeout>>();

function changed() {
  for (const f of subs) f();
}

/** Says something in the corner; the same words twice in a row are said once. */
export function notify(n: { tone: Tone; text: string; undo?: () => Promise<unknown> }): number {
  const same = list.find((x) => x.text === n.text && x.tone === n.tone);
  if (same) dismiss(same.id);
  const stay = n.tone === "error" ? undefined : n.undo ? UNDO_STAY : OK_STAY;
  const notice: Notice = { id: next++, ...n, stay };
  const all = [...list, notice];
  for (const old of all.slice(0, -MAX)) {
    clearTimeout(timers.get(old.id));
    timers.delete(old.id);
  }
  list = all.slice(-MAX);
  if (stay) timers.set(notice.id, setTimeout(() => dismiss(notice.id), stay));
  changed();
  return notice.id;
}

export function dismiss(id: number) {
  const t = timers.get(id);
  if (t) clearTimeout(t);
  timers.delete(id);
  if (!list.some((n) => n.id === id)) return;
  list = list.filter((n) => n.id !== id);
  changed();
}

/** For useSyncExternalStore. */
export function subscribe(f: () => void) {
  subs.add(f);
  return () => {
    subs.delete(f);
  };
}

export const notices = () => list;
