import assert from "node:assert/strict";
import { test as t } from "node:test";
import type { ButtonItem } from "../api/client";
import { buttonVerb, fixRequest, matchButtons, parseButton, running, runWords } from "./buttons.ts";
import { parse } from "./md.ts";

const lines = (s: string) => s.split("\n");

t("a whole button reads as what it says", () => {
  assert.deepEqual(parseButton(lines("kind: service\ntitle: 開發伺服器\ncommand: npm run dev\nopen: http://localhost:8080\ndir: web\nwhere: 看首頁")), {
    kind: "service",
    title: "開發伺服器",
    command: "npm run dev",
    open: "http://localhost:8080",
    dir: "web",
    where: "看首頁",
  });
  assert.deepEqual(parseButton(lines('kind: command\ncommand: go test -run "A: B"')), { kind: "command", title: 'go test -run "A: B"', command: 'go test -run "A: B"' });
  assert.deepEqual(parseButton(lines("kind: steps\ntitle: 登入\nstep: 按登入 => 看到首頁\nstep: 登出"))?.steps, [
    { do: "按登入", expect: "看到首頁" },
    { do: "登出", expect: "" },
  ]);
  assert.equal(parseButton(lines("kind: open\nopen: out/report.html"))?.open, "out/report.html");
});

t("what is not a button stays text", () => {
  for (const [why, text] of [
    ["unknown key", "kind: service\ncommand: x\nrun: y"],
    ["a line that is no field", "kind: service\ncommand: x\nhello"],
    ["unknown kind", "kind: deploy\ncommand: x"],
    ["no kind", "command: x"],
    ["no command", "kind: service\ntitle: x"],
    ["open leaves the project", "kind: open\nopen: ../secret.txt"],
    ["a scheme", "kind: open\nopen: javascript:alert(1)"],
    ["a file scheme", "kind: open\nopen: file:///C:/x"],
    ["open with a command", "kind: open\nopen: a.html\ncommand: x"],
    ["dir leaves the project", "kind: command\ncommand: x\ndir: ../.."],
    ["an absolute dir", "kind: command\ncommand: x\ndir: /etc"],
    ["steps with none", "kind: steps\ntitle: x"],
  ] as const) {
    assert.equal(parseButton(lines(text)), null, why);
  }
});

t("a fence that never closes is told apart: the command is still being written", () => {
  const [still] = parse("```tealprint\nkind: service\ncommand: npm run de");
  assert.equal(still.kind === "code" && still.unclosed, true);
  const [whole] = parse("```tealprint\nkind: service\ncommand: npm run dev\n```");
  assert.equal(whole.kind === "code" && whole.unclosed, undefined);
  assert.deepEqual(whole.kind === "code" && whole.lines, ["kind: service", "command: npm run dev"]);
  const [last] = parse("```tealprint\nkind: service\ncommand: npm run dev\n```\n");
  assert.equal(last.kind === "code" && last.unclosed, undefined, "closed on the last line but one");
});

t("the words on a button", () => {
  assert.equal(buttonVerb("service"), "啟動");
  assert.equal(buttonVerb("service", true), "重新啟動");
  assert.equal(buttonVerb("command", true), "再執行一次");
  assert.equal(buttonVerb("open"), "打開");
  assert.equal(running({ state: "ready" }), true);
  assert.equal(running({ state: "stopped" }), false);
  assert.equal(running(undefined), false);
  const run = (state: string, exit = 0) => ({ state, exit, started: "" }) as never;
  assert.equal(runWords("service", run("running")), "啟動中，等它回應");
  assert.equal(runWords("service", run("passed")), "自己結束了", "a service that ended is not done");
  assert.equal(runWords("command", run("passed")), "完成");
  assert.equal(runWords("command", run("failed", 3)), "沒有成功（結束代碼 3）");
  assert.equal(runWords("service", run("failed", -1)), "沒有成功");
});

const item = (o: Partial<ButtonItem>): ButtonItem => ({ id: "x", kind: "service", title: "開發伺服器", kept: true, ...o });

t("a request that asks for a kept button finds it", () => {
  const dev = item({ id: "dev", command: "npm run dev", open: "http://localhost:8080" });
  const test = item({ id: "test", kind: "command", title: "跑測試", command: "npm test" });
  const ids = (text: string, items = [dev, test]) => matchButtons(text, items).map((i) => i.id);
  assert.deepEqual(ids("請開啟 localhost:8080 的服務給我做測試"), ["dev"]);
  assert.deepEqual(ids("啟動 8080"), ["dev"]);
  assert.deepEqual(ids("幫我執行跑測試"), ["test"]);
  assert.deepEqual(ids("start npm run dev"), ["dev"]);
  assert.deepEqual(ids("開啟服務"), ["dev"], "one service to mean");
  assert.deepEqual(ids("開啟服務", [dev, item({ id: "api", command: "x" })]), [], "two: it does not guess");
  assert.deepEqual(ids("開啟 18080"), [], "another number");
  assert.deepEqual(ids("修好 8080 啟動時的錯誤"), [], "it asks for a change");
  assert.deepEqual(ids("新增一個 8080 的服務"), [], "it asks for something new");
  assert.deepEqual(ids("8080 是什麼"), [], "it does not ask to run anything");
  assert.deepEqual(matchButtons("開啟 8080", [{ ...dev, kept: false }]), [], "only what is kept");
  assert.deepEqual(ids("開"), []);
});

t("a run that failed turns into a request with what it said", () => {
  const text = fixRequest({ title: "伺服器", command: "npm run dev" }, { exit: 1, output: "前面\nError: boom\n", error: "" });
  assert.match(text, /伺服器/);
  assert.match(text, /npm run dev/);
  assert.match(text, /Error: boom/);
  const long = fixRequest({ title: "x" }, { exit: 1, output: Array.from({ length: 100 }, (_, i) => `line${i}`).join("\n") });
  assert.ok(long.includes("line99") && !long.includes("line10\n"), "only its end");
});
