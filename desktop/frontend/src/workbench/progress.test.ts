// The wait for the AI (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import { buildEstimate, estimate, lastLine, verb } from "./progress.ts";

const t0 = Date.parse("2026-10-19T10:00:00Z");
const at = (s: number) => new Date(t0 + s * 1000).toISOString();
let n = 0;
const e = (s: number, kind: string, text = "", call = "c2", delta = false) => ({ n: ++n, at: at(s), call, kind, text, delta, subject: "doc" });

test("before the call starts: a little, rising with time", () => {
  const p = estimate([], "write", t0, t0 + 1000);
  assert.equal(p.phase, "start");
  assert.ok(p.percent >= 0 && p.percent < 3, String(p.percent));
  assert.ok(estimate([], "ask", t0, t0 + 45_000).percent > 55);
});

test("thinking, then writing, by what came back", () => {
  const sent = [e(0, "call", "寫工作文檔 · claude"), e(0, "sent", "## 問答")];
  assert.equal(estimate(sent, "plan", t0, t0 + 1000).percent, 6);
  const thinking = [...sent, e(1, "thinking", "x".repeat(1500)), e(2, "thinking", "想好了", "c2", true)];
  const p = estimate(thinking, "plan", t0, t0 + 2000);
  assert.equal(p.phase, "thinking");
  assert.equal(p.percent, 21);
  // The pieces of one run join; a long line keeps its end.
  assert.ok(p.line.startsWith("…") && p.line.endsWith("想好了") && p.line.length === 201, p.line);
  assert.equal(p.lineKind, "思考");
  const writing = [...thinking, e(3, "text", "y".repeat(1250))];
  const w = estimate(writing, "plan", t0, t0 + 3000);
  assert.equal(w.phase, "text");
  assert.equal(w.percent, 65);
  assert.equal(w.chars, 1500 + 3 + 1250);
  assert.equal(w.lineKind, "回覆");
  assert.equal(estimate([...writing, e(4, "done", "用量")], "plan", t0, t0 + 4000).percent, 100);
});

test("only the latest call of this wait counts", () => {
  const old = [e(-60, "call", "準備問題", "c1"), e(-59, "done", "", "c1")];
  const p = estimate([...old, { ...e(-58, "text", "舊的", "c1"), n: 0 }], "write", t0, t0 + 2000);
  assert.equal(p.phase, "start");
  assert.equal(p.call, "");
  const next = estimate([...old, e(1, "call", "寫工作文檔", "c3")], "write", t0, t0 + 2000);
  assert.equal(next.call, "c3");
  assert.equal(next.seconds, 1);
});

test("the last line of a JSON answer reads through its escapes", () => {
  assert.equal(lastLine('{"markdown": "# 遊戲\\n\\n## 目的\\n給朋友玩'), "給朋友玩");
  assert.equal(lastLine("第一行\n第二行\n"), "第二行");
  assert.equal(lastLine(""), "");
  assert.equal(verb("write", "text"), "AI 正在寫工作文檔");
});

// A construction's action stream.
let seq = 0;
const ev = (s: number, type: string, payload: Record<string, any> = {}) => ({ seq: ++seq, type, at: at(s), payload });
const step = (s: number, name: string, progress: number, message = name) => ev(s, "BuildProgress", { step: name, progress, message });

test("a construction rises within its step by the builder's actions and time", () => {
  const start = [step(0, "snapshot", 0.05, "記下施工前的狀態"), step(1, "builder", 0.1, "內建施工者 施工中（第 1 次）")];
  const b = buildEstimate(start, t0 + 1000);
  assert.equal(b.percent, 10);
  assert.equal(b.step, "builder");
  assert.equal(b.message, "內建施工者 施工中（第 1 次）");
  assert.equal(b.line, "");
  const acting = [
    ...start,
    ev(5, "ToolActionRecorded", { tool: "write_file", summary: "src/cube.js" }),
    ev(6, "ChangeMarked", { op: "add", path: "src/cube.js" }),
    ev(7, "ToolActionRecorded", { tool: "run", summary: "npm test" }),
  ];
  const a = buildEstimate(acting, t0 + 61_000);
  assert.ok(a.percent > 20 && a.percent < 72, String(a.percent));
  assert.equal(a.seconds, 61);
  assert.equal(a.actions, 2);
  assert.equal(a.marks, 1);
  assert.equal(a.line, "run npm test");
  // Long after, it stays below the tests' 75%.
  assert.ok(buildEstimate(acting, t0 + 3_600_000).percent <= 72);
  const done = [...acting, step(70, "tests", 0.75), step(80, "done", 1, "施工完成")];
  assert.equal(buildEstimate(done, t0 + 80_000).percent, 100);
});

test("a question to you holds the construction until the builder acts again", () => {
  const asked = [step(0, "builder", 0.1, "施工中"), step(3, "ask", 0.5, "等你決定要不要讓施工者執行：「npm i three」")];
  const held = buildEstimate(asked, t0 + 30_000);
  assert.equal(held.step, "ask");
  assert.equal(held.percent, 50);
  const answered = [...asked, ev(40, "HandGate", { decision: "ask", by: "user", answer: "允許這一次", command: "npm i three" })];
  const back = buildEstimate(answered, t0 + 41_000);
  assert.equal(back.step, "builder");
  assert.equal(back.message, "施工中");
  assert.equal(back.line, "你回答「允許這一次」 npm i three");
});
