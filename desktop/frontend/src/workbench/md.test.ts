// The one-line rule for messages and documents (run with `npm test`).
import assert from "node:assert/strict";
import { test } from "node:test";
import { firstLine, parse, sectionLine, sections } from "./md.ts";

test("a message's first line drops marks and says whether there is more", () => {
  assert.deepEqual(firstLine("我會先讀 **index.html**，再改 `src/cube.js`。"), { line: "我會先讀 index.html，再改 src/cube.js。", more: false });
  assert.deepEqual(firstLine("## 計畫\n\n- 一\n- 二"), { line: "計畫", more: true });
  assert.deepEqual(firstLine("第一行\n第二行"), { line: "第一行", more: true });
  assert.deepEqual(firstLine("- 一\n- 二"), { line: "一", more: true });
  assert.deepEqual(firstLine("  \n"), { line: "", more: false });
});

const DOC = `# 工作文檔：魔術方塊

> 需求工作文檔。

## 為什麼

用 TealPrint 從零做出一個真的東西。
第二行。

## 問答

| # | 問題 |
|---|---|
| S1 | AI 服務 |

## 做法

### 一、場景

- 開啟資料夾

### 二、新手

說明。
`;

test("a document splits at its highest headings; a section is its heading and one line", () => {
  const top = sections(parse(DOC));
  // The title is the only top heading: its body is what folds.
  assert.equal(top.parts.length, 1);
  assert.equal(top.parts[0].heading.text, "工作文檔：魔術方塊");
  const inner = sections(top.parts[0].body);
  assert.equal(inner.lead.length, 1); // the quote under the title
  assert.deepEqual(
    inner.parts.map((p) => p.heading.text),
    ["為什麼", "問答", "做法"],
  );
  assert.deepEqual(
    inner.parts.map((p) => sectionLine(p.body).line),
    ["用 TealPrint 從零做出一個真的東西。", "表格，1 列", "一、場景、二、新手"],
  );
  assert.ok(inner.parts.every((p) => sectionLine(p.body).more));
  // A section of one short line has nothing more to open.
  assert.deepEqual(sectionLine(parse("說明。")), { line: "說明。", more: false });
});

test("text without headings has no sections", () => {
  const s = sections(parse("只有一段。\n\n- 一"));
  assert.equal(s.parts.length, 0);
  assert.equal(s.lead.length, 2);
});
