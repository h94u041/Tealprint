import type { LiveEntry } from "../api/client";

// The wait for the AI (spec 25): how far the current call has come, estimated
// from its tail and the time it has taken, and what to say about it.

/** What the wait is for. */
export type WaitKind = "ask" | "write" | "plan";

/** What a call of each kind usually sends back (characters), and how fast the time line rises (seconds). */
const USUAL: Record<WaitKind, { thinking: number; text: number; tau: number }> = {
  ask: { thinking: 2500, text: 1800, tau: 45 },
  write: { thinking: 3000, text: 9000, tau: 120 },
  plan: { thinking: 3000, text: 2500, tau: 75 },
};

export type Phase = "start" | "sent" | "thinking" | "text" | "tool" | "done" | "error";

export interface Progress {
  /** 0..100, an estimate. */
  percent: number;
  phase: Phase;
  /** The call it is about (empty before it starts). */
  call: string;
  /** Characters the AI sent back so far (thinking and text). */
  chars: number;
  /** Seconds since the call started (or the wait, before it). */
  seconds: number;
  /** The last line the AI thought or wrote. */
  line: string;
  /** What that line is: 思考, 回覆, 工具, 結果, 送出. */
  lineKind: string;
}

const LINE_KIND: Record<string, string> = { sent: "送出", thinking: "思考", text: "回覆", tool: "工具", result: "結果" };

