// The map of documents: what they link to, written down, and what can be worked out
// from the blocks and intents they share, which says it was worked out. Pure, so the
// rules are easy to test; DocGraph.tsx draws it.

import type { TigDocGraph, TigRelations } from "../api/client";

export interface SharedBlock {
  id: string;
  name: string;
}

export interface SharedRelation {
  from: string;
  to: string;
  kind: string;
  state: string;
}

/** Two documents that have something to do with each other though neither links to the other. */
export interface Inferred {
  a: string;
  b: string;
  blocks: SharedBlock[];
  relations: SharedRelation[];
}

const pair = (x: string, y: string): [string, string] => (x < y ? [x, y] : [y, x]);

/** Works out which documents go together: the same block, or intents said to be related. */
export function inferred(rel: TigRelations | null): Inferred[] {
  if (!rel) return [];
  const out = new Map<string, Inferred>();
  const entry = (x: string, y: string) => {
    const [a, b] = pair(x, y);
    const key = `${a}\n${b}`;
    let e = out.get(key);
    if (!e) out.set(key, (e = { a, b, blocks: [], relations: [] }));
    return e;
  };
  const docsOfBlock = new Map<string, Set<string>>();
  const docOfIntent = new Map<string, string>();
  for (const s of rel.sentences) {
    for (const b of s.blocks ?? []) {
      if (!docsOfBlock.has(b)) docsOfBlock.set(b, new Set());
      docsOfBlock.get(b)!.add(s.path);
    }
    for (const i of s.intents ?? []) docOfIntent.set(i.short, s.path);
  }
  const names = new Map(rel.blocks.map((b) => [b.id, b.name]));
  for (const [id, docs] of docsOfBlock) {
    const list = [...docs].sort();
    for (let i = 0; i < list.length; i++) {
      for (let j = i + 1; j < list.length; j++) entry(list[i], list[j]).blocks.push({ id, name: names.get(id) ?? id });
    }
  }
  const seen = new Set<string>();
  for (const s of rel.sentences) {
    for (const i of s.intents ?? []) {
      for (const r of i.relations ?? []) {
        const there = docOfIntent.get(r.with);
        if (!there || there === s.path) continue;
        // Said once, it shows on both intents: count it once.
        const from = r.incoming ? r.with : i.short;
        const to = r.incoming ? i.short : r.with;
        const key = `${from}>${to}>${r.kind}`;
        if (seen.has(key)) continue;
        seen.add(key);
        entry(s.path, there).relations.push({ from, to, kind: r.kind, state: r.state });
      }
    }
  }
  return [...out.values()];
}

/** Why two documents go together, in words. */
export function inferredWords(e: Inferred): string {
  const parts: string[] = [];
  if (e.blocks.length) parts.push(`共用 ${e.blocks.length} 個積木`);
  if (e.relations.length) parts.push(`意圖相關 ${e.relations.length} 項`);
  return parts.join("、");
}

export interface Placed {
  x: number;
  y: number;
}

export const NODE_W = 230;
export const NODE_H = 92;
const GAP_X = 110;
const GAP_Y = 26;

/** Where each document stands: columns by how many links from the main one; what links cannot reach goes last. */
export function layout(docs: TigDocGraph["docs"], links: TigDocGraph["links"]): { at: Map<string, Placed>; width: number; height: number } {
  const level = new Map<string, number>();
  const start = docs.find((d) => d.main)?.path ?? docs[0]?.path;
  if (start) {
    level.set(start, 0);
    const queue = [start];
    while (queue.length) {
      const from = queue.shift()!;
      for (const l of links) {
        if (l.from === from && !level.has(l.to)) {
          level.set(l.to, level.get(from)! + 1);
          queue.push(l.to);
        }
      }
    }
  }
  const deepest = Math.max(0, ...level.values());
  const columns = new Map<number, string[]>();
  for (const d of docs) {
    const c = level.get(d.path) ?? deepest + 1;
    columns.set(c, [...(columns.get(c) ?? []), d.path]);
  }
  const at = new Map<string, Placed>();
  let width = 0;
  let height = 0;
  for (const [c, list] of columns) {
    const x = c * (NODE_W + GAP_X);
    list.forEach((path, i) => at.set(path, { x, y: i * (NODE_H + GAP_Y) }));
    width = Math.max(width, x + NODE_W);
    height = Math.max(height, list.length * (NODE_H + GAP_Y) - GAP_Y);
  }
  return { at, width, height };
}

/** The line between two documents: from the edge of one card to the edge of the other. */
export function edgePath(a: Placed, b: Placed): { d: string; mid: Placed } {
  const leftToRight = a.x <= b.x;
  const same = a.x === b.x;
  if (same) {
    const x = a.x + NODE_W;
    const y1 = a.y + NODE_H / 2;
    const y2 = b.y + NODE_H / 2;
    const bend = x + 60;
    return { d: `M ${x} ${y1} C ${bend} ${y1}, ${bend} ${y2}, ${x} ${y2}`, mid: { x: x + 45, y: (y1 + y2) / 2 } };
  }
  const x1 = leftToRight ? a.x + NODE_W : a.x;
  const x2 = leftToRight ? b.x : b.x + NODE_W;
  const y1 = a.y + NODE_H / 2;
  const y2 = b.y + NODE_H / 2;
  const bend = Math.max(40, Math.abs(x2 - x1) / 2) * (leftToRight ? 1 : -1);
  return { d: `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`, mid: { x: (x1 + x2) / 2, y: (y1 + y2) / 2 } };
}
