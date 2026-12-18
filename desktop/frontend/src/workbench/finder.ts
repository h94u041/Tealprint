// Finding anything from one box: what TealPrint can do, and what the project holds.
// A feature found is a feature used: choosing it runs it, so nobody has to know where
// its button is. Pure, so the order is easy to test.

import { refKind } from "./place.ts";

export type FindGroup = "直達" | "功能" | "積木" | "文句" | "意圖" | "commit" | "檔案" | "全文";

const ORDER: FindGroup[] = ["直達", "功能", "積木", "文句", "意圖", "commit", "檔案", "全文"];

export interface Findable {
  id: string;
  group: FindGroup;
  label: string;
  detail?: string;
  /** Other words it goes by, matched but not shown. */
  keywords?: string;
  keys?: string;
  run: () => void;
}

export interface Found extends Findable {
  score: number;
  hits: number[];
}

export interface FoundGroup {
  group: FindGroup;
  total: number;
  items: Found[];
}

/** Fuzzy match: the query's letters in order; returns their positions or null. */
export function fuzzy(text: string, query: string): number[] | null {
  const t = text.toLowerCase();
  const q = query.toLowerCase().replace(/\s+/g, "");
  const hits: number[] = [];
  let from = 0;
  for (const ch of q) {
    const at = t.indexOf(ch, from);
    if (at < 0) return null;
    hits.push(at);
    from = at + 1;
  }
  return hits;
}

/** How far a match spreads: the first matched character to the last. */
export function span(hits: number[]): number {
  return hits.length ? hits[hits.length - 1] - hits[0] : 0;
}

const run = (from: number, n: number) => Array.from({ length: n }, (_, i) => from + i);

/** How well an item matches, lower is better; null when it does not. */
export function score(label: string, q: string, keywords = ""): { score: number; hits: number[] } | null {
  const l = label.toLowerCase();
  const query = q.trim().toLowerCase();
  if (!query) return null;
  if (l === query) return { score: 0, hits: run(0, query.length) };
  if (l.startsWith(query)) return { score: 1, hits: run(0, query.length) };
  const at = l.indexOf(query);
  if (at >= 0) return { score: 2 + at / 1000, hits: run(at, query.length) };
  if (keywords.toLowerCase().includes(query)) return { score: 3, hits: [] };
  // Letters in order, but close together: scattered ones are only noise in a long sentence.
  const hits = fuzzy(label, query);
  const size = query.replace(/\s+/g, "").length;
  if (hits && size >= 2 && span(hits) <= size * 3) return { score: 4 + span(hits) / 1000, hits };
  return null;
}

/** What matches, in groups, the best of each first. A reference someone typed comes first, features next. */
export function rank(q: string, items: Findable[], perGroup = 8): FoundGroup[] {
  const by = new Map<FindGroup, Found[]>();
  for (const it of items) {
    const s = it.group === "直達" ? { score: 0, hits: [] } : score(it.label, q, it.keywords);
    if (!s) continue;
    by.set(it.group, [...(by.get(it.group) ?? []), { ...it, ...s }]);
  }
  const out: FoundGroup[] = [];
  for (const group of ORDER) {
    const list = by.get(group);
    if (!list) continue;
    list.sort((a, b) => a.score - b.score || a.label.length - b.label.length);
    out.push({ group, total: list.length, items: list.slice(0, perGroup) });
  }
  return out;
}

/** The items in the order they are shown, for moving through them with the arrow keys. */
/** The words of a search hit, one line: tig's marks are for tig, not for reading. */
export function excerptWords(excerpt: string): string {
  return excerpt
    .replace(/[ \t]*<tig(?:[ \t]+[A-Za-z][\w-]*="[^"\n]*")*[ \t]*\/>/g, "")
    // The search cuts its excerpt where it likes, sometimes inside a mark.
    .replace(/[ \t]*<tig\b[^>\n]*$/, "")
    .replace(/\s+/g, " ")
    .trim()
    .slice(0, 80);
}

export const flat = (groups: FoundGroup[]) => groups.flatMap((g) => g.items);

export { refKind };
