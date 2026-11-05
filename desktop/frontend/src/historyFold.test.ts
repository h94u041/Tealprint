// The history folding rules (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import { fold, keep, type Foldable } from "./historyFold.ts";

// n entries, newest first, all on one day unless at() says otherwise.
const make = (n: number, at = (_i: number) => "2026-10-10 12:00", sizeOf = (_i: number) => 1): Foldable[] =>
  Array.from({ length: n }, (_, i) => ({ seq: n - i, at: at(i), kind: "mark", title: `change ${n - i}`, counts: { modify: sizeOf(i) } }));

test("fewer than 15 entries do not fold", () => {
  const rows = fold(make(14), new Set());
  assert.equal(rows.length, 14);
  assert.ok(rows.every((r) => r.kind === "entry"));
});

test("15 entries fold the older ones, named after the biggest change", () => {
  const rows = fold(make(15, undefined, (i) => (i === 12 ? 9 : 1)), new Set());
  assert.equal(rows.length, 11);
  const f = rows[10];
  assert.equal(f.kind, "fold");
  if (f.kind !== "fold") return;
  assert.equal(f.entries.length, 5);
  assert.equal(f.title, "change 3");
  assert.equal(f.open, false);
});

test("on a tie the newer change names the fold", () => {
  const rows = fold(make(15), new Set());
  const f = rows.at(-1)!;
  assert.equal(f.kind === "fold" && f.title, "change 5");
});

test("the cut prefers where the day changes", () => {
  const entries = make(20, (i) => (i < 12 ? "2026-10-10 12:00" : "2026-10-09 12:00"));
  assert.equal(keep(entries), 12);
});

test("then right after a construction", () => {
  const entries = make(20);
  entries[8].kind = "construction";
  assert.equal(keep(entries), 9);
});

test("an open fold shows its entries, folding the older ones again", () => {
  const closed = fold(make(40), new Set());
  const key = closed.at(-1)!.kind === "fold" ? (closed.at(-1) as { key: string }).key : "";
  const rows = fold(make(40), new Set([key]));
  const folds = rows.filter((r) => r.kind === "fold");
  assert.equal(folds.length, 2);
  assert.equal(rows.filter((r) => r.kind === "entry").length, 20);
  // Nothing is lost: opening every fold shows all 40.
  const all = fold(make(40), new Set(folds.map((f) => (f as { key: string }).key).concat("fold-10")));
  assert.equal(all.filter((r) => r.kind === "entry").length, 40);
});
