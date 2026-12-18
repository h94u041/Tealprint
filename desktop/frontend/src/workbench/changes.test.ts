import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { EVENT_TOPICS, NODE_TOPICS, NodeKinds, TOPICS, bump, noCounts, sumOf, topicsOf } from "./changes.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const core = path.resolve(here, "../../../../");

function goFiles(dir: string, out: string[] = []): string[] {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) goFiles(p, out);
    else if (e.name.endsWith(".go") && !e.name.endsWith("_test.go")) out.push(p);
  }
  return out;
}

test("every event type the core writes says what it changes", () => {
  // The names the core writes events under: Type fields, recordAction's second
  // word, and the constants named for events.
  const found = new Set<string>();
  const patterns = [/Type:\s*"([A-Z][A-Za-z]+)"/g, /recordAction\([^"\n]*"([A-Z][A-Za-z]+)"/g, /(?:Event\w*|IgnoredEvent)\s*=\s*"([A-Z][A-Za-z]+)"/g];
  for (const dir of ["internal", "cmd", "capabilities"]) {
    for (const f of goFiles(path.join(core, dir))) {
      const src = fs.readFileSync(f, "utf8");
      for (const re of patterns) for (const m of src.matchAll(re)) found.add(m[1]);
    }
  }
  assert.ok(found.has("ActionStarted") && found.has("HandGate") && found.has("LLMTranscript"), `the scan finds the core's events: ${[...found].join(" ")}`);
  const nodeOrEdge = /^(Node|Edge)(Created|Updated|Confirmed|Removed)$/;
  // Commands (CreateNode, …) are not events.
  const commands = /^(Create|Update|Confirm|Remove)(Node|Edge)$|^SwitchCapability$/;
  const unknown = [...found].filter((t) => !EVENT_TOPICS[t] && !NODE_TOPICS[t] && !nodeOrEdge.test(t) && !commands.test(t));
  assert.deepEqual(unknown, [], "add these to EVENT_TOPICS (or NODE_TOPICS) in changes.ts");
});

test("every node type of the core's registry says what it changes", () => {
  const src = fs.readdirSync(path.join(core, "internal/types")).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"));
  const names = new Set<string>();
  for (const f of src) for (const m of fs.readFileSync(path.join(core, "internal/types", f), "utf8").matchAll(/Name:\s*"([A-Z][A-Za-z]+)"/g)) names.add(m[1]);
  assert.ok(names.has("Block") && names.has("Document"));
  assert.deepEqual([...names].filter((n) => !NODE_TOPICS[n]), []);
});

test("a button run changes the buttons only; a document changes documents and tig", () => {
  assert.deepEqual(topicsOf({ type: "ActionStarted", stream: "action" }), ["buttons"]);
  assert.deepEqual(topicsOf({ type: "DocumentWritten", stream: "action" }), ["docs", "tig", "files"]);
  assert.deepEqual(topicsOf({ type: "LLMCalled", stream: "action" }), ["usage"]);
});

test("a node event changes what its type changes, learned from when the node was made", () => {
  const kinds = new NodeKinds();
  const made = { type: "NodeCreated", stream: "domain", payload: { id: "d1", type: "Document", attrs: {} } };
  kinds.learn(made);
  assert.deepEqual(topicsOf(made, kinds), NODE_TOPICS.Document);
  assert.deepEqual(topicsOf({ type: "NodeUpdated", stream: "domain", payload: { id: "d1", attrs: {} } }, kinds), NODE_TOPICS.Document);
  kinds.learn({ type: "NodeCreated", stream: "domain", payload: { id: "r1", type: "Request" } });
  assert.deepEqual(topicsOf({ type: "NodeRemoved", stream: "domain", payload: { id: "r1" } }, kinds), ["blocks", "flow"]);
  // A node whose type is not known: everything.
  assert.deepEqual(topicsOf({ type: "NodeUpdated", stream: "domain", payload: { id: "x" } }, kinds), TOPICS);
});

test("an event nobody told this table about changes everything", () => {
  assert.deepEqual(topicsOf({ type: "SomethingNew", stream: "action" }), TOPICS);
});

test("counts: a topic's number moves only when it changed", () => {
  let c = noCounts();
  const docs = sumOf(c, ["docs", "tig"]);
  const buttons = sumOf(c, ["buttons"]);
  c = bump(c, ["buttons", "buttons"]);
  assert.equal(sumOf(c, ["docs", "tig"]), docs);
  assert.equal(sumOf(c, ["buttons"]), buttons + 1);
});
