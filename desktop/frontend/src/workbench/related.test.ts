import { test as t } from "node:test";
import assert from "node:assert/strict";
import { related, ownBlocks } from "./related.ts";
import type { Skeleton } from "../api/client";

const n = (id: string, parent?: string) => ({ id, type: "Block", name: id.toUpperCase(), layer: 0, revision: 1, provisional: false, actor: "user", parent });
const sk: Skeleton = {
  seq: 1,
  nodes: [n("auth"), n("c-1", "auth"), n("ui"), n("far"), { ...n("note"), type: "Memory" }],
  edges: [
    { id: "e1", type: "contains", from: "auth", to: "c-1" },
    { id: "e2", type: "shares_files", from: "auth", to: "ui" },
    { id: "e5", type: "about", from: "note", to: "auth" },
  ],
};

t("the construction's blocks and the ones sharing files with them", () => {
  const r = related(sk, ["auth"]);
  assert.deepEqual([...r.own], ["auth"]);
  assert.deepEqual([...r.near], ["ui"]);
  assert.deepEqual(r.skeleton.nodes.map((x) => x.id).sort(), ["auth", "ui"]);
  assert.deepEqual(r.skeleton.edges.map((e) => e.id), ["e2"]);
});

t("what a construction touches: its set and where it started", () => {
  assert.deepEqual(ownBlocks({ items: [{ block: "auth" }], scope: ["ui", "auth"] }), ["auth", "ui"]);
});
