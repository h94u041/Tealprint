import { useSyncExternalStore } from "react";
import type { ActionEvent, SkeletonNode } from "../api/client";

// What just changed, floating up from the block like a game's damage numbers
// (item 6): +12 −3 when the builder edits a file of a feature, +檔案, −檔案,
// +套件. They rise and fade in a few seconds; the containing blocks show them
// too, so a folded area or the 3D map at any level still tells you.

export interface Float {
  key: number;
  text: string;
  /** The file or package it is about. */
  about: string;
  tone: "add" | "del" | "mod" | "pkg";
}

const LIFE = 2800;
let floats: { block: string; f: Float; until: number }[] = [];
let byBlock = new Map<string, Float[]>();
const listeners = new Set<() => void>();
let next = 1;
let seen = -1; // the last event already shown; -1: not started (history is not replayed)

function publish() {
  const now = Date.now();
  floats = floats.filter((x) => x.until > now);
  const m = new Map<string, Float[]>();
  for (const x of floats) m.set(x.block, [...(m.get(x.block) ?? []), x.f]);
  byBlock = m;
  listeners.forEach((l) => l());
}

/** How many lines a mark adds and takes away: from its diff, or its content. */
export function lineCounts(op: string, detail: string): { add: number; del: number } {
  const lines = (detail ?? "").split("\n");
  if (op === "modify") {
    let add = 0;
    let del = 0;
    for (const l of lines) {
      if (l.startsWith("+++") || l.startsWith("---")) continue;
      if (l.startsWith("+")) add++;
      else if (l.startsWith("-")) del++;
    }
    return { add, del };
  }
  if (op === "add") return { add: detail ? lines.length : 0, del: 0 };
  return { add: 0, del: 0 };
}

/** The words that float for one mark. */
export function floatOf(op: string, path: string, detail: string): Omit<Float, "key"> | null {
  const about = (path ?? "").split(/[\\/]/).pop() ?? "";
  switch (op) {
    case "add": {
      const { add } = lineCounts(op, detail);
      return { text: add ? `+${add}` : "+檔案", about, tone: "add" };
    }
    case "modify": {
      const { add, del } = lineCounts(op, detail);
      const text = [add ? `+${add}` : "", del ? `−${del}` : ""].filter(Boolean).join(" ") || "±";
      return { text, about, tone: add && del ? "mod" : del ? "del" : "add" };
    }
    case "delete":
      return { text: "−檔案", about, tone: "del" };
    case "install":
      return { text: "+套件", about: path, tone: "pkg" };
    case "uninstall":
      return { text: "−套件", about: path, tone: "del" };
  }
  return null;
}

/**
 * Takes the construction's events: the marks newer than what was shown
 * float on their blocks and every block containing them. The first call only
 * notes where the record is (what happened before is not replayed).
 */
export function takeEvents(events: ActionEvent[], nodes: SkeletonNode[]) {
  const last = events.reduce((m, e) => Math.max(m, e.seq), seen);
  if (seen < 0) {
    seen = last;
    return;
  }
  const fresh = events.filter((e) => e.seq > seen && e.type === "ChangeMarked");
  seen = Math.max(seen, last);
  if (!fresh.length) return;
  const parent = new Map(nodes.map((n) => [n.id, n.parent]));
  const now = Date.now();
  for (const e of fresh) {
    const p = e.payload ?? {};
    const f = floatOf(String(p.op ?? ""), String(p.path ?? ""), String(p.detail ?? ""));
    if (!f) continue;
    const key = next++;
    const blocks = new Set<string>();
    for (let id of (p.blocks ?? []) as string[]) {
      blocks.add(id);
      for (let i = 0; i < 32 && parent.get(id); i++) blocks.add((id = parent.get(id)!));
    }
    for (const b of blocks) floats.push({ block: b, f: { ...f, key }, until: now + LIFE });
  }
  publish();
  window.setTimeout(publish, LIFE + 50);
}

/** The floats on each block now. */
export function useFloats(): Map<string, Float[]> {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => byBlock,
  );
}
