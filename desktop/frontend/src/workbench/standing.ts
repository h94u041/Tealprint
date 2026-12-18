// Where each sentence and block stands against tig: one answer, worked out once,
// that the block graph, the side bars, the block's tab, the document viewer and the
// problems panel all read. Pure, so what counts as what is easy to test.

import type { TigFinding, TigRelations, TigReport, TigSentence } from "../api/client";
import { isMatched, pendingLinks, sentenceKey } from "./docpieces.ts";
import type { Light } from "./lights.ts";
import type { Place, TigFilter } from "./place.ts";

export interface SentenceState {
  /** In the design, some code is agreed to go with it, and that code is accepted. */
  matched: boolean;
  /** Waiting for you: a guess, a correspondence, or words that changed. */
  pending: boolean;
  /** Commits on it nobody has accepted yet. */
  candidates: string[];
  /** Why it and the code have moved apart, in words. */
  stale: string[];
  disputed: boolean;
  /** The intents in dispute on it. One retired by a side of the dispute no longer shows on the line. */
  disputes: string[];
}

export interface Standing {
  sentences: number;
  matched: number;
  pending: number;
  candidate: number;
  stale: number;
  disputed: number;
}

const EMPTY: Standing = { sentences: 0, matched: 0, pending: 0, candidate: 0, stale: 0, disputed: 0 };

