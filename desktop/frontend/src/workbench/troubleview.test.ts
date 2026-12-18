import { test } from "node:test";
import assert from "node:assert/strict";
import { askText, problems, reportText, tigLine, troubleLit } from "./troubleview.ts";
import type { TroubleReport } from "../api/client";

test("排錯 is not lit at first, and lights once there is something to look into", () => {
  // A button: once pressed (or shown, or a step marked wrong).
  assert.equal(troubleLit({ kind: "button", ran: false }), false);
  assert.equal(troubleLit({ kind: "button", ran: true }), true);
  assert.equal(troubleLit({ kind: "button", ran: false, shown: true }), true);
  assert.equal(troubleLit({ kind: "button", ran: false, stepsBad: true }), true);
  // A request: when calling the AI failed.
  assert.equal(troubleLit({ kind: "request", status: "planning" }), false);
  assert.equal(troubleLit({ kind: "request", status: "failed" }), true);
  // A construction: failed, or its checks did not pass.
  assert.equal(troubleLit({ kind: "build", status: "built" }), false);
  assert.equal(troubleLit({ kind: "build", status: "built", failedChecks: 1 }), true);
  assert.equal(troubleLit({ kind: "build", status: "failed" }), true);
  assert.equal(troubleLit({ kind: "tig", problems: 0 }), false);
  assert.equal(troubleLit({ kind: "tig", problems: 2 }), true);
  assert.equal(troubleLit({ kind: "ai", failed: true }), true);
});

test("a tig line: the message in the user's words, the place as it is", () => {
  const words = (m: string) => (m.startsWith("the file") ? "檔案不見了" : `tig 回報：${m}`);
  assert.equal(tigLine("the file built for this design is gone（.tealprint/a.md:3）", words), "檔案不見了（.tealprint/a.md:3）");
  assert.equal(tigLine("something new", words), "tig 回報：something new");
});

const report: TroubleReport = {
  kind: "button",
  subject: "b1",
  title: "啟動 chatboss",
  at: "not a date",
  worst: "bad",
  summary: "按鍵寫的位址是 8080…",
  findings: [
    {
      check: "port",
      title: "程式在按鍵寫的埠上聽",
      status: "bad",
      seen: "程式在 3664 聽，不是 8080",
      cause: "等不到回應",
      fixes: [{ id: "port-1", label: "改用 3664 並重新啟動", says: "按鍵的位址改成 http://localhost:3664/", kind: "edit" }],
    },
    { check: "out.compile", title: "程式編譯得過", status: "warn", lines: ["a.go:1:1: bad"], fixes: [{ id: "x", label: "交給 AI 修", says: "…", kind: "ask" }] },
    { check: "run", title: "執行的情形", status: "ok", seen: "執行中" },
  ],
};

test("a report as text: what was seen, why, what can be pressed; screen fixes left out", () => {
  const text = reportText(report);
  assert.match(text, /^排錯：啟動 chatboss（not a date）/);
  assert.match(text, /✗ 程式在按鍵寫的埠上聽：程式在 3664 聽，不是 8080\n {2}原因：等不到回應\n {2}可以：改用 3664 並重新啟動（按鍵的位址改成 http:\/\/localhost:3664\/）/);
  assert.match(text, /! 程式編譯得過\n {2}\| a\.go:1:1: bad/);
  assert.match(text, /✓ 執行的情形：執行中/);
  assert.doesNotMatch(text, /交給 AI 修/);
  assert.match(askText(report), /我核准才改[\s\S]*排錯：啟動 chatboss/);
  assert.deepEqual(
    problems(report).map((f) => f.check),
    ["port", "out.compile"],
  );
});
