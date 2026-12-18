import { test as t } from "node:test";
import assert from "node:assert/strict";
import { asFilePath, headingSlug, refKind, resolveLink } from "./place.ts";
import { cutsAName, placeOfToken, scanRefs } from "./refs.ts";
import { clampBox, parseOffsets, travelled } from "./drag.ts";
import { emptyNav, goBack, goForward, NAV_LIMIT, visit } from "./navhistory.ts";
import { excerptWords, flat, rank, score } from "./finder.ts";
import { edgePath, inferred, inferredWords, layout, NODE_W } from "./docmap.ts";

t("a link in a document leads to a path next to that document", () => {
  assert.deepEqual(resolveLink(".tealprint/main.md", "pay.md"), { kind: "path", path: ".tealprint/pay.md" });
  assert.deepEqual(resolveLink(".tealprint/main.md", "./pay.md"), { kind: "path", path: ".tealprint/pay.md" });
  assert.deepEqual(resolveLink(".tealprint/main.md", "../src/cart.ts"), { kind: "path", path: "src/cart.ts" });
  assert.deepEqual(resolveLink("README.md", "src/%E8%B3%BC.ts"), { kind: "path", path: "src/購.ts" });
  assert.deepEqual(resolveLink(".tealprint/main.md", "pay.md#退款"), { kind: "path", path: ".tealprint/pay.md", heading: "退款" });
  assert.deepEqual(resolveLink("README.md", "src/a.ts#L12"), { kind: "path", path: "src/a.ts", line: 12 });
  assert.deepEqual(resolveLink("README.md", "#安裝"), { kind: "anchor", heading: "安裝" });
  assert.deepEqual(resolveLink("docs/a.md", "/README.md"), { kind: "path", path: "README.md" });
});

t("a document cannot make the app go anywhere it should not", () => {
  assert.deepEqual(resolveLink("README.md", "https://example.com/a"), { kind: "web", url: "https://example.com/a" });
  for (const bad of ["javascript:alert(1)", "JAVASCRIPT:alert(1)", "file:///C:/Windows/win.ini", "data:text/html,x", "C:\\Windows\\win.ini", "\\\\server\\share", "//evil.example/x", "vbscript:x", ""]) {
    assert.deepEqual(resolveLink("README.md", bad), { kind: "none" }, bad);
  }
  assert.deepEqual(resolveLink("a.md", "../../etc/passwd"), { kind: "none" }, "out of the project");
  assert.deepEqual(resolveLink("docs/a.md", "../../x"), { kind: "none" });
});

t("a typed reference is told from a word", () => {
  assert.equal(refKind("i7f3a"), "intent");
  assert.equal(refKind("i7f3a#2"), "intent");
  assert.equal(refKind("lc3d4e5:5-14"), "line");
  assert.equal(refKind("ev91c0"), "event");
  assert.equal(refKind("a1b2"), "work");
  assert.equal(refKind(" a1b2 "), "work");
  for (const word of ["購物車", "cart", "i7", "abc", "ighij", ""]) assert.equal(refKind(word), null, word);
});

t("a path written in a reply is told from other words", () => {
  assert.deepEqual(asFilePath("src/cart.ts"), { path: "src/cart.ts" });
  assert.deepEqual(asFilePath("src/cart.ts:12"), { path: "src/cart.ts", line: 12 });
  assert.deepEqual(asFilePath("README.md"), { path: "README.md" });
  for (const no of ["hello", "a b.ts", "../x.ts", "npm test", "v1.2"]) {
    if (no === "v1.2") continue; // looks like a file; it only links when the project has one by that name
    assert.equal(asFilePath(no), null, no);
  }
});

const k = (s: string) => s;

t("going back and forward walks where you have been", () => {
  let n = emptyNav<string>();
  n = visit(n, "a", k);
  n = visit(n, "b", k);
  n = visit(n, "c", k);
  assert.deepEqual(n, { past: ["a", "b"], now: "c", future: [] });
  n = goBack(n);
  assert.deepEqual(n, { past: ["a"], now: "b", future: ["c"] });
  n = goBack(n);
  assert.equal(n.now, "a");
  n = goBack(n);
  assert.equal(n.now, "a", "nothing before the first");
  n = goForward(goForward(n));
  assert.equal(n.now, "c");
  n = goForward(n);
  assert.equal(n.now, "c", "nothing after the last");
});

t("going somewhere new forgets what was ahead; the same place twice is one step", () => {
  let n = emptyNav<string>();
  for (const x of ["a", "b", "b", "b", "c"]) n = visit(n, x, k);
  assert.deepEqual(n.past, ["a", "b"]);
  n = goBack(n);
  n = visit(n, "d", k);
  assert.deepEqual(n, { past: ["a", "b"], now: "d", future: [] });
});

