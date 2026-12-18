import assert from "node:assert/strict";
import { test } from "node:test";
import type { FlowNode, RunStatus, Stage, Verification } from "../api/client.ts";
import { countForBlock, firstView, forBlock, isWeb, mediaOf, mimeOf, newlyAnswered, openAtFirst, sameButtons, stageWith, viewKey, viewLabel, viewsOf } from "./verifyview.ts";

const run = (state: RunStatus["state"], more: Partial<RunStatus> = {}): RunStatus => ({ state, exit: 0, started: "2026-11-08T00:00:00Z", ...more });
const item = (kind: Verification["kind"], more: Partial<Verification> = {}): Verification => ({ id: "x", title: "x", where: "", kind, ...more });
const keys = (v: Verification, shown = false) => viewsOf(v, shown).map(viewKey);

test("每種檔案都有它的顯示方式，不認得的不硬畫", () => {
  assert.equal(mediaOf("out/report.html"), "html");
  assert.equal(mediaOf("README.md"), "markdown");
  assert.equal(mediaOf("a/b.PDF"), "pdf");
  assert.equal(mediaOf("chart.svg"), "image");
  assert.equal(mediaOf("data.csv"), "text");
  assert.equal(mediaOf("Makefile"), "text");
  assert.equal(mediaOf("game.exe"), "other");
  assert.equal(mediaOf("archive.zip"), "other");
});

test("檔案的型別看檔名，所以 HTML 不會被當成圖片以外的東西執行", () => {
  assert.equal(mimeOf("chart.svg"), "image/svg+xml");
  assert.equal(mimeOf("photo.jpg"), "image/jpeg");
  assert.equal(mimeOf("a.pdf"), "application/pdf");
  assert.equal(mimeOf("page.html"), "application/octet-stream");
});

test("服務：起來才有網頁，換過埠就是真正的位址，停了就只剩輸出", () => {
  const s = item("service", { open: "http://localhost:8080" });
  assert.deepEqual(keys(s), []);
  // Not before its address answers: a page asked for too early stays an error page.
  assert.deepEqual(keys({ ...s, run: run("running") }), ["output"]);
  assert.deepEqual(keys({ ...s, run: run("ready") }), ["web:http://localhost:8080", "output"]);
  assert.deepEqual(keys({ ...s, run: run("ready", { open: "http://localhost:8081" }) }), ["web:http://localhost:8081", "output"]);
  assert.deepEqual(keys({ ...s, run: run("stopped", { open: "http://localhost:8081" }) }), ["output"]);
});

test("指令：跑完才看檔案，寫了 open 的不重複", () => {
  const c = item("command");
  assert.deepEqual(keys(c), []);
  assert.deepEqual(keys({ ...c, run: run("running", { produced: ["a.txt"] }) }), ["output"]);
  assert.deepEqual(keys({ ...c, run: run("passed", { produced: ["out/r.html", "out/s.md"] }) }), ["output", "file:out/r.html", "file:out/s.md"]);
  assert.deepEqual(keys({ ...c, open: "out/r.html", run: run("passed", { produced: ["out/r.html", "out/s.md"] }) }), ["output", "file:out/r.html", "file:out/s.md"]);
});

test("互動指令的輸出在它自己的視窗", () => {
  assert.deepEqual(keys(item("command", { interactive: true, run: run("running", { console: true }) })), ["console"]);
});

test("桌面程式一定有視窗這一項：沒在跑也要有連結可以開", () => {
  assert.deepEqual(keys(item("app")), ["window"]);
  assert.deepEqual(keys(item("app", { run: run("ready") })), ["window", "output"]);
  assert.deepEqual(keys(item("app", { run: run("closed") })), ["window", "output"]);
});

test("打開的東西要按過才載入，不會因為看到這一頁就連到位址", () => {
  const web = item("open", { open: "http://example.com/report" });
  assert.deepEqual(keys(web), []);
  assert.deepEqual(keys(web, true), ["web:http://example.com/report"]);
  assert.deepEqual(keys(item("open", { open: "guide/stock.md" }), true), ["file:guide/stock.md"]);
  assert.deepEqual(keys(item("steps", { open: "http://localhost:1" })), []);
  assert.deepEqual(keys(item("steps"), true), []);
});

