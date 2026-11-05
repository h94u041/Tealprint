// Quotes of documents linked to their place (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import { find, index, link } from "./docref.ts";

const DOC = `# 工作文檔：魔術方塊

## 為什麼

用 TealPrint 從零做出一個**真的東西**。
第二行說明。

## 問答（決定）

| # | 項目 | 你的回答 |
|---|---|---|
| D1 | 打亂 | 可以隨機打亂、轉回六面同色 |

## 要做的事

- 加上計時器，顯示解開所花的時間
`;
const ix = index([{ id: "d1", name: "魔術方塊", content: DOC }]);

test("a quote of a heading points at the heading, with what its section begins with", () => {
  const h = find("為什麼", ix)!;
  assert.equal(h.doc, "d1");
  assert.equal(h.line, 2);
  assert.deepEqual(h.trail, ["工作文檔：魔術方塊"]);
  assert.deepEqual(h.excerpt, ["為什麼", "用 TealPrint 從零做出一個真的東西。", "第二行說明。"]);
});

test("words of a line, a table cell or a list item point at that line, without marks", () => {
  assert.equal(find("真的東西", ix)?.line, 4);
  const cell = find("轉回六面同色", ix)!;
  assert.equal(cell.excerpt.at(-1), "D1 · 打亂 · 可以隨機打亂、轉回六面同色");
  assert.deepEqual(cell.trail, ["工作文檔：魔術方塊", "問答（決定）"]);
  assert.equal(find("加上計時器", ix)?.excerpt[0], "加上計時器，顯示解開所花的時間");
  assert.equal(find("魔術方塊", ix)?.line, 0, "the document's name");
});

test("short or unknown quotes are not linked", () => {
  assert.equal(find("同色", ix), null);
  assert.equal(find("不存在的句子", ix), null);
});

test("text is cut at the quotes it can link", () => {
  const p = link("照「要做的事」的「加上計時器」來做，不管「別的事情喔」。", ix);
  assert.deepEqual(
    p.map((x) => [x.text, x.hit?.line ?? null]),
    [
      ["照", null],
      ["「要做的事」", 13],
      ["的", null],
      ["「加上計時器」", 15],
      ["來做，不管「別的事情喔」。", null],
    ],
  );
  assert.deepEqual(link("沒有引用", ix), [{ text: "沒有引用" }]);
});
