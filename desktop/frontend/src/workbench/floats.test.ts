// The floating numbers of what changed (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import { floatOf, lineCounts } from "./floats.ts";

test("a diff counts its added and removed lines, not its headers", () => {
  const diff = "--- a/src/hello.js\n+++ b/src/hello.js\n@@\n const a = 1;\n-const b = 2;\n+const b = 3;\n+const c = 4;";
  assert.deepEqual(lineCounts("modify", diff), { add: 2, del: 1 });
  assert.deepEqual(floatOf("modify", "src/hello.js", diff), { text: "+2 −1", about: "hello.js", tone: "mod" });
});

test("new files, deletions and packages", () => {
  assert.deepEqual(floatOf("add", "a/b.ts", "x\ny\nz"), { text: "+3", about: "b.ts", tone: "add" });
  assert.equal(floatOf("delete", "a/b.ts", "")?.text, "−檔案");
  assert.deepEqual(floatOf("install", "three", ""), { text: "+套件", about: "three", tone: "pkg" });
  assert.equal(floatOf("command", "x", ""), null);
});