test("先顯示它本來要給你看的", () => {
  const first = (v: Verification, shown = false) => {
    const f = firstView(viewsOf(v, shown), v.run);
    return f && viewKey(f);
  };
  assert.equal(first(item("service", { open: "http://a", run: run("ready") })), "web:http://a");
  assert.equal(first(item("command", { run: run("passed") })), "output");
  assert.equal(first(item("command", { run: run("passed", { produced: ["log.txt", "out/r.html"] }) })), "file:out/r.html");
  assert.equal(first(item("command", { run: run("passed", { produced: ["log.txt"] }) })), "output");
  assert.equal(first(item("command", { run: run("failed", { produced: ["out/r.html"] }) })), "output");
  assert.equal(first(item("command", { open: "a.txt", run: run("passed", { produced: ["b.html"] }) })), "file:a.txt");
  assert.equal(first(item("app")), "window");
  assert.equal(first(item("open", { open: "a.md" })), undefined);
});

test("名稱", () => {
  assert.equal(viewLabel({ kind: "web", url: "http://a" }), "網頁");
  assert.equal(viewLabel({ kind: "file", path: "out/report.html", media: "html" }), "report.html");
  assert.equal(viewLabel({ kind: "output" }), "輸出");
  assert.equal(isWeb("HTTP://x"), true);
  assert.equal(isWeb("file:///x"), false);
});

const stage = (id: string, source: Stage["source"], items: Verification[], blocks?: string[]): Stage => ({ id, source, goal: id, status: "", verifyHow: [], items, blocks });

test("積木：整個關於它的階段，或階段裡關於它的那幾項", () => {
  const whole = stage("a", "changeSet", [item("command", { id: "1" })], ["B"]);
  const partly = stage("b", "changeSet", [item("command", { id: "2", blocks: ["B"] }), item("command", { id: "3", blocks: ["C"] })]);
  const other = stage("c", "request", [item("command", { id: "4" })], ["C"]);
  const got = forBlock([whole, partly, other], "B");
  assert.deepEqual(got.map((s) => s.id), ["a", "b"]);
  assert.deepEqual(got[1].items.map((v) => v.id), ["2"]);
  assert.equal(countForBlock([whole, partly, other], "B"), 2);
  assert.equal(countForBlock([whole, partly, other], "Z"), 0);
});

test("找到一項所在的階段", () => {
  const stages = [stage("a", "kept", [item("command", { id: "1" })]), stage("b", "request", [item("command", { id: "2" })])];
  assert.equal(stageWith(stages, "2")?.id, "b");
  assert.equal(stageWith(stages, "b")?.id, "b");
  assert.equal(stageWith(stages, "z"), undefined);
});

test("一開始打開：在跑的，和最新要看的；只有留下的按鍵才打開它", () => {
  assert.deepEqual(openAtFirst([stage("kept", "kept", []), stage("r", "request", []), stage("c", "changeSet", [])]), ["r"]);
  assert.deepEqual(openAtFirst([stage("live", "live", []), stage("kept", "kept", []), stage("c", "changeSet", [])]), ["live", "c"]);
  assert.deepEqual(openAtFirst([stage("kept", "kept", [])]), ["kept"]);
  assert.deepEqual(openAtFirst([]), []);
});

const req = (id: string, status: string, actions: unknown[] = []): FlowNode => ({ id, type: "Request", attrs: { status, actions } }) as unknown as FlowNode;

test("只有新回來、而且有東西可看的才跳；打開專案時不跳", () => {
  const one = { kind: "command" };
  let at = newlyAnswered(null, [req("old", "answered", [one])]);
  assert.deepEqual(at.fresh, []);
  at = newlyAnswered(at.seen, [req("old", "answered", [one]), req("planning", "planning")]);
  assert.deepEqual(at.fresh, []);
  at = newlyAnswered(at.seen, [req("old", "answered", [one]), req("planning", "answered", [one]), req("empty", "answered", [])]);
  assert.deepEqual(at.fresh, ["planning"]);
  at = newlyAnswered(at.seen, [req("planning", "answered", [one])]);
  assert.deepEqual(at.fresh, []);
});

test("the same button written more than one way shows once, newest first, older ones under it", () => {
  const b = (id: string, title: string, run?: "running" | "failed") => ({ id, title, kind: "service" as const, run: run ? ({ state: run } as never) : undefined });
  const g = sameButtons([b("a", "啟動"), b("x", "測試"), b("c", "啟動 "), b("d", "啟動")]);
  assert.deepEqual(
    g.map((x) => [x.item.id, x.older.map((o) => o.id)]),
    [
      ["d", ["c", "a"]],
      ["x", []],
    ],
  );
  // What runs is never folded away.
  const r = sameButtons([b("a", "啟動", "running"), b("b", "啟動", "failed")]);
  assert.equal(r[0].item.id, "a");
  assert.deepEqual(r[0].older.map((o) => o.id), ["b"]);
  // A different kind is a different button.
  assert.equal(sameButtons([b("a", "看"), { ...b("b", "看"), kind: "open" as const }]).length, 2);
});
