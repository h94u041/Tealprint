import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { errorWords, explain, splitError } from "./errors.ts";

test("what the core and the browser say becomes Chinese, with what to do", () => {
  assert.match(explain("TypeError: Failed to fetch").text, /^連不上 TealPrint 核心/);
  assert.match(explain("conflict").text, /別處剛改過/);
  assert.match(explain("404").text, /^找不到要的東西/);
  assert.match(explain("500").text, /核心出錯了/);
  assert.match(explain("project: unknown project 01ab").text, /找不到這個專案/);
  assert.match(explain("project x: event log failed verification: hash").text, /事件紀錄驗證失敗/);
  assert.match(explain("context deadline exceeded").text, /逾時/);
});

test("the AI's errors say which program and that it is not about the key, and go with 排錯", () => {
  const x = explain("llm: the local program is not signed in (Claude Code: Not logged in · Please run /login)");
  assert.equal(x.ai, true);
  assert.match(x.text, /^Claude Code 還沒登入.*和 API key 無關/);
  assert.equal(explain("llm: the API key is invalid").ai, true);
  assert.match(explain("llm: rate limited").text, /限制呼叫次數/);
  assert.match(explain("llm: the account has no credit").text, /沒有額度/);
});

test("a model Claude Code does not take is named, with where the fixes are, and goes with 排錯", () => {
  const raw =
    "Claude Code（success）：There's an issue with the selected model (fable). It may not exist or you may not have access to it. Run --model to pick a different model.";
  const x = explain(raw);
  assert.equal(x.ai, true);
  assert.match(x.text, /^Claude Code 不接受模型「fable」/);
  assert.match(x.text, /模型選單/);
  assert.equal(x.detail, raw);
  // As the StartGuide shows it: the sentence, the original folded away, 排錯 beside it.
  const s = splitError(errorWords(raw));
  assert.equal(s.text, x.text);
  assert.equal(s.detail, raw);
  assert.equal(s.ai, true);
});

test("the core's own Chinese stays as it is; what nobody knows says 發生錯誤 and keeps the original", () => {
  assert.deepEqual(explain("找不到這個按鍵了"), { text: "找不到這個按鍵了" });
  const x = explain("Error: something odd happened");
  assert.equal(x.text, "發生錯誤。");
  assert.equal(x.detail, "something odd happened");
});

test("errorWords is one string that reads well anywhere, and ErrorLine can take it apart", () => {
  const s = errorWords(new Error("404"));
  assert.equal(s, "找不到要的東西：它可能已經被移除或改名。（詳細：404）");
  assert.deepEqual(splitError(s), { text: "找不到要的東西：它可能已經被移除或改名。", detail: "404", ai: false });
  assert.deepEqual(splitError("找不到這個按鍵了"), { text: "找不到這個按鍵了", detail: undefined, ai: false });
  const ai = errorWords(new Error("llm: the API key is invalid"));
  assert.equal(splitError(ai).ai, true);
});

test("no screen shows an error raw: every one goes through errorWords", () => {
  const src = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
  const raw: string[] = [];
  const walk = (dir: string) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else if (/\.(ts|tsx)$/.test(e.name) && !/\.test\.ts$/.test(e.name) && e.name !== "errors.ts") {
        fs.readFileSync(p, "utf8")
          .split("\n")
          .forEach((line, i) => /String\((e|err|error)\)/.test(line) && raw.push(`${path.relative(src, p)}:${i + 1}`));
      }
    }
  };
  walk(src);
  assert.deepEqual(raw, []);
});
