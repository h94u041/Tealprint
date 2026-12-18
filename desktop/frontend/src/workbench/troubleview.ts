import type { TroubleReport, TroubleStatus } from "../api/client";

// Troubleshooting (spec 5.14): what the page needs to know without the core.
// 「排錯」 can always be pressed; it lights up once there is something to look into.

/** What a place knows about itself that makes 「排錯」 worth pressing. */
export type TroubleFacts =
  | { kind: "button"; ran: boolean; shown?: boolean; stepsBad?: boolean }
  | { kind: "request"; status: string }
  | { kind: "build"; status: string; failedChecks?: number }
  | { kind: "tig"; problems: number }
  | { kind: "ai"; failed: boolean };

/** Whether 「排錯」 is lit: after a button was pressed or a result was judged, after the AI was called and failed, after a construction failed, when tig has problems. */
export function troubleLit(f: TroubleFacts): boolean {
  switch (f.kind) {
    case "button":
      return f.ran || !!f.shown || !!f.stepsBad;
    case "request":
      return f.status === "failed";
    case "build":
      return f.status === "failed" || (f.failedChecks ?? 0) > 0;
    case "tig":
      return f.problems > 0;
    case "ai":
      return f.failed;
  }
}

export const MARK: Record<TroubleStatus, string> = { ok: "✓", bad: "✗", warn: "!", info: "·" };

/** A tig finding's line in the user's words: the message translated, where it is kept. */
export function tigLine(line: string, words: (message: string) => string): string {
  const m = /^([\s\S]*?)(（[^（）]*）)?$/.exec(line);
  return words(m?.[1] ?? line) + (m?.[2] ?? "");
}

/** The report as plain text: to copy, or to hand to the AI. Fixes done on screen are left out. */
export function reportText(r: TroubleReport): string {
  const at = new Date(r.at);
  const when = isNaN(at.getTime()) ? r.at : at.toLocaleString("zh-TW", { hour12: false });
  const out = [`排錯：${r.title}（${when}）`];
  for (const f of r.findings) {
    out.push(`${MARK[f.status]} ${f.title}${f.seen ? `：${f.seen}` : ""}`);
    if (f.cause) out.push(`  原因：${f.cause}`);
    for (const l of f.lines ?? []) out.push(`  | ${l}`);
    for (const x of f.fixes ?? []) if (x.kind === "edit" || x.kind === "stop" || x.kind === "holder") out.push(`  可以：${x.label}（${x.says}）`);
  }
  return out.join("\n");
}

/** What the AI is asked when a report is handed to it. */
export function askText(r: TroubleReport): string {
  return `這個不能正常運作，請看下面的排錯報告，找出原因並提出怎麼修（要改程式就提案，我核准才改；只是按鍵寫錯就給我新的按鍵）。\n\n${reportText(r)}`;
}

/** The findings worth showing first: what is wrong, then what may be, then the rest. */
export function problems(r: TroubleReport) {
  return r.findings.filter((f) => f.status === "bad" || f.status === "warn");
}