t("the way back is not endless", () => {
  let n = emptyNav<number>();
  for (let i = 0; i < NAV_LIMIT * 2; i++) n = visit(n, i, String);
  assert.equal(n.past.length, NAV_LIMIT);
  assert.equal(n.now, NAV_LIMIT * 2 - 1);
});

const item = (group: any, label: string, more: any = {}) => ({ id: group + label, group, label, run: () => {}, ...more });

t("an exact name beats a name starting with it, which beats one holding it", () => {
  assert.ok(score("文檔", "文檔")!.score < score("文檔關係圖", "文檔")!.score);
  assert.ok(score("文檔關係圖", "文檔")!.score < score("開啟文檔", "文檔")!.score);
  assert.equal(score("購物車保留一週", "刪除"), null);
  assert.equal(score("abc", ""), null);
});

t("scattered letters in a long sentence do not count; other names do", () => {
  assert.equal(score("文句和程式碼的對照還沒有完成的項目", "文項"), null, "too far apart");
  assert.notEqual(score("開啟文檔關係圖", "文關"), null);
  assert.notEqual(score("顯示問題", "tig 檢視", "tig 檢視 問題面板"), null);
});

t("a reference comes first, features next, then what the project holds", () => {
  const groups = rank("購物", [
    item("檔案", "src/購物.ts"),
    item("積木", "購物車"),
    item("功能", "開啟購物功能"),
    item("文句", "購物車保留一週。"),
    item("直達", "打開 i7f3a"),
    item("積木", "帳號"),
  ]);
  assert.deepEqual(groups.map((g) => g.group), ["直達", "功能", "積木", "文句", "檔案"]);
  assert.deepEqual(flat(groups).map((f) => f.label), ["打開 i7f3a", "開啟購物功能", "購物車", "購物車保留一週。", "src/購物.ts"]);
});

t("each group shows a few, and says how many there are", () => {
  const many = Array.from({ length: 12 }, (_, i) => item("文句", `購物第 ${i} 句`));
  const [g] = rank("購物", many, 5);
  assert.equal(g.items.length, 5);
  assert.equal(g.total, 12);
});

const rel = (sentences: any[], blocks: any[] = []) => ({ root: "m.md", docs: {}, sentences, commits: [], blocks }) as any;
const s = (path: string, blocks: string[], intents: any[] = []) => ({ path, block: "x", heading: [], line: 1, text: "t", blocks, intents });

t("documents sharing a block go together, and say so", () => {
  const out = inferred(rel([s("a.md", ["B"]), s("b.md", ["B"]), s("c.md", ["C"])], [{ id: "B", name: "付款", kind: "bound", dashed: false }]));
  assert.equal(out.length, 1);
  assert.deepEqual([out[0].a, out[0].b], ["a.md", "b.md"]);
  assert.deepEqual(out[0].blocks, [{ id: "B", name: "付款" }]);
  assert.equal(inferredWords(out[0]), "共用 1 個積木");
});

t("intents said to be related bring their documents together, counted once", () => {
  const out = inferred(rel([
    s("a.md", [], [{ short: "i1", relations: [{ kind: "depends_on", with: "i2", state: "confirmed" }] }]),
    s("b.md", [], [{ short: "i2", relations: [{ kind: "depends_on", with: "i1", incoming: true, state: "confirmed" }] }]),
    s("c.md", [], [{ short: "i3", relations: [{ kind: "part_of", with: "i4", state: "proposed" }] }]),
    s("c.md", [], [{ short: "i4" }]),
  ]));
  assert.equal(out.length, 1, "within one document it says nothing about documents");
  assert.deepEqual(out[0].relations, [{ from: "i1", to: "i2", kind: "depends_on", state: "confirmed" }]);
  assert.equal(inferredWords(out[0]), "意圖相關 1 項");
});

t("nothing shared, nothing worked out", () => {
  assert.deepEqual(inferred(null), []);
  assert.deepEqual(inferred(rel([s("a.md", ["A"]), s("a.md", ["A"]), s("b.md", ["B"])])), []);
});

const docs = (...paths: string[]) => paths.map((path, i) => ({ path, title: path, main: i === 0 }));

t("documents stand in columns by how far from the main one, what links cannot reach last", () => {
  const { at, width, height } = layout([...docs("m", "a", "b", "c"), { path: "lonely", title: "lonely", orphan: true }], [
    { from: "m", to: "a" },
    { from: "m", to: "b" },
    { from: "a", to: "c" },
    { from: "a", to: "m" },
  ]);
  assert.equal(at.get("m")!.x, 0);
  assert.equal(at.get("a")!.x, at.get("b")!.x);
  assert.ok(at.get("c")!.x > at.get("a")!.x);
  assert.ok(at.get("lonely")!.x > at.get("c")!.x);
  assert.notEqual(at.get("a")!.y, at.get("b")!.y);
  assert.ok(width >= at.get("lonely")!.x + NODE_W);
  assert.ok(height > 0);
});

