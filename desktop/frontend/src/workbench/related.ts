// The related blocks of a construction (spec 28): the blocks in its set, and the
// blocks they share files with. They are drawn on their own, side by side. Pure,
// so the rule is easy to test.
import type { Skeleton } from "../api/client";

export interface Related {
  /** Only the related blocks, each on its own (no parent). */
  skeleton: Skeleton;
  /** The construction's own blocks (lit). */
  own: Set<string>;
  /** The blocks next to them. */
  near: Set<string>;
  /** Each block's area, for telling where it sits on the whole graph. */
  area: Map<string, string>;
}

/** What a ChangeSet touches: the blocks of its set and where it started. */
export function ownBlocks(attrs: Record<string, any>): string[] {
  const ids = [...(attrs.items ?? []).map((it: any) => it.block), ...(attrs.scope ?? [])];
  return [...new Set(ids.filter((x: unknown): x is string => typeof x === "string" && x !== ""))];
}

export function related(sk: Skeleton, own: string[]): Related {
  const byId = new Map(sk.nodes.map((n) => [n.id, n]));
  const isBlock = (id: string) => byId.get(id)?.type === "Block";
  const mine = new Set(own.filter(isBlock));
  const near = new Set<string>();
  for (const e of sk.edges) {
    if (e.type !== "shares_files") continue;
    if (mine.has(e.from) && isBlock(e.to) && !mine.has(e.to)) near.add(e.to);
    if (mine.has(e.to) && isBlock(e.from) && !mine.has(e.from)) near.add(e.from);
  }
  const keep = new Set([...mine, ...near]);
  const area = new Map<string, string>();
  for (const id of keep) {
    let top = byId.get(id)?.parent;
    for (let i = 0; top && byId.get(top)?.parent && i < 32; i++) top = byId.get(top)?.parent;
    if (top && !keep.has(top)) area.set(id, byId.get(top)?.name ?? "");
  }
  const nodes = sk.nodes.filter((n) => keep.has(n.id)).map((n) => ({ ...n, parent: undefined }));
  const edges = sk.edges.filter((e) => e.type === "shares_files" && keep.has(e.from) && keep.has(e.to));
  return { skeleton: { seq: sk.seq, nodes, edges, cyclic: sk.cyclic }, own: mine, near, area };
}
