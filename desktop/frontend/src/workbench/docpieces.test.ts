import { test as t } from "node:test";
import assert from "node:assert/strict";
import { intentWords, isMatched, stamp, linkWords, pendingLinks, pieces, reasonWords, segments, unfolded, whyWords } from "./docpieces.ts";

const s = (line: number, text: string, ids?: string[]) => ({ path: "d.md", block: "b", heading: [], line, text, ids, blocks: [] });
const doc = "# A\n\nOne.\n\n```\ncode\n```\n\n## B\n\n- Two.\n  - Three.\n\n| x |\n| y |\n\n# C\n\nFour.\n";

t("a line is cut where its intents start and end, overlaps included", () => {
  const out = segments("使用者可以刪除帳號", [
    { short: "i1", from: 0, to: 9 },
    { short: "i2", from: 5, to: 7 },
    { short: "i3", from: 5, to: 9 },
  ]);
  assert.deepEqual(out, [
    { text: "使用者可以", intents: ["i1"] },
    { text: "刪除", intents: ["i1", "i2", "i3"] },
    { text: "帳號", intents: ["i1", "i3"] },
  ]);
  assert.deepEqual(segments("abc", []), [{ text: "abc", intents: [] }]);
  // A range past the end, or empty, does no harm.
  assert.deepEqual(segments("abc", [{ short: "x", from: 1, to: 99 }, { short: "y", from: 2, to: 2 }]), [
    { text: "a", intents: [] },
    { text: "bc", intents: ["x"] },
  ]);
  // Characters, not UTF-16 units.
  assert.deepEqual(segments("😀b", [{ short: "x", from: 1, to: 2 }]).map((s) => s.text), ["😀", "b"]);
});

t("an intent and a set's reason read as words", () => {
  assert.equal(intentWords({ state: "proposed", by: "ai", via: "builder" }), "推測　AI・施工者");
  assert.equal(intentWords({ state: "confirmed", review: true, by: "human", via: "planner" }), "改過，等你確認　你・規劃");
  assert.equal(intentWords({ state: "proposed", by: "tool", via: "reverse" }), "推測　程式・逆向標記");
  assert.equal(intentWords({ state: "proposed", by: "shopbot", via: "nightly" }), "推測　shopbot・nightly");
  assert.equal(linkWords({ state: "proposed", by: "ai", via: "analysis" }), "等你確認　AI・逆向標記");
  assert.equal(linkWords({ state: "confirmed", by: "human", via: "direct" }), "已確認　你・直接");
  assert.equal(reasonWords("link: [x](a.go); symbol: Run"), "連結：[x](a.go)；程式名稱：Run");
  assert.equal(reasonWords("damage.ts 算血量"), "damage.ts 算血量");
  const accepted = { state: "confirmed", acceptance: "accepted" };
  assert.equal(isMatched({ intents: [{ links: [accepted] }] }), true);
  assert.equal(isMatched({ inferred: true, intents: [{ links: [accepted] }] }), false);
  assert.equal(isMatched({ intents: [{ links: [{ state: "proposed", acceptance: "accepted" }] }] }), false);
  assert.equal(isMatched({ intents: [{ links: [{ state: "confirmed", acceptance: "candidate" }] }] }), false);
  assert.equal(isMatched({ intents: [] }), false);
  assert.equal(pendingLinks({ intents: [{ links: [{ state: "proposed" }, { state: "confirmed" }] }, { links: [{ state: "proposed" }] }] }), 2);
  assert.equal(whyWords("seed"), "你選的");
  assert.equal(whyWords("commit:a1b2"), "來自 a1b2");
  assert.equal(whyWords("file:src/a.ts"), "共用 src/a.ts");
});

t("sentences stay on the lines tig read them from", () => {
  const out = pieces(doc, [s(3, "One.", ["a1b2"]), s(11, "Two."), s(12, "Three."), s(19, "Four.")]);
  const lines = out.filter((p) => p.kind === "line");
  assert.deepEqual(lines.map((p) => p.line), [3, 11, 12, 19]);
  assert.deepEqual(lines.map((p) => (p.kind === "line" ? p.sentences.length : 0)), [1, 1, 1, 1]);
  assert.deepEqual(lines.map((p) => (p.kind === "line" ? p.depth : -1)), [0, 0, 1, 0]);
  assert.deepEqual(out.filter((p) => p.kind === "raw").map((p) => p.line), [5, 14]);
});

t("a folded heading hides what is under it, down to the next of its level", () => {
  const out = pieces(doc, []);
  const left = unfolded(out, new Set([1]));
  assert.deepEqual(left.map((p) => p.line), [1, 17, 19]);
  const inner = unfolded(out, new Set([9]));
  assert.deepEqual(inner.map((p) => p.line), [1, 3, 5, 9, 17, 19]);
});

t("a time from tig reads like a commit's, and what is not a time stays as it is", () => {
  assert.match(stamp("2026-11-06T17:03:37.5570645Z"), /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
  assert.equal(stamp("昨天"), "昨天");
  assert.equal(stamp(undefined), "");
});
