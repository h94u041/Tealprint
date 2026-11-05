// A document as the viewer shows it (spec 32): its lines cut into headings, code,
// tables and lines of sentences, each sentence where tig read it. Pure, so the
// line numbers are easy to test.
import type { TigSentence } from "../api/client";

export type Piece =
  | { kind: "heading"; line: number; level: number; text: string }
  | { kind: "raw"; line: number; text: string } // code or a table: drawn as Markdown
  | { kind: "line"; line: number; list: boolean; quote: boolean; depth: number; sentences: TigSentence[]; text: string };

const FENCE = /^\s*(```|~~~)/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const TABLE = /^\s*\|/;
const LIST = /^(\s*)(?:[-*+]|\d+[.)])\s+/;
const QUOTE = /^\s*>\s+/;

export function pieces(text: string, sentences: TigSentence[]): Piece[] {
  const byLine = new Map<number, TigSentence[]>();
  for (const s of sentences) byLine.set(s.line, [...(byLine.get(s.line) ?? []), s]);
  const lines = text.split(/\r?\n/);
  const out: Piece[] = [];
  for (let i = 0; i < lines.length; i++) {
    const line = i + 1;
    const raw = lines[i];
    if (FENCE.test(raw)) {
      let end = i + 1;
      while (end < lines.length && !FENCE.test(lines[end])) end++;
      out.push({ kind: "raw", line, text: lines.slice(i, end + 1).join("\n") });
      i = end;
      continue;
    }
    if (TABLE.test(raw)) {
      let end = i;
      while (end + 1 < lines.length && TABLE.test(lines[end + 1])) end++;
      out.push({ kind: "raw", line, text: lines.slice(i, end + 1).join("\n") });
      i = end;
      continue;
    }
    const h = HEADING.exec(raw);
    if (h) {
      out.push({ kind: "heading", line, level: h[1].length, text: h[2].trim() });
      continue;
    }
    if (!raw.trim()) continue;
    const list = LIST.exec(raw);
    out.push({
      kind: "line",
      line,
      list: !!list,
      quote: QUOTE.test(raw),
      depth: list ? Math.floor(list[1].length / 2) : 0,
      sentences: byLine.get(line) ?? [],
      text: raw.trim(),
    });
  }
  return out;
}

/** The pieces left when some headings (by their line) are folded. */
export function unfolded(all: Piece[], closed: Set<number>): Piece[] {
  const out: Piece[] = [];
  let hiding = 0; // the level of the heading being folded
  for (const p of all) {
    if (p.kind === "heading") {
      if (hiding && p.level > hiding) continue;
      hiding = closed.has(p.line) ? p.level : 0;
      out.push(p);
      continue;
    }
    if (!hiding) out.push(p);
  }
  return out;
}

/** A run of a line's text and the intents covering it. */
export interface Segment {
  text: string;
  intents: string[];
}

/**
 * Cuts a line where its intents start and end. Ranges count characters as tig
 * does (code points), may overlap, and may be out of date: they are clamped.
 */
export function segments(text: string, intents: { short: string; from: number; to: number }[]): Segment[] {
  const chars = Array.from(text);
  const cuts = new Set([0, chars.length]);
  const ranges = intents.map((i) => ({ short: i.short, from: Math.max(0, Math.min(i.from, chars.length)), to: Math.max(0, Math.min(i.to, chars.length)) })).filter((r) => r.from < r.to);
  for (const r of ranges) {
    cuts.add(r.from);
    cuts.add(r.to);
  }
  const at = [...cuts].sort((a, b) => a - b);
  const out: Segment[] = [];
  for (let n = 0; n + 1 < at.length; n++) {
    out.push({ text: chars.slice(at[n], at[n + 1]).join(""), intents: ranges.filter((r) => r.from <= at[n] && r.to >= at[n + 1]).map((r) => r.short) });
  }
  return out.length ? out : [{ text, intents: [] }];
}

const STATES: Record<string, string> = { proposed: "推測", confirmed: "已確認", revised: "已修改", superseded: "已取代", deprecated: "已淘汰", rejected: "已否決" };
const VIA: Record<string, string> = { direct: "直接", smooth: "暢通模式", analysis: "分析拆解", builder: "施工者", planner: "規劃", migrated: "舊標記轉來" };

/** What state an intent is in, and who said so, in words. */
export function intentWords(i: { state: string; review?: boolean; by?: string; via?: string }): string {
  const state = i.review ? "改過，等你確認" : (STATES[i.state] ?? i.state);
  const who = i.by === "human" ? "你" : i.by === "ai" ? "AI" : "";
  const via = i.via ? VIA[i.via] ?? i.via : "";
  return [state, [who, via].filter(Boolean).join("・")].filter(Boolean).join("　");
}

/** How something got into a set, in words. */
export function whyWords(why?: string): string {
  if (!why) return "";
  if (why === "seed") return "你選的";
  const [kind, ...rest] = why.split(":");
  const what = rest.join(":");
  return kind === "commit" ? `來自 ${what}` : kind === "file" ? `共用 ${what}` : why;
}

/** A sentence's key in the viewer: documents can say the same words twice. */
export const sentenceKey = (s: TigSentence) => `${s.path}#${s.line}#${s.text}`;