t("a line goes from edge to edge, and one between a column's own documents bends out", () => {
  const forward = edgePath({ x: 0, y: 0 }, { x: 400, y: 0 });
  assert.ok(forward.d.startsWith(`M ${NODE_W} `));
  const back = edgePath({ x: 400, y: 0 }, { x: 0, y: 0 });
  assert.ok(back.d.startsWith("M 400 "));
  const same = edgePath({ x: 0, y: 0 }, { x: 0, y: 200 });
  assert.ok(same.mid.x > NODE_W);
});

const known = { works: new Set(["a1b2", "c4c2"]), intents: new Set(["i7f3a"]), files: new Set(["src/cart.ts", "README.md"]) };

t("what the project has is linked, what only looks like it is not", () => {
  const places = (s: string) => scanRefs(s, known).filter((p) => p.place).map((p) => p.place);
  assert.deepEqual(places("改了 a1b2。"), [{ kind: "commit", ref: "a1b2" }]);
  assert.deepEqual(places("看 i7f3a#2 和 src/cart.ts:12。"), [{ kind: "intent", ref: "i7f3a" }, { kind: "file", path: "src/cart.ts", line: 12 }]);
  assert.deepEqual(places("README.md."), [{ kind: "file", path: "README.md" }]);
  assert.deepEqual(places("dead 和 2026 和 i0000 和 src/other.ts"), [], "not this project's");
});

t("a search hit's words leave tig's marks out", () => {
  assert.equal(excerptWords('## 刪除\n刪除帳號時一併取消訂閱。 <tig l="36fb22"/>\n退款 <tig l="cab450" n="2"/>'), "## 刪除 刪除帳號時一併取消訂閱。 退款");
  assert.equal(excerptWords('取消訂閱。 <tig l="36fb…'), "取消訂閱。", "cut off inside a mark");
  assert.equal(excerptWords("甲".repeat(100)).length, 80);
});

t("a block's name inside a path or a reference is not the block", () => {
  const cuts = (text: string, name: string) => cutsAName(text, text.indexOf(name), text.indexOf(name) + name.length);
  assert.equal(cuts("檔案是 src/login.ts", "src"), true);
  assert.equal(cuts("檔案是 lib/src/x.ts", "src"), true);
  assert.equal(cuts("檔案是 src2", "src"), true);
  assert.equal(cuts("看 src。", "src"), false, "the whole name");
  assert.equal(cuts("看 src.", "src"), false, "a sentence's own full stop");
  assert.equal(cuts("src", "src"), false);
  assert.equal(cuts("刪除帳號的流程", "刪除"), false, "words are not names");
  assert.equal(cuts("the auth flow here", "auth flow"), false, "a name of several words");
});

t("the text comes back whole around what is linked", () => {
  const text = "先看 a1b2，再看 src/cart.ts。然後結束";
  assert.equal(scanRefs(text, known).map((p) => p.text).join(""), text);
  assert.deepEqual(scanRefs("沒有參照", known), [{ text: "沒有參照" }]);
  assert.deepEqual(scanRefs("a1b2", { works: new Set(), intents: new Set(), files: new Set() }), [{ text: "a1b2" }]);
  assert.equal(placeOfToken("a1b2", known)?.kind, "commit");
});

t("a press that does not travel is a click", () => {
  assert.equal(travelled(1, 1), false);
  assert.equal(travelled(3, 3), true);
});

t("what is moved stays where it can be grabbed again", () => {
  assert.deepEqual(clampBox(-900, -50, 300, 100, 1000, 800), { x: -260, y: 0 });
  assert.deepEqual(clampBox(2000, 2000, 300, 100, 1000, 800), { x: 960, y: 760 });
  assert.deepEqual(clampBox(100, 100, 300, 100, 1000, 800), { x: 100, y: 100 });
});

t("what is stored about positions is not trusted", () => {
  assert.deepEqual(parseOffsets(null), {});
  assert.deepEqual(parseOffsets("not json"), {});
  assert.deepEqual(parseOffsets("[1,2]"), {});
  assert.deepEqual(parseOffsets('{"a":[1,2],"b":[1],"c":["x","y"],"d":[null,3],"e":7}'), { a: [1, 2] });
});

t("a link's fragment finds its heading the way GitHub cuts it", () => {
  assert.equal(headingSlug("Payment flow"), "payment-flow");
  assert.equal(headingSlug("退款 流程！"), "退款-流程");
  assert.equal(headingSlug("A.B (c)"), "ab-c");
});
