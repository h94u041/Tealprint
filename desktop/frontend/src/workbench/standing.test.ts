import { test as t } from "node:test";
import assert from "node:assert/strict";
import { docStandings, filterOfLight, findingWords, inFilter, problemTotal, rowCounts, sentenceLights, sentenceStates, standingLights, standings, tigRows } from "./standing.ts";
import { sentenceKey } from "./docpieces.ts";

const line = (n: number, text: string, more: any = {}) => ({ path: "d.md", block: "b" + n, heading: [], line: n, text, blocks: ["B"], ...more });
const accepted = { intents: [{ short: "i1", state: "confirmed", links: [{ state: "confirmed", acceptance: "accepted" }] }], ids: ["aaaa"] };

const rel = (sentences: any[], commits: any[] = [], blocks: any[] = [{ id: "B", name: "塊", kind: "bound", dashed: false }]) => ({ root: "d.md", docs: {}, sentences, commits, blocks }) as any;

t("what tig reports reads as words for people, and nothing is dropped", () => {
  assert.match(findingWords({ message: "decisions were taken apart and nobody has settled them: id096 運費" }), /衝突.*運費/);
  assert.match(findingWords({ message: "the file changed outside any commit since these commits built it" }), /commit 之外/);
  assert.match(findingWords({ message: "links to gone.md, which does not exist" }), /gone\.md/);
  assert.equal(findingWords({ message: "something new tig says" }), "tig 回報：something new tig says");
});

t("a line is matched only when accepted code goes with it", () => {
  const a = line(1, "對好的", accepted);
  const b = line(2, "還沒的");
  const st = sentenceStates(rel([a, b]), null);
  assert.equal(st.get(sentenceKey(a))!.matched, true);
  assert.equal(st.get(sentenceKey(b))!.matched, false);
});

t("a guess, a proposed correspondence and changed words all wait for you", () => {
  const guess = line(1, "推測", { inferred: true });
  const link = line(2, "對應", { intents: [{ short: "i2", state: "confirmed", links: [{ state: "proposed", acceptance: "accepted" }] }] });
  const proposed = line(3, "提議", { intents: [{ short: "i3", state: "proposed" }] });
  const review = line(4, "改過", { intents: [{ short: "i4", state: "confirmed", review: true }] });
  const settled = line(5, "定了", accepted);
  const st = sentenceStates(rel([guess, link, proposed, review, settled]), null);
  assert.deepEqual([guess, link, proposed, review, settled].map((s) => st.get(sentenceKey(s))!.pending), [true, true, true, true, false]);
});

t("a finding lands on the sentence it names, and a finding on a whole block on each of its sentences", () => {
  const a = line(1, "甲", { block: "h1" });
  const b = line(2, "乙", { block: "h1" });
  const c = line(3, "丙", { block: "h2" });
  const r = rel([a, b, c]);
  const onLine = sentenceStates(r, { stale: [{ block: "h1", line: 2, code: "code-away", message: "the file these commits built is gone" }] });
  assert.equal(onLine.get(sentenceKey(a))!.stale.length, 0);
  assert.equal(onLine.get(sentenceKey(b))!.stale.length, 1);
  const onBlock = sentenceStates(r, { stale: [{ block: "h1", path: "src/x.ts", message: "the design changed after this file was built for it, and the file did not follow" }] });
  assert.equal(onBlock.get(sentenceKey(a))!.stale.length, 1);
  assert.equal(onBlock.get(sentenceKey(b))!.stale.length, 1);
  assert.equal(onBlock.get(sentenceKey(c))!.stale.length, 0);
});

t("a dispute is a dispute, from the intent or from the check", () => {
  const a = line(1, "甲", { intents: [{ short: "i1", state: "confirmed", disputed: true }] });
  const b = line(2, "乙");
  const st = sentenceStates(rel([a, b]), { stale: [{ block: "b2", line: 2, code: "intent-disputed", message: "decisions were taken apart and nobody has settled them: i2 乙" }] });
  assert.equal(st.get(sentenceKey(a))!.disputed, true);
  assert.equal(st.get(sentenceKey(b))!.disputed, true);
  assert.equal(st.get(sentenceKey(b))!.stale.length, 0, "not also counted as not following");
});