/** The last readable line of what the AI wrote; JSON answers are read through their escapes. */
export function lastLine(text: string): string {
  const lines = text
    .replace(/\\n/g, "\n")
    .replace(/\\"/g, '"')
    .split("\n")
    .map((l) => l.trim().replace(/^[{}[\]",:\s]+/, "").replace(/[{}[\]",:\s]+$/, ""))
    .filter(Boolean);
  const last = lines[lines.length - 1] ?? "";
  return last.length > 200 ? "…" + last.slice(-200) : last;
}

/**
 * How far the latest call (begun at or after `after`, ms) has come: sent 6%,
 * thinking up to 35%, writing up to 95% by what came back against what such
 * a call usually sends; never below a line that rises with time, and 100%
 * only when it is done.
 */
export function estimate(entries: LiveEntry[], kind: WaitKind, after: number, now: number): Progress {
  const usual = USUAL[kind];
  const fresh = entries.filter((e) => e.n > 0 && Date.parse(e.at) >= after - 1000);
  const start = [...fresh].reverse().find((e) => e.kind === "call");
  const mine = start ? fresh.filter((e) => e.call === start.call) : [];
  const began = start ? Date.parse(start.at) : after || now;
  const seconds = Math.max(0, Math.floor((now - began) / 1000));

  let phase: Phase = "start";
  let thinking = 0;
  let text = 0;
  let run = "";
  let runKind = "";
  for (const e of mine) {
    const k = e.kind ?? "";
    if (k === "thinking") thinking += e.text?.length ?? 0;
    if (k === "text") text += e.text?.length ?? 0;
    if (k === "call") continue;
    if (k === "sent" || k === "thinking" || k === "text" || k === "done" || k === "error") phase = k;
    if (k === "tool" || k === "result") phase = "tool";
    if (LINE_KIND[k] && e.text) {
      run = e.delta && k === runKind ? run + e.text : e.text;
      runKind = k;
    }
  }
  if (start && phase === "start") phase = "sent";

  let byWork = 2;
  if (phase === "sent") byWork = 6;
  if (phase === "thinking") byWork = 6 + 29 * Math.min(1, thinking / usual.thinking);
  if (phase === "text" || phase === "tool") byWork = 35 + 60 * Math.min(1, text / usual.text);
  const byTime = 92 * (1 - Math.exp(-seconds / usual.tau));
  const percent = phase === "done" ? 100 : Math.round(Math.min(97, Math.max(byWork, byTime)));
  return { percent, phase, call: start?.call ?? "", chars: thinking + text, seconds, line: lastLine(run), lineKind: LINE_KIND[runKind] ?? "" };
}

const VERBS: Record<WaitKind, Record<Phase, string>> = {
  ask: { start: "正在把專案交給 AI", sent: "AI 正在讀專案", thinking: "AI 正在想要問你什麼", text: "AI 正在寫問題", tool: "AI 正在查看專案", done: "正在整理問題", error: "AI 沒有回應" },
  write: { start: "正在整理你的回答", sent: "AI 正在讀你的回答與專案", thinking: "AI 正在構思工作文檔", text: "AI 正在寫工作文檔", tool: "AI 正在查看專案", done: "正在存檔並連到積木", error: "AI 沒有回應" },
  plan: { start: "正在送出需求", sent: "AI 正在讀需求與積木圖", thinking: "AI 正在規劃", text: "AI 正在寫提案", tool: "AI 正在查看程式碼", done: "正在整理提案", error: "AI 沒有回應" },
};

/** What the floating line says the AI is doing. */
export function verb(kind: WaitKind, phase: Phase): string {
  return VERBS[kind][phase];
}

// A construction (spec 26): how far it has come, from its progress events
// and the builder's actions.

/** One event of a construction's action stream. */
export interface BuildEvent {
  seq: number;
  type: string;
  at: string;
  payload: Record<string, any>;
}

export interface BuildState {
  /** 0..100, an estimate. */
  percent: number;
  /** The step TealPrint is on: snapshot, builder, tests, retry, checks, terms, ask, done. */
  step: string;
  /** What TealPrint says it is doing. */
  message: string;
  /** Seconds since the construction started. */
  seconds: number;
  /** The builder's actions so far. */
  actions: number;
  /** Changes marked to blocks so far. */
  marks: number;
  /** The builder's last action. */
  line: string;
}

export const MARK_OP: Record<string, string> = { add: "新增", modify: "修改", delete: "刪除", command: "指令", install: "安裝", uninstall: "卸載", baseline: "接受現況" };

/** How far each step may rise while it lasts (its next step starts higher). */
const STEP_TOP: Record<string, number> = { snapshot: 9, builder: 72, tests: 88, checks: 94, terms: 98 };

const shown = (e: BuildEvent) => e.type === "ToolActionRecorded" || e.type === "ChangeMarked" || (e.type === "HandGate" && e.payload.decision !== "allow");

/** One line for an action of the builder. */
export function actionLine(e: BuildEvent): string {
  const p = e.payload;
  if (e.type === "HandGate") return `${p.decision === "deny" ? "拒絕" : p.by === "user" ? `你回答「${p.answer}」` : "問你"} ${p.command ?? ""}`.trim();
  if (e.type === "ChangeMarked") return `標記 ${p.label || `${MARK_OP[p.op] ?? p.op} ${p.path || p.command || ""}`}`.trim();
  return [p.tool, p.summary].filter(Boolean).join(" ");
}

/**
 * How far a construction has come: the step's own value, rising toward the
 * next step by the builder's actions and the time the step has taken; 100%
 * only when it is done. A question to you holds it until the builder acts
 * again (no progress event says it went back to building).
 */
export function buildEstimate(events: BuildEvent[], now: number): BuildState {
  const progress = events.filter((e) => e.type === "BuildProgress");
  let last = progress[progress.length - 1];
  if (last?.payload.step === "ask" && events.some((e) => e.seq > last!.seq && shown(e))) {
    last = [...progress].reverse().find((e) => e.payload.step !== "ask") ?? last;
  }
  const first = progress[0] ?? events[0];
  const began = first ? Date.parse(first.at) : now;
  const step = String(last?.payload.step ?? "");
  const value = 100 * Math.max(0, Math.min(1, Number(last?.payload.progress ?? 0)));
  const inStep = last ? Math.max(0, (now - Date.parse(last.at)) / 1000) : 0;
  const actions = events.filter((e) => e.type === "ToolActionRecorded");
  const top = STEP_TOP[step];
  let percent = value;
  if (step === "done") percent = 100;
  else if (top !== undefined && top > value) {
    const acted = actions.filter((e) => e.seq > (last?.seq ?? 0)).length;
    percent = value + (top - value) * (1 - Math.exp(-(acted / 30 + inStep / (step === "builder" ? 240 : 60))));
  }
  const lastShown = [...events].reverse().find(shown);
  return {
    percent: step === "done" ? 100 : Math.min(99, Math.round(percent)),
    step,
    message: String(last?.payload.message ?? ""),
    seconds: Math.max(0, Math.floor((now - began) / 1000)),
    actions: actions.length,
    marks: events.filter((e) => e.type === "ChangeMarked").length,
    line: lastShown ? actionLine(lastShown) : "",
  };
}
