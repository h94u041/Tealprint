import { test as t } from "node:test";
import assert from "node:assert/strict";
import { endedInstalls, nextStep, openTarget, shows } from "./prepare.ts";
import type { CheckOut, RunStatus } from "../api/client";

t("what a verification shows once it runs", () => {
  assert.equal(shows({ kind: "command" }), "output");
  assert.equal(shows({ kind: "command", interactive: true }), "console");
  assert.equal(shows({ kind: "service", open: "http://localhost:5173" }), "browser");
  assert.equal(shows({ kind: "service" }), "output");
  assert.equal(shows({ kind: "app" }), "app");
  assert.equal(shows({ kind: "open", open: "report.html" }), "browser");
  assert.equal(shows({ kind: "steps" }), "none");
});

const c = (index: number, state: CheckOut["state"], install?: string): CheckOut => ({ index, what: `need ${index}`, check: "x", install, state });
const run = (state: RunStatus["state"], started = "t1"): RunStatus => ({ state, exit: 0, started });

t("the first thing missing decides the next step", () => {
  assert.deepEqual(nextStep([c(0, "ok"), c(1, "unchecked")]), { kind: "run" });
  assert.deepEqual(nextStep([c(0, "ok"), c(1, "missing", "npm install"), c(2, "ask")]), { kind: "install", index: 1 });
  assert.deepEqual(nextStep([c(0, "ask"), c(1, "missing", "npm install")]), { kind: "allow-check", index: 0 });
  assert.deepEqual(nextStep([c(0, "missing")]), { kind: "manual", index: 0 });
  assert.deepEqual(nextStep([c(0, "denied", "npm install")]), { kind: "manual", index: 0 });
  // While it installs, that is the step.
  assert.deepEqual(nextStep([c(0, "missing", "npm install")], { "0": run("running") }), { kind: "installing", index: 0 });
  assert.deepEqual(nextStep([c(0, "missing", "npm install")], { "0": run("failed") }), { kind: "install", index: 0 });
});

t("installs that ended are checked again", () => {
  assert.deepEqual(endedInstalls({ "1": run("running") }, { "1": run("passed") }), [1]);
  assert.deepEqual(endedInstalls(undefined, { "1": run("passed") }), []); // ended before we looked
  assert.deepEqual(endedInstalls({ "1": run("passed", "t1") }, { "1": run("failed", "t2") }), [1]); // ran again in between
  assert.deepEqual(endedInstalls({ "1": run("passed") }, { "1": run("passed") }), []);
  assert.deepEqual(endedInstalls({ "1": run("running") }, { "1": run("running") }), []);
});

t("what to open", () => {
  assert.equal(openTarget("http://127.0.0.1:8765/", "C:\\p"), "http://127.0.0.1:8765/");
  assert.equal(openTarget("coverage/index.html", "C:\\work\\cube\\"), "file:///C:/work/cube/coverage/index.html");
});
