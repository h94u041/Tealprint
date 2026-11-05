// Folding a block's history (newest first): once there are 15 entries or
// more, the newest ten or so stay as they are and the rest fold into one
// "history" row named after its biggest change. Folding only hides: an open
// fold shows its entries again, folding the older ones once more if needed.

export const FOLD_AT = 15;
const KEEP = 10;
const KEEP_MIN = 8;
const KEEP_MAX = 14;

export interface Foldable {
  id?: string;
  seq: number;
  at: string;
  kind: string;
  title: string;
  counts?: Record<string, number>;
  changes?: unknown[];
}

export type Row<E> =
  | { kind: "entry"; entry: E }
  | { kind: "fold"; key: string; title: string; entries: E[]; open: boolean };

/** How big a change is: the files, packages and commands it touched. */
export function size(e: Foldable): number {
  const counted = Object.values(e.counts ?? {}).reduce((a, b) => a + b, 0);
  return counted || (e.changes?.length ?? 0);
}

/** The biggest change; on a tie, the newer one. */
export function biggest<E extends Foldable>(entries: E[]): E {
  return entries.reduce((best, e) => (size(e) > size(best) ? e : best), entries[0]);
}

/** How many of the newest entries stay unfolded: a cut where the day changes,
 * else right after a construction, else ten. */
export function keep(entries: Foldable[]): number {
  if (entries.length < FOLD_AT) return entries.length;
  const day = (e: Foldable) => e.at.slice(0, 10);
  const near = (ok: (s: number) => boolean) => {
    for (let d = 0; d <= KEEP_MAX - KEEP_MIN; d++) {
      for (const s of [KEEP - d, KEEP + d]) {
        if (s >= KEEP_MIN && s <= KEEP_MAX && ok(s)) return s;
      }
    }
    return 0;
  };
  return near((s) => day(entries[s - 1]) !== day(entries[s])) || near((s) => entries[s - 1].kind === "construction") || KEEP;
}

/** The rows to show; open lists the folds the user opened. */
export function fold<E extends Foldable>(entries: E[], open: Set<string>): Row<E>[] {
  const n = keep(entries);
  const rows: Row<E>[] = entries.slice(0, n).map((entry) => ({ kind: "entry", entry }));
  const rest = entries.slice(n);
  if (rest.length === 0) return rows;
  const key = `fold-${rest[0].id ?? rest[0].seq}`;
  rows.push({ kind: "fold", key, title: biggest(rest).title, entries: rest, open: open.has(key) });
  if (open.has(key)) rows.push(...fold(rest, open));
  return rows;
}
