import { test } from "node:test";
import assert from "node:assert/strict";
import { dismiss, notices, notify, subscribe } from "./noticestore.ts";

test("a notice shows until it goes by itself; an error stays until closed", () => {
  let heard = 0;
  const off = subscribe(() => heard++);
  const ok = notify({ tone: "ok", text: "已移除「啟動」" });
  const bad = notify({ tone: "error", text: "發生錯誤。" });
  assert.equal(notices().length, 2);
  assert.ok(notices().find((n) => n.id === ok)?.stay);
  assert.equal(notices().find((n) => n.id === bad)?.stay, undefined);
  // One that can be taken back stays longer.
  const u = notify({ tone: "ok", text: "已移除「測試」", undo: async () => {} });
  assert.ok((notices().find((n) => n.id === u)?.stay ?? 0) > (notices().find((n) => n.id === ok)?.stay ?? 0));
  for (const n of notices()) dismiss(n.id);
  assert.equal(notices().length, 0);
  assert.ok(heard >= 4);
  off();
});

test("the same words twice in a row are said once, and the corner keeps a few", () => {
  notify({ tone: "ok", text: "已存好。" });
  notify({ tone: "ok", text: "已存好。" });
  assert.equal(notices().length, 1);
  for (let i = 0; i < 6; i++) notify({ tone: "info", text: `第 ${i} 件` });
  assert.equal(notices().length, 4);
  for (const n of notices()) dismiss(n.id);
});
