import { test } from "node:test";
import assert from "node:assert/strict";
import { changeSetLight, lightTitle, sumLights } from "./lights.ts";

test("a ChangeSet's light: questions count, other states count one", () => {
  assert.deepEqual(changeSetLight("waiting_answers", 3), { tone: "ask", n: 3 });
  assert.equal(changeSetLight("waiting_answers", 0)?.tone, "ask");
  assert.equal(changeSetLight("proposed", 0)?.tone, "approve");
  assert.equal(changeSetLight("building", 0)?.tone, "run");
  assert.equal(changeSetLight("built", 0)?.tone, "check");
  assert.equal(changeSetLight("failed", 0)?.tone, "fail");
  assert.equal(changeSetLight("confirmed", 0), null);
  assert.equal(lightTitle({ tone: "ask", n: 3 }), "等你回答 3 題");
});

test("a stack's lights: one per colour, added, the urgent first", () => {
  const got = sumLights([[{ tone: "run", n: 1 }], [{ tone: "ask", n: 2 }], [{ tone: "ask", n: 1, title: "x" }], [{ tone: "fail", n: 1 }]]);
  assert.deepEqual(got, [
    { tone: "fail", n: 1 },
    { tone: "ask", n: 3 },
    { tone: "run", n: 1 },
  ]);
  assert.deepEqual(sumLights([]), []);
});