t("a block adds up its sentences, and counts the candidates among its commits", () => {
  const a = line(1, "甲", accepted);
  const b = line(2, "乙", { ids: ["bbbb"], intents: [{ short: "i2", state: "proposed" }] });
  const r = rel([a, b], [{ short: "aaaa", acceptance: "accepted" }, { short: "bbbb", acceptance: "candidate" }, { short: "cccc", acceptance: "candidate", undone: true }], [{ id: "B", name: "塊", kind: "bound", dashed: false, commits: ["aaaa", "bbbb", "cccc"] }]);
  const st = standings(r, sentenceStates(r, null));
  assert.deepEqual(st.get("B"), { sentences: 2, matched: 1, pending: 1, candidate: 1, stale: 0, disputed: 0 });
  assert.equal(st.get("c-bbbb")!.candidate, 1, "the commit inside the block shows it too");
  assert.equal(st.get("c-cccc"), undefined, "one taken back is nobody's to accept");
});

t("a block with nothing to say has no lights, and a light leads to its sentences", () => {
  assert.deepEqual(standingLights(undefined), []);
  assert.deepEqual(standingLights({ sentences: 3, matched: 3, pending: 0, candidate: 0, stale: 0, disputed: 0 }), []);
  const lights = standingLights({ sentences: 4, matched: 0, pending: 2, candidate: 1, stale: 1, disputed: 1 });
  assert.deepEqual(lights.map((l) => [l.tone, l.n]), [["dispute", 1], ["fail", 1], ["ask", 2], ["check", 1]]);
  assert.deepEqual(lights.map(filterOfLight), ["disputed", "trouble", "pending", "candidate"]);
});

t("sentences fall under the filters they belong to", () => {
  const st = { matched: false, pending: true, candidates: ["a"], stale: ["x"], disputed: false, disputes: [] };
  assert.equal(inFilter(st, "all"), true);
  assert.equal(inFilter(st, "pending"), true);
  assert.equal(inFilter(st, "candidate"), true);
  assert.equal(inFilter(st, "trouble"), true);
  assert.equal(inFilter(st, "disputed"), false);
  assert.equal(inFilter(st, "open"), true);
  assert.equal(inFilter(undefined, "open"), true);
});

t("the number on the panel is what the check reports", () => {
  assert.equal(problemTotal({ broken: [{ message: "a" }], stale: [{ message: "b" }, { message: "c" }], unbound: ["x"] }), 3);
  assert.equal(problemTotal(null), 0);
});

t("every row leads somewhere: a sentence before the file it is about", () => {
  const s = line(15, "可以刪除", { block: "h" });
  const r = rel([s], [{ short: "cand", intent: "試做", acceptance: "candidate" }, { short: "free", intent: "沒人提到", acceptance: "accepted" }]);
  const report = {
    stale: [
      { block: "h", path: "src/a.ts", line: 15, code: "code-away", message: "the file changed outside any commit since these commits built it" },
      { code: "intent-disputed", message: "decisions were taken apart and nobody has settled them: i9f3a 運費" },
      { path: "src/gone.ts", message: "the file built for this design is gone" },
    ],
    unbound: ["free"],
  };
  const rows = tigRows(r, report, sentenceStates(r, report));
  const away = rows.find((x) => x.message.includes("commit 之外"))!;
  assert.deepEqual(away.place, { kind: "sentence", path: "d.md", line: 15, text: "可以刪除" });
  assert.equal(away.where, "src/a.ts", "the document's line number is not put on the file");
  assert.equal(away.file, "src/a.ts");
  assert.deepEqual(rows.find((x) => x.filter === "disputed")!.place, { kind: "intent", ref: "i9f3a" });
  assert.deepEqual(rows.find((x) => x.message.includes("不見"))!.place, { kind: "file", path: "src/gone.ts" });
  assert.deepEqual(rows.find((x) => x.filter === "candidate")!.place, { kind: "commit", ref: "cand" });
  assert.deepEqual(rows.find((x) => x.filter === "unbound")!.place, { kind: "commit", ref: "free" });
  const counts = rowCounts(rows);
  assert.equal(counts.trouble, 2);
  assert.equal(counts.disputed, 1);
  assert.equal(counts.candidate, 1);
  assert.equal(counts.unbound, 1);
  assert.equal(counts.open, 1);
});

