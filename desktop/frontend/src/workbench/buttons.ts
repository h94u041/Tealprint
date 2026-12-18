// A button: what an agent writes instead of doing it (a fenced block of Markdown),
// which you press and TealPrint itself runs. Pure, so the rules are easy to test;
// TextButton.tsx draws it. A document is not to be trusted, so a block only becomes a
// button when it is whole; what runs is what the button shows, and the rules still
// decide on the core's side.

import type { ButtonItem, ButtonSpec, RunStatus } from "../api/client";

export const BUTTON_LANG = "tealprint";

const KINDS = new Set<string>(["service", "command", "app", "open", "steps"]);
const SCHEME = /^[a-zA-Z][a-zA-Z0-9+.-]*:/;
const WEB = /^https?:\/\/[^\s/]/i;

/** Reads a button's lines; null when they are not one: then they are only text. */
export function parseButton(lines: string[]): ButtonSpec | null {
  const s: Partial<ButtonSpec> & { steps: { do: string; expect: string }[] } = { steps: [] };
  for (const line of lines) {
    const at = line.indexOf(":");
    if (at < 0) {
      if (line.trim() === "") continue;
      return null;
    }
    const key = line.slice(0, at).trim();
    const value = line.slice(at + 1).trim();
    switch (key) {
      case "kind":
        s.kind = value as ButtonSpec["kind"];
        break;
      case "title":
        s.title = value;
        break;
      case "command":
        s.command = value;
        break;
      case "open":
        s.open = value;
        break;
      case "dir":
        s.dir = value;
        break;
      case "where":
        s.where = value;
        break;
      case "step": {
        const arrow = value.indexOf("=>");
        s.steps.push(arrow < 0 ? { do: value, expect: "" } : { do: value.slice(0, arrow).trim(), expect: value.slice(arrow + 2).trim() });
        break;
      }
      default:
        return null;
    }
  }
  if (!s.kind || !KINDS.has(s.kind)) return null;
  const title = s.title || s.command || s.open || "";
  if (!title) return null;
  if ((s.kind === "service" || s.kind === "command" || s.kind === "app") && !s.command) return null;
  if (s.kind === "open" && (!s.open || s.command)) return null;
  if (s.kind === "steps" && (s.steps.length === 0 || s.steps.some((x) => !x.do))) return null;
  if (s.open && !WEB.test(s.open) && (SCHEME.test(s.open) || !inside(s.open))) return null;
  if (s.dir && !inside(s.dir)) return null;
  return {
    kind: s.kind,
    title,
    ...(s.command ? { command: s.command } : {}),
    ...(s.open ? { open: s.open } : {}),
    ...(s.dir ? { dir: s.dir } : {}),
    ...(s.where ? { where: s.where } : {}),
    ...(s.steps.length ? { steps: s.steps } : {}),
  };
}

/** A path that stays inside the project. */
function inside(p: string): boolean {
  const parts = p.replace(/\\/g, "/").split("/");
  return !p.startsWith("/") && !p.startsWith("\\") && !parts.includes("..") && !parts.includes(".git");
}

const VERB: Record<ButtonSpec["kind"], string> = { service: "啟動", command: "執行", app: "開啟", open: "打開", steps: "查看步驟" };

/** What pressing it does, in a word; once it has run, doing it again. */
export function buttonVerb(kind: ButtonSpec["kind"], ended = false): string {
  if (!ended) return VERB[kind];
  return kind === "service" ? "重新啟動" : kind === "command" ? "再執行一次" : VERB[kind];
}

export const running = (run?: Pick<RunStatus, "state">) => run?.state === "running" || run?.state === "ready";

/** How a run is doing, in words. */
export function runWords(kind: ButtonSpec["kind"], run: RunStatus): string {
  switch (run.state) {
    case "running":
      return kind === "service" ? "啟動中，等它回應" : "執行中";
    case "ready":
      return "執行中";
    case "passed":
      return kind === "service" ? "自己結束了" : "完成";
    case "failed":
      return run.exit && run.exit > 0 ? `沒有成功（結束代碼 ${run.exit}）` : "沒有成功";
    case "stopped":
      return "已停止";
    case "closed":
      return "已關閉";
  }
}

const WANTS_RUN = /(開啟|啟動|打開|開一下|跑起來|跑一下|執行|重開|start|launch|serve|\brun\b|\bopen\b)/i;
const WANTS_CHANGE = /(修|改|新增|加入|加上|刪除|移除|重構|實作|寫一|fix|change|implement|refactor|\badd\b)/i;

/**
 * The kept buttons a request is asking for, so it can be pressed right away instead
 * of waiting for the AI. Only when it plainly asks to run something and to change
 * nothing; it never stands in the way of sending the request anyway.
 */
export function matchButtons(text: string, items: ButtonItem[]): ButtonItem[] {
  const t = text.trim();
  if (t.length < 2 || !WANTS_RUN.test(t) || WANTS_CHANGE.test(t)) return [];
  const kept = items.filter((i) => i.kept);
  const named = kept.filter((i) => {
    const port = /:(\d+)/.exec(i.open ?? "")?.[1];
    return (port && new RegExp(`(^|[^0-9])${port}($|[^0-9])`).test(t)) || (i.title.length >= 2 && t.includes(i.title)) || (i.command && t.includes(i.command));
  });
  if (named.length > 0) return named;
  // 「開啟服務」with one service to mean.
  const services = kept.filter((i) => i.kind === "service");
  return /(服務|伺服器|server)/i.test(t) && services.length === 1 ? services : [];
}

/** What a run that failed turns into, when you want it fixed. */
export function fixRequest(s: Pick<ButtonSpec, "title" | "command">, run: Pick<RunStatus, "exit" | "output" | "error">): string {
  const tail = (run.output ?? "").trim().split("\n").slice(-30).join("\n");
  return [`修正：「${s.title}」沒有成功（結束代碼 ${run.exit}）。`, `指令：${s.command ?? ""}`, run.error ?? "", tail ? `輸出的最後：\n${tail}` : ""].filter(Boolean).join("\n");
}

/**
 * A request to fix something you looked at and did not accept. It need not have
 * failed by itself: a page that came up wrong has run perfectly well.
 */
export function notPassed(s: Pick<ButtonSpec, "title" | "command" | "steps">, run: Partial<RunStatus>, note: string, steps: number[]): string {
  const lines = [run.state === "failed" ? fixRequest(s, { exit: run.exit ?? -1, output: run.output, error: run.error }) : `修正：「${s.title}」沒有通過驗證。${s.command ? `\n指令：${s.command}` : ""}`];
  for (const i of steps) if (s.steps?.[i]) lines.push(`沒有通過的步驟：${s.steps[i].do}`);
  if (note) lines.push(`使用者說：${note}`);
  return lines.join("\n");
}

/** What went wrong, in Chinese with what to do (errors.ts). */
export { errorWords } from "./errors.ts";