const WORDS: [RegExp, (m: RegExpExecArray) => string][] = [
  [/^the main document does not exist/, () => "主文檔不存在"],
  [/^links to (.+), which does not exist/, (m) => `連到 ${m[1]}，但它不存在`],
  [/^the main document does not reach this document/, () => "主文檔沒有連到這份文檔"],
  [/^the design changed after this file was built for it/, () => "設計改了，這個檔案沒有跟上"],
  [/^the file changed outside the footprint after it was built/, () => "這個檔案照設計做好之後，又在紀錄之外被改了"],
  [/^the file built for this design is gone/, () => "照這個設計做出的檔案不見了"],
  [/^a proposed link: the file changed since/, () => "提議對應之後，這個檔案又改了"],
  [/^the line holds a mark in the old format/, () => "這行還是舊格式的標記，同步之後會換新"],
  [/^the line's mark holds (.+), a line nothing knows/, (m) => `這行的標記 ${m[1]} 查不到`],
  [/^the sentence names commit (.+), which does not exist/, (m) => `這句話指向的 hashid ${m[1]} 找不到 commit`],
  [/^the file changed outside any commit since these commits built it/, () => "這句話對應的 commit 做出的檔案，之後在 commit 之外又被改了"],
  [/^the file these commits built is gone/, () => "這句話對應的 commit 做出的檔案不見了"],
  [/^decisions were taken apart and nobody has settled them: (\S+) (.*)$/s, (m) => `對這個意圖有互相衝突的決定，還沒有人定案：${m[2]}`],
  [/^the line of a confirmed intent is no longer in any document: (\S+) (.*)$/s, (m) => `已確認的意圖，文檔裡找不到它那一行了：${m[2]}`],
  [/^the sentence was reworded and no commit has followed it: (.*)$/s, (m) => `這句話改過了，但之後沒有新的改動跟上：${m[1]}`],
  [/^the sentence changed and nobody has confirmed it since: (.*)$/s, (m) => `這句話改過了，還沒有人確認：${m[1]}`],
];

/** What tig says, in words for people. Nothing tig reports is dropped: one this does not know shows as tig wrote it. */
export function findingWords(f: Pick<TigFinding, "message">): string {
  for (const [re, say] of WORDS) {
    const m = re.exec(f.message);
    if (m) return say(m);
  }
  return `tig 回報：${f.message}`;
}

const INTENT_IN = /\b(i[0-9a-f]{4,})\b/;
// tig reports a dispute by the intent, not by a place: the words find its line.
const DISPUTE = /^decisions were taken apart and nobody has settled them: (\S+) (.*)$/s;

const findingKey = (block?: string, line?: number) => `${block ?? ""}#${line ?? 0}`;

/** Each finding with the sentence it is about, when it is about one. */
function placed(rel: TigRelations | null, report: TigReport | null) {
  const byLine = new Map<string, TigSentence>();
  const byBlock = new Map<string, TigSentence[]>();
  for (const s of rel?.sentences ?? []) {
    byLine.set(findingKey(s.block, s.line), s);
    byBlock.set(s.block, [...(byBlock.get(s.block) ?? []), s]);
  }
  const all = [...(report?.broken ?? []).map((f) => ({ f, severity: "error" as const })), ...(report?.stale ?? []).map((f) => ({ f, severity: "warning" as const }))];
  return all.map(({ f, severity }) => {
    const exact = f.line ? byLine.get(findingKey(f.block, f.line)) : undefined;
    const dispute = f.code === "intent-disputed" ? DISPUTE.exec(f.message) : null;
    const same = dispute ? (rel?.sentences ?? []).filter((s) => s.text === dispute[2]) : [];
    const sentence = exact ?? (same.length === 1 ? same[0] : undefined);
    return { f, severity, disputed: dispute?.[1], sentence, sentences: exact ? [exact] : same.length ? same : f.block ? (byBlock.get(f.block) ?? []) : [] };
  });
}

/** Where every sentence stands. */
export function sentenceStates(rel: TigRelations | null, report: TigReport | null): Map<string, SentenceState> {
  const candidate = new Set((rel?.commits ?? []).filter((c) => c.acceptance === "candidate" && !c.undone).map((c) => c.short));
  const out = new Map<string, SentenceState>();
  for (const s of rel?.sentences ?? []) {
    out.set(sentenceKey(s), {
      matched: isMatched(s),
      pending: !!s.inferred || pendingLinks(s) > 0 || !!s.intents?.some((i) => i.state === "proposed" || i.review),
      candidates: (s.ids ?? []).filter((id) => candidate.has(id)),
      stale: [],
      disputed: !!s.intents?.some((i) => i.disputed),
      disputes: (s.intents ?? []).filter((i) => i.disputed).map((i) => i.short),
    });
  }
  for (const { f, disputed, sentences } of placed(rel, report)) {
    for (const s of sentences) {
      const st = out.get(sentenceKey(s));
      if (!st) continue;
      if (f.code === "intent-disputed") {
        st.disputed = true;
        if (disputed && !st.disputes.includes(disputed)) st.disputes.push(disputed);
      } else if (f.code !== "review") st.stale.push(findingWords(f));
    }
  }
  return out;
}

/** Whether a sentence belongs under a filter. */
export function inFilter(st: SentenceState | undefined, filter: TigFilter): boolean {
  if (filter === "all") return true;
  if (!st) return filter === "open";
  switch (filter) {
    case "trouble":
      return st.stale.length > 0;
    case "disputed":
      return st.disputed;
    case "pending":
      return st.pending;
    case "candidate":
      return st.candidates.length > 0;
    case "open":
      return !st.matched;
    case "unbound":
      return false;
  }
}

/** Where every block stands, and each commit inside one (by its node, c-<short>). */
export function standings(rel: TigRelations | null, states: Map<string, SentenceState>): Map<string, Standing> {
  const out = new Map<string, Standing>();
  const of = (id: string) => {
    let st = out.get(id);
    if (!st) out.set(id, (st = { ...EMPTY }));
    return st;
  };
  const count = (st: Standing, s: SentenceState) => {
    st.sentences++;
    if (s.matched) st.matched++;
    if (s.pending) st.pending++;
    if (s.stale.length) st.stale++;
    if (s.disputed) st.disputed++;
  };
  for (const s of rel?.sentences ?? []) {
    const state = states.get(sentenceKey(s));
    if (!state) continue;
    for (const b of s.blocks ?? []) count(of(b), state);
    for (const id of s.ids ?? []) count(of(`c-${id}`), state);
  }
  const candidate = new Set((rel?.commits ?? []).filter((c) => c.acceptance === "candidate" && !c.undone).map((c) => c.short));
  for (const c of candidate) of(`c-${c}`).candidate = 1;
  for (const b of rel?.blocks ?? []) {
    const n = (b.commits ?? []).filter((c) => candidate.has(c)).length;
    if (n) of(b.id).candidate = n;
  }
  return out;
}

/** The lights on a block: nothing to see, none at all. */
export function standingLights(st: Standing | undefined): Light[] {
  if (!st) return [];
  const out: Light[] = [];
  if (st.disputed) out.push({ tone: "dispute", n: st.disputed, title: `有爭議 ${st.disputed} 句：決定互相衝突，還沒有人定案` });
  if (st.stale) out.push({ tone: "fail", n: st.stale, title: `沒跟上 ${st.stale} 句：文句和程式走開了` });
  if (st.pending) out.push({ tone: "ask", n: st.pending, title: `等你確認 ${st.pending} 句` });
  if (st.candidate) out.push({ tone: "check", n: st.candidate, title: `候選 ${st.candidate} 個 commit：還沒有人接受` });
  return out;
}

/** The lights on one sentence: what is wrong with it, and what waits for a decision on its code. */
export function sentenceLights(st: SentenceState | undefined): Light[] {
  if (!st) return [];
  const out: Light[] = [];
  if (st.disputed) out.push({ tone: "dispute", n: 1, title: "有爭議：決定互相衝突，還沒有人定案" });
  if (st.stale.length) out.push({ tone: "fail", n: st.stale.length, title: st.stale.join("\n") });
  if (st.candidates.length) out.push({ tone: "check", n: st.candidates.length, title: `候選：${st.candidates.join("、")} 還沒有人接受` });
  return out;
}

/** Where every document stands: its sentences added up. */
export function docStandings(rel: TigRelations | null, states: Map<string, SentenceState>): Map<string, Standing> {
  const out = new Map<string, Standing>();
  for (const s of rel?.sentences ?? []) {
    const state = states.get(sentenceKey(s));
    if (!state) continue;
    const st = out.get(s.path) ?? { ...EMPTY };
    st.sentences++;
    if (state.matched) st.matched++;
    if (state.pending) st.pending++;
    if (state.stale.length) st.stale++;
    if (state.disputed) st.disputed++;
    st.candidate += state.candidates.length;
    out.set(s.path, st);
  }
  return out;
}

/** Which sentences a light leads to. */
export function filterOfLight(l: Light): TigFilter {
  return l.tone === "dispute" ? "disputed" : l.tone === "fail" ? "trouble" : l.tone === "ask" ? "pending" : l.tone === "check" ? "candidate" : "all";
}

export interface TigRow {
  key: string;
  filter: Exclude<TigFilter, "all">;
  /** It is what `tigwx check` reports, so it counts as a problem. */
  check?: boolean;
  severity: "error" | "warning" | "info";
  message: string;
  /** Where it is, for reading: a place in a document, or a file. */
  where?: string;
  place: Place | null;
  /** A file it is about as well, when the row itself leads elsewhere. */
  file?: string;
}

const sentencePlace = (s: TigSentence): Place => ({ kind: "sentence", path: s.path, line: s.line, text: s.text });
const whereOf = (s: TigSentence) => `${s.path}:${s.line}`;

/** Everything tig has to say about the project, each row leading to where it is. */
export function tigRows(rel: TigRelations | null, report: TigReport | null, states: Map<string, SentenceState>): TigRow[] {
  const rows: TigRow[] = [];
  const shown = new Set<string>();
  placed(rel, report).forEach(({ f, severity, disputed, sentence, sentences }, i) => {
    const words = findingWords(f);
    const intent = INTENT_IN.exec(f.message)?.[1];
    // A finding about a file names the sentence by its line in the document, not the file's.
    const file = f.code === "code-away" || (!f.code && f.path && !f.path.endsWith(".md")) ? f.path : undefined;
    const s = sentence ?? (sentences.length === 1 ? sentences[0] : undefined);
    // A dispute is settled on the intent's page, where the sides of it are.
    const place: Place | null = disputed ? { kind: "intent", ref: disputed } : s ? sentencePlace(s) : intent ? { kind: "intent", ref: intent } : f.path ? (f.path.endsWith(".md") && f.line ? { kind: "sentence", path: f.path, line: f.line, text: "" } : { kind: "file", path: f.path }) : null;
    const filter = f.code === "intent-disputed" ? "disputed" : "trouble";
    if (s) shown.add(`${filter}:${sentenceKey(s)}`);
    rows.push({ key: `f${i}`, filter, check: true, severity, message: words, where: file ?? (s ? whereOf(s) : f.path ? `${f.path}${f.line ? `:${f.line}` : ""}` : undefined), place, file });
  });
  const commits = new Map((rel?.commits ?? []).map((c) => [c.short, c]));
  for (const c of rel?.commits ?? []) {
    if (c.acceptance === "candidate" && !c.undone) rows.push({ key: `c${c.short}`, filter: "candidate", severity: "info", message: `候選 ${c.short}：${c.intent}`, place: { kind: "commit", ref: c.short } });
  }
  for (const id of report?.unbound ?? []) {
    rows.push({ key: `u${id}`, filter: "unbound", severity: "info", message: `${id} 還沒有文句對到它：${commits.get(id)?.intent ?? ""}`, place: { kind: "commit", ref: id } });
  }
  const undesigned = report?.undesigned ?? [];
  if (undesigned.length) {
    const rest = rel?.blocks.some((b) => b.id === "b-rest");
    const named = undesigned.slice(0, 3).join("、") + (undesigned.length > 3 ? "…" : "");
    rows.push({ key: "undesigned", filter: "unbound", severity: "info", message: `${undesigned.length} 個檔案還沒有文句提到：${named}`, place: rest ? { kind: "block", id: "b-rest" } : { kind: "file", path: undesigned[0] }, file: undesigned[0] });
  }
  for (const s of rel?.sentences ?? []) {
    const st = states.get(sentenceKey(s));
    if (!st) continue;
    if (st.disputed && !shown.has(`disputed:${sentenceKey(s)}`)) rows.push({ key: `d${sentenceKey(s)}`, filter: "disputed", severity: "warning", message: `有爭議：${s.text}`, where: whereOf(s), place: sentencePlace(s) });
    if (st.pending) rows.push({ key: `p${sentenceKey(s)}`, filter: "pending", severity: "info", message: `等你確認：${s.text}`, where: whereOf(s), place: sentencePlace(s) });
    if (!st.matched) rows.push({ key: `o${sentenceKey(s)}`, filter: "open", severity: "info", message: `還沒對照：${s.text}`, where: whereOf(s), place: sentencePlace(s) });
  }
  return rows;
}

/** How many of each filter there are. */
export function rowCounts(rows: TigRow[]): Record<TigFilter, number> {
  const out: Record<TigFilter, number> = { all: rows.length, trouble: 0, disputed: 0, pending: 0, candidate: 0, open: 0, unbound: 0 };
  for (const r of rows) out[r.filter]++;
  return out;
}

/** The number on the problems panel: what `tigwx check` says is wrong, no more and no less. */
export const problemTotal = (report: TigReport | null) => (report?.broken?.length ?? 0) + (report?.stale?.length ?? 0);

export const FILTER_TEXT: Record<TigFilter, string> = {
  all: "全部",
  trouble: "沒跟上",
  disputed: "有爭議",
  pending: "等你確認",
  candidate: "候選",
  open: "還沒對照",
  unbound: "沒對到文句",
};