t("a disputed sentence is listed once, whether the check or the intent says so", () => {
  const s = line(4, "運費", { block: "h", intents: [{ short: "i1", state: "confirmed", disputed: true }] });
  const r = rel([s]);
  const report = { stale: [{ block: "h", path: "d.md", line: 4, code: "intent-disputed", message: "decisions were taken apart and nobody has settled them: i1 運費" }] };
  const rows = tigRows(r, report, sentenceStates(r, report)).filter((x) => x.filter === "disputed");
  assert.equal(rows.length, 1);
  assert.deepEqual(rows[0].place, { kind: "intent", ref: "i1" }, "settled on the intent's page");
  assert.equal(rows[0].where, "d.md:4");
});

t("a dispute reported by the intent finds its line by the words, though the line no longer holds the intent", () => {
  const s = line(23, "運費依重量與距離計算。");
  const other = line(24, "別句");
  const r = rel([s, other]);
  const report = { stale: [{ code: "intent-disputed", message: "decisions were taken apart and nobody has settled them: i4d10 運費依重量與距離計算。" }] };
  const st = sentenceStates(r, report);
  assert.equal(st.get(sentenceKey(s))!.disputed, true);
  assert.deepEqual(st.get(sentenceKey(s))!.disputes, ["i4d10"]);
  assert.equal(st.get(sentenceKey(other))!.disputed, false);
  assert.equal(standings(r, st).get("B")!.disputed, 1);
});

t("the rows marked as the check's are exactly what the check reports", () => {
  const s = line(4, "運費", { block: "h", intents: [{ short: "i1", state: "proposed" }] });
  const r = rel([s], [{ short: "cand", intent: "試做", acceptance: "candidate" }]);
  const report = { broken: [{ message: "links to gone.md, which does not exist", path: "d.md" }], stale: [{ block: "h", line: 4, code: "intent-disputed", message: "decisions were taken apart and nobody has settled them: i1 運費" }], unbound: ["free"], undesigned: ["src/a.ts"] };
  const rows = tigRows(r, report, sentenceStates(r, report));
  assert.equal(rows.filter((x) => x.check).length, problemTotal(report));
});

t("files nobody wrote about are one row, leading to the block that holds them", () => {
  const withRest = rel([], [], [{ id: "b-rest", name: "舊程式", kind: "rest", dashed: false }]);
  const report = { undesigned: ["a.ts", "b.ts", "c.ts", "d.ts"] };
  const [row] = tigRows(withRest, report, new Map());
  assert.match(row.message, /4 個檔案/);
  assert.deepEqual(row.place, { kind: "block", id: "b-rest" });
  const [none] = tigRows(rel([], [], []), report, new Map());
  assert.deepEqual(none.place, { kind: "file", path: "a.ts" }, "without that block, the first file");
  assert.equal(none.check, undefined, "it is not a problem");
});

t("a sentence's lights say what is wrong with it", () => {
  assert.deepEqual(sentenceLights(undefined), []);
  const lights = sentenceLights({ matched: false, pending: true, candidates: ["aa", "bb"], stale: ["走開了"], disputed: true, disputes: ["i1"] });
  assert.deepEqual(lights.map((l) => [l.tone, l.n]), [["dispute", 1], ["fail", 1], ["check", 2]]);
});

t("a document adds up its sentences", () => {
  const a = line(1, "甲", accepted);
  const b = line(2, "乙", { path: "e.md", inferred: true });
  const c = line(3, "丙", { ids: ["bbbb"] });
  const r = rel([a, b, c], [{ short: "bbbb", acceptance: "candidate" }]);
  const st = docStandings(r, sentenceStates(r, null));
  assert.deepEqual(st.get("d.md"), { sentences: 2, matched: 1, pending: 0, candidate: 1, stale: 0, disputed: 0 });
  assert.deepEqual(st.get("e.md"), { sentences: 1, matched: 0, pending: 1, candidate: 0, stale: 0, disputed: 0 });
});
