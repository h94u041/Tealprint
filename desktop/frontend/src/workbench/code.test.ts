import { test as t } from "node:test";
import assert from "node:assert/strict";
import { fileTree, regions, innermost, tokenize, langOf } from "./code.ts";

t("the file tree: folders first, then files, by name", () => {
  const tree = fileTree([{ path: "src/b.ts", block: "x" }, { path: "README.md" }, { path: "src/a/c.ts" }, { path: "src/a.ts" }]);
  assert.deepEqual(tree.dirs.map((d) => d.path), ["src"]);
  assert.deepEqual(tree.files.map((f) => f.path), ["README.md"]);
  const src = tree.dirs[0];
  assert.deepEqual(src.dirs.map((d) => d.path), ["src/a"]);
  assert.deepEqual(src.files.map((f) => f.path), ["src/a.ts", "src/b.ts"]);
  assert.equal(src.files[1].block, "x");
});

t("functions and blocks in brace languages, with signatures over several lines", () => {
  const go = [
    "package main", // 1
    "", // 2
    "// Turn says { not a brace }", // 3
    "func Turn(", // 4
    "\ta int,", // 5
    ") int {", // 6
    '\ts := "}"', // 7
    "\tif a > 1 {", // 8
    "\t\treturn 2", // 9
    "\t}", // 10
    "\treturn 1", // 11
    "}", // 12
  ];
  const rs = regions(go, langOf("main.go"));
  assert.deepEqual(rs.map((r) => [r.start, r.end, r.label]), [
    [4, 12, "func Turn("],
    [8, 10, "if a > 1"],
  ]);
  assert.equal(innermost(rs, 9)?.label, "if a > 1");
  assert.equal(innermost(rs, 11)?.label, "func Turn(");
  assert.equal(innermost(rs, 2), null);
  // Allman braces: the statement above the brace opens it.
  const cs = ["class Cube", "{", "  void Spin()", "  {", "  }", "}"];
  assert.deepEqual(regions(cs, "c").map((r) => [r.start, r.end, r.label]), [
    [1, 6, "class Cube"],
    [3, 5, "void Spin()"],
  ]);
});

t("Python by indentation, Markdown by sections", () => {
  const py = ["def a():", "    x = 1", "", "    if x:", "        pass", "def b():", "    pass"];
  assert.deepEqual(regions(py, "py").map((r) => [r.start, r.end]), [
    [1, 5],
    [4, 5],
    [6, 7],
  ]);
  const md = ["# T", "", "## A", "a", "", "## B", "b", "### B1", "c"];
  assert.deepEqual(regions(md, "md").map((r) => [r.start, r.end, r.label]), [
    [1, 9, "T"],
    [3, 4, "A"],
    [6, 9, "B"],
    [8, 9, "B1"],
  ]);
});

t("colouring: keywords, strings, comments, numbers; block comments carry over lines", () => {
  const toks = tokenize(['const s = "a // b"; // note', "/* one", "two */ return 42"], "c");
  assert.deepEqual(toks[0].filter((x) => x.k).map((x) => [x.k, x.s]), [
    ["kw", "const"],
    ["str", '"a // b"'],
    ["com", "// note"],
  ]);
  assert.deepEqual(toks[1], [{ k: "com", s: "/* one" }]);
  assert.deepEqual(toks[2].filter((x) => x.k).map((x) => [x.k, x.s]), [
    ["com", "two */"],
    ["kw", "return"],
    ["num", "42"],
  ]);
  assert.equal(toks.map((l) => l.map((x) => x.s).join("")).join("\n"), 'const s = "a // b"; // note\n/* one\ntwo */ return 42');
});
