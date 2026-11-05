// The editor-group rules (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import * as G from "./groups.ts";

const keys = (l: G.Layout) => l.groups.map((g) => g.tabs.map(G.tabKey).join(",") + (g.active ? `[${g.active}]` : ""));
const t = test;

t("block opens to the right of the graph", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  assert.deepEqual(keys(l), ["graph[graph]", "block:a[block:a]"]);
  assert.equal(l.focus, 1);
  l = G.open(l, { kind: "block", id: "b" });
  assert.deepEqual(keys(l), ["graph[graph]", "block:a,block:b[block:b]"]);
});

t("reopening an open tab shows it where it is", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.activate(l, 0, "graph");
  l = G.open(l, { kind: "block", id: "a" });
  assert.equal(l.groups.length, 2);
  assert.equal(l.focus, 1);
});

t("the steps before construction open on the main screen, beside the graph", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.open(l, { kind: "start" });
  assert.deepEqual(keys(l), ["graph,start[start]", "block:a[block:a]"]);
  assert.equal(l.focus, 0);
});

t("a proposal's questions open on the main screen, a conversation beside it", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "answer", id: "cs1" });
  assert.deepEqual(keys(l), ["graph,answer:cs1[answer:cs1]"]);
  assert.equal(l.focus, 0);
  l = G.open(l, { kind: "session", id: "cs1" });
  assert.deepEqual(keys(l), ["graph,answer:cs1[answer:cs1]", "session:cs1[session:cs1]"]);
  // The questions of no proposal have their own page.
  l = G.open(l, { kind: "answer", id: "" });
  assert.deepEqual(keys(l)[0], "graph,answer:cs1,answer:[answer:]");
});

t("related blocks, files and verifications open on the main screen; a verification's conversation beside it", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.open(l, { kind: "related", id: "cs1" });
  l = G.open(l, { kind: "file", id: "src/main.go" });
  l = G.open(l, { kind: "verify" });
  assert.deepEqual(keys(l)[0], "graph,related:cs1,file:src/main.go,verify[verify]");
  l = G.open(l, { kind: "vchat", id: "v1" });
  assert.deepEqual(keys(l)[1], "block:a,vchat:v1[vchat:v1]");
});

t("without the graph, tabs open in the single group", () => {
  let l = G.single([{ kind: "welcome" }]);
  l = G.open(l, { kind: "settings" });
  assert.deepEqual(keys(l), ["welcome,settings[settings]"]);
});

t("closing the last tab of the right group removes it", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.close(l, "block:a");
  assert.deepEqual(keys(l), ["graph[graph]"]);
  assert.equal(l.focus, 0);
  assert.deepEqual(l.sizes, [1]);
});

t("closing the active tab activates its left neighbour", () => {
  let l = G.single([{ kind: "graph" }, { kind: "settings" }, { kind: "welcome" }]);
  l = G.activate(l, 0, "settings");
  l = G.close(l, "settings");
  assert.deepEqual(keys(l), ["graph,welcome[graph]"]);
});

t("drag to another group and reorder", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.open(l, { kind: "block", id: "b" });
  l = G.move(l, "block:b", 0, "graph");
  assert.deepEqual(keys(l), ["block:b,graph[block:b]", "block:a[block:a]"]);
  l = G.move(l, "block:a", 0);
  assert.deepEqual(keys(l), ["block:b,graph,block:a[block:a]"]);
});

t("drop on an edge splits", () => {
  let l = G.single([{ kind: "graph" }, { kind: "settings" }]);
  l = G.split(l, "settings", 0, "left");
  assert.deepEqual(keys(l), ["settings[settings]", "graph[graph]"]);
  assert.equal(l.focus, 0);
  l = G.split(l, "settings", 1, "right");
  assert.deepEqual(keys(l), ["graph[graph]", "settings[settings]"]);
});

t("a lone tab cannot split off its own group", () => {
  const l = G.single([{ kind: "graph" }]);
  assert.equal(G.split(l, "graph", 0, "right"), l);
});

t("at most four groups; extra splits move instead", () => {
  let l = G.single([{ kind: "graph" }, { kind: "welcome" }, { kind: "settings" }, { kind: "block", id: "a" }, { kind: "block", id: "b" }]);
  l = G.split(l, "welcome", 0, "right");
  l = G.split(l, "settings", 1, "right");
  l = G.split(l, "block:a", 2, "right");
  assert.equal(l.groups.length, 4);
  l = G.split(l, "block:b", 3, "right");
  assert.equal(l.groups.length, 4);
  assert.ok(l.groups[3].tabs.some((x) => G.tabKey(x) === "block:b"));
});

t("retain closes removed blocks everywhere", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  l = G.open(l, { kind: "block", id: "b" });
  l = G.retain(l, (x) => !(x.kind === "block" && x.id === "a"));
  assert.deepEqual(keys(l), ["graph[graph]", "block:b[block:b]"]);
});

t("cycle wraps within the focused group", () => {
  let l = G.single([{ kind: "graph" }, { kind: "welcome" }]);
  l = G.cycle(l, 1);
  assert.equal(l.groups[0].active, "welcome");
  l = G.cycle(l, 1);
  assert.equal(l.groups[0].active, "graph");
  l = G.cycle(l, -1);
  assert.equal(l.groups[0].active, "welcome");
});

t("resize keeps a minimum width", () => {
  let l = G.single([{ kind: "graph" }]);
  l = G.open(l, { kind: "block", id: "a" });
  const r = G.resize(l, 0, 0.2);
  assert.ok(r.sizes[0] > r.sizes[1]);
  assert.equal(G.resize(l, 0, 0.9), l);
});

t("focus follows when a group to the left disappears", () => {
  let l = G.single([{ kind: "graph" }, { kind: "welcome" }]);
  l = G.split(l, "welcome", 0, "left"); // [welcome] [graph]
  l = G.open(l, { kind: "block", id: "a" }); // opens in the last group
  assert.deepEqual(keys(l), ["welcome[welcome]", "graph,block:a[block:a]"]);
  l = G.close(l, "welcome");
  assert.deepEqual(keys(l), ["graph,block:a[block:a]"]);
  assert.equal(l.focus, 0);
});

