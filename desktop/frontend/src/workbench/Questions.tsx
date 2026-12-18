import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { CoreClient, FlowNode, LiveEntry } from "../api/client";
import { DocText } from "./DocRefs";
import { estimate, verb, type WaitKind } from "./progress";
import { FoldMark, Shut } from "./Shut";
import "./questions.css";
import { composing } from "./ime";
import { IconCheck, IconChevron } from "./Icons";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// Questions one at a time, and the wait for the AI (spec 25).

interface Choice {
  label: string;
  description?: string;
  detail?: string;
}

/** A question's options: described ones, or the older labels only. */
function choicesOf(q: FlowNode): Choice[] {
  const described: Choice[] = Array.isArray(q.attrs.choices) ? q.attrs.choices : [];
  if (described.length) return described;
  return (q.attrs.options ?? []).map((label: string) => ({ label }));
}

/** What the user has picked for one question, kept until it is sent. */
interface Draft {
  picked: string[];
  custom: string;
  /** The answer is the custom text (single choice). */
  own: boolean;
}

const draftKey = (id: string) => `tealprint.answer.${id}`;
const empty: Draft = { picked: [], custom: "", own: false };

function loadDraft(id: string): Draft {
  try {
    const raw = localStorage.getItem(draftKey(id));
    return raw ? { ...empty, ...JSON.parse(raw) } : empty;
  } catch {
    return empty;
  }
}

function saveDraft(id: string, d: Draft | null) {
  try {
    if (d) localStorage.setItem(draftKey(id), JSON.stringify(d));
    else localStorage.removeItem(draftKey(id));
  } catch {}
}

/** The answer a draft makes: one label, several joined, or the user's own words. */
function answerOf(q: FlowNode, d: Draft): string {
  const custom = d.custom.trim();
  if (q.attrs.multiSelect) return [...d.picked, ...(custom ? [custom] : [])].join("、");
  return d.own ? custom : (d.picked[0] ?? "");
}

/**
 * The questions one at a time, like Claude Code: a row of lights (one per
 * question and the last for sending), numbered options with one line each
 * that opens to the detail, your own words as the last option, and a last
 * page to check everything before it is sent.
 */
export function QuestionSteps(props: {
  questions: FlowNode[];
  /** Sends every answer; throws when it did not go through. */
  onSubmit: (answers: { id: string; answer: string }[]) => Promise<void>;
  /** What sending does, on the last page. */
  submitText?: string;
  submitHint?: string;
  /** The narrow work list. */
  compact?: boolean;
  autoFocus?: boolean;
}) {
  const questions = useMemo(() => [...props.questions].sort((a, b) => (a.id < b.id ? -1 : 1)), [props.questions]);
  const n = questions.length;
  const [step, setStep] = useState(0);
  const [drafts, setDrafts] = useState<Record<string, Draft>>(() => Object.fromEntries(questions.map((q) => [q.id, loadDraft(q.id)])));
  const [cursor, setCursor] = useState(0);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const customInput = useRef<HTMLTextAreaElement>(null);

  // New questions: their drafts; a step past the end goes to the last page.
  const ids = questions.map((q) => q.id).join(",");
  useEffect(() => {
    setDrafts((cur) => Object.fromEntries(questions.map((q) => [q.id, cur[q.id] ?? loadDraft(q.id)])));
    setStep((s) => Math.min(s, n));
  }, [ids]);
  useEffect(() => {
    setCursor(0);
    setOpen(new Set());
  }, [step]);
  useEffect(() => {
    if (props.autoFocus) box.current?.focus({ preventScroll: true });
  }, [props.autoFocus]);

  if (n === 0) return null;
  const q = step < n ? questions[step] : null;
  const draft = (id: string) => drafts[id] ?? empty;
  const answer = (x: FlowNode) => answerOf(x, draft(x.id));
  const missing = questions.filter((x) => !answer(x)).length;
  const choices = q ? choicesOf(q) : [];
  const multi = !!q?.attrs.multiSelect;

  const update = (id: string, d: Draft) => {
    setDrafts((cur) => ({ ...cur, [id]: d }));
    saveDraft(id, d);
  };
  const go = (to: number) => setStep(Math.max(0, Math.min(n, to)));
  const pick = (i: number) => {
    if (!q) return;
    setCursor(i);
    const d = draft(q.id);
    if (i === choices.length) {
      update(q.id, { ...d, own: !multi });
      customInput.current?.focus();
      return;
    }
    const label = choices[i].label;
    if (multi) {
      update(q.id, { ...d, picked: d.picked.includes(label) ? d.picked.filter((x) => x !== label) : [...d.picked, label] });
      return;
    }
    update(q.id, { ...d, picked: [label], own: false });
    window.setTimeout(() => go(step + 1), 160); // like Claude Code: choosing moves on
  };
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      await props.onSubmit(questions.map((x) => ({ id: x.id, answer: answer(x) })));
      for (const x of questions) saveDraft(x.id, null);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const onKey = (e: React.KeyboardEvent) => {
    const typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement;
    if (typing && e.key !== "Enter" && e.key !== "Escape" && e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
    // Your own words can run over several lines: Shift+Enter breaks the line.
    if (typing && ((e.key === "Enter" && e.shiftKey) || composing(e))) return;
    if (typing && (e.key === "ArrowUp" || e.key === "ArrowDown") && (e.target as HTMLTextAreaElement).value.includes("\n")) return;
    if (!q) {
      if (e.key === "ArrowLeft") go(step - 1);
      if (e.key === "Enter" && !missing && !busy) submit();
      return;
    }
    const count = choices.length + 1;
    if (!typing && /^[1-9]$/.test(e.key) && Number(e.key) <= count) {
      e.preventDefault();
      pick(Number(e.key) - 1);
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      setCursor((c) => (c + 1) % count);
      if (typing) box.current?.focus();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setCursor((c) => (c + count - 1) % count);
      if (typing) box.current?.focus();
    } else if (e.key === "ArrowRight" && !typing) {
      go(step + 1);
    } else if (e.key === "ArrowLeft" && !typing) {
      go(step - 1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      if (typing || multi || cursor === choices.length) {
        if (answer(q)) go(step + 1);
      } else pick(cursor);
    } else if (e.key === "Escape" && typing) {
      box.current?.focus();
    }
  };

  return (
    <div className={`qsteps ${props.compact ? "compact" : ""}`} ref={box} tabIndex={0} onKeyDown={onKey}>
      <div className="qs-lights" role="tablist" aria-label="問題">
        {questions.map((x, i) => (
          <button
            key={x.id}
            role="tab"
            aria-selected={i === step}
            className={`qs-light ${answer(x) ? "done" : ""} ${i === step ? "now" : ""}`}
            title={`${i + 1}. ${x.attrs.header || x.attrs.text}${answer(x) ? `：${answer(x)}` : ""}`}
            onClick={() => go(i)}
          />
        ))}
        <button role="tab" aria-selected={step === n} className={`qs-light send ${!missing ? "done" : ""} ${step === n ? "now" : ""}`} title="檢查並送出" onClick={() => go(n)} />
        <span className="qs-count">{q ? `第 ${step + 1}／${n} 題` : "檢查並送出"}</span>
      </div>

      {q ? (
        <>
          <div className="qs-head">
            {q.attrs.header && <span className="qs-chip">{q.attrs.header}</span>}
            {multi && <span className="qs-multi">可以多選</span>}
          </div>
          <div className="qs-text">
            <DocText text={q.attrs.text} />
          </div>
          <ol className="qs-options">
            {choices.map((c, i) => {
              const picked = draft(q.id).picked.includes(c.label) && !(draft(q.id).own && !multi);
              const more = !!(c.detail || c.description);
              const shown = open.has(i);
              return (
                <li key={c.label} className={`qs-option ${picked ? "picked" : ""} ${cursor === i ? "cursor" : ""}`} onClick={() => pick(i)} onMouseEnter={() => setCursor(i)}>
                  <span className="qs-pointer">{cursor === i && <IconChevron size={12} />}</span>
                  <span className="qs-num">{multi ? <span className={`qs-box ${picked ? "on" : ""}`}>{picked && <IconCheck size={10} />}</span> : `${i + 1}.`}</span>
                  <span className="qs-body">
                    <span className="qs-label">{c.label}</span>
                    {c.description && (
                      <span className={`qs-desc ${shown ? "open" : ""}`}>
                        <DocText text={c.description} />
                      </span>
                    )}
                    {shown && c.detail && (
                      <span className="qs-detail">
                        <DocText text={c.detail} />
                      </span>
                    )}
                  </span>
                  {more && (
                    <button
                      className="qs-more"
                      title={shown ? "收起說明" : "詳細說明"}
                      aria-expanded={shown}
                      onClick={(e) => {
                        e.stopPropagation();
                        setOpen((s) => {
                          const next = new Set(s);
                          if (next.has(i)) next.delete(i);
                          else next.add(i);
                          return next;
                        });
                      }}
                    >
                      <FoldMark open={shown} size={14} />
                    </button>
                  )}
                </li>
              );
            })}
            <li
              className={`qs-option own ${draft(q.id).own || (multi && draft(q.id).custom.trim()) ? "picked" : ""} ${cursor === choices.length ? "cursor" : ""}`}
              onClick={() => pick(choices.length)}
              onMouseEnter={() => setCursor(choices.length)}
            >
              <span className="qs-pointer">{cursor === choices.length && <IconChevron size={12} />}</span>
              <span className="qs-num">{multi ? "＋" : `${choices.length + 1}.`}</span>
              <span className="qs-body">
                <textarea
                  ref={customInput}
                  rows={1}
                  className="qs-own"
                  value={draft(q.id).custom}
                  placeholder={multi ? "另外補充…（Shift+Enter 換行）" : "自己輸入…（Shift+Enter 換行）"}
                  onFocus={() => {
                    setCursor(choices.length);
                    if (!multi) update(q.id, { ...draft(q.id), own: true });
                  }}
                  onChange={(e) => update(q.id, { ...draft(q.id), custom: e.target.value, own: !multi })}
                />
              </span>
            </li>
          </ol>
          <div className="qs-nav">
            <span className="qs-keys">數字鍵選擇 · ↑↓ 移動 · Enter 下一題 · ←→ 換題</span>
            <button disabled={step === 0} onClick={() => go(step - 1)}>
              上一題
            </button>
            <button className={answer(q) ? "primary" : ""} disabled={!answer(q)} onClick={() => go(step + 1)}>
              {step === n - 1 ? "檢查" : "下一題"}
            </button>
          </div>
        </>
      ) : (
        <>
          <div className="qs-text">檢查你的回答</div>
          <ol className="qs-review">
            {questions.map((x, i) => (
              <li key={x.id} onClick={() => go(i)} title="回到這一題">
                <span className="qs-chip">{x.attrs.header || `第 ${i + 1} 題`}</span>
                <span className="qs-q">
                  <DocText text={x.attrs.text} />
                </span>
                <span className={`qs-a ${answer(x) ? "" : "missing"}`}>{answer(x) || "還沒回答"}</span>
              </li>
            ))}
          </ol>
          {error && <ErrorLine text={error} />}
          <div className="qs-nav">
            <span className="qs-keys">{missing ? `還有 ${missing} 題沒回答` : (props.submitHint ?? "送出後就不能再改")}</span>
            <button onClick={() => go(n - 1)}>上一題</button>
            <button className="primary" disabled={missing > 0 || busy} onClick={submit}>
              {busy ? "送出中…" : (props.submitText ?? "送出")}
            </button>
          </div>
        </>
      )}
    </div>
  );
}

const SPIN = ["·", "✢", "✳", "✶", "✻", "✽", "✻", "✶", "✳", "✢"]; // taste-skill-ignore: the wait spinner (spec 25) is a glyph animation, not an emoji
const LIGHTS = 20;

/**
 * What a wait looks like (spec 25, 26): a row of lights with the percentage,
 * a floating line of what is happening with the time, the last line, and a
 * box to add something meanwhile. With `thin` (the side bar, spec 27) it is
 * one line — thin lights, the percentage and what is happening — until
 * clicked; opened, it starts with the mark to fold it back and the box
 * extends out to the right.
 */
export function WaitBox(props: {
  percent: number;
  /** The clock (ms), for the spinner. */
  now: number;
  /** What is happening, e.g. "AI 正在規劃". */
  verb: string;
  /** After it: the seconds and what came back. */
  meta: string;
  line?: string;
  lineKind?: string;
  /** What the percentage is based on. */
  lightsTitle: string;
  onAdd?: (text: string) => Promise<unknown>;
  /** The button: 補充, 插話. */
  addText: string;
  placeholder: string;
  /** The line after something was added: 已補充, 已傳給施工者. */
  addedText: string;
  /** What happens to what is added. */
  addedHint?: string;
  /** One line until clicked (the side bar). */
  thin?: boolean;
  /** Buttons shown once opened from one line: 取消規劃, 停止施工. */
  extra?: ReactNode;
  compact?: boolean;
}) {
  const [text, setText] = useState("");
  const [added, setAdded] = useState<string[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(!props.thin);
  const input = useRef<HTMLTextAreaElement>(null);
  const lit =Math.floor((props.percent / 100) * LIGHTS);
  const spin = SPIN[Math.floor(props.now / 150) % SPIN.length];

  useEffect(() => {
    if (props.thin && open) input.current?.focus();
  }, [props.thin, open]);

  const send = async () => {
    const t = text.trim();
    if (!t || !props.onAdd) return;
    setError(null);
    try {
      await props.onAdd(t);
      setAdded((a) => [...a, t]);
      setText("");
    } catch (e) {
      setError(errorWords(e));
    }
  };

  if (props.thin && !open) {
    const thinLit = Math.floor(props.percent / 10);
    return (
      <div
        className="waiting thin"
        role="button"
        tabIndex={0}
        title={`點一下展開：燈條、最後一行${props.onAdd ? `、${props.addText}` : ""}`}
        onClick={() => setOpen(true)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            setOpen(true);
          }
        }}
      >
        <span className="thin-lights" title={props.lightsTitle}>
          {Array.from({ length: 10 }, (_, i) => (
            <span key={i} className={i < thinLit ? "on" : i === thinLit ? "now" : ""} />
          ))}
        </span>
        <b className="thin-pct">{props.percent}%</b>
        <span className="thin-text">
          <span className="wait-spin">{spin}</span>
          {props.verb}… <span className="wait-meta">{props.meta}</span>
        </span>
      </div>
    );
  }

  return (
    <div className={`waiting ${props.compact ? "compact" : ""} ${props.thin ? "opened" : ""}`}>
      <div className="wait-lights" title={props.lightsTitle}>
        {props.thin && <Shut onClick={() => setOpen(false)} />}
        {Array.from({ length: LIGHTS }, (_, i) => (
          <span key={i} className={i < lit ? "on" : i === lit ? "now" : ""} />
        ))}
        <b>{props.percent}%</b>
      </div>
      <div className="wait-status">
        <span className="wait-spin">{spin}</span>
        <span className="wait-verb">{props.verb}…</span>
        <span className="wait-meta">{props.meta}</span>
      </div>
      {props.line && (
        <div className="wait-line" title={props.line}>
          {props.lineKind ? `${props.lineKind}：` : ""}
          {props.line}
        </div>
      )}
      {props.onAdd && (
        <form
          className={`wait-add ${props.thin ? "extend" : ""}`}
          onSubmit={(e) => {
            e.preventDefault();
            send();
          }}
        >
          <textarea
            ref={input}
            rows={1}
            value={text}
            placeholder={props.placeholder}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.shiftKey && !composing(e)) {
                e.preventDefault();
                send();
              } else if (e.key === "Escape" && props.thin) {
                setOpen(false);
                setText("");
              }
            }}
          />
          <button type="submit" disabled={!text.trim()}>
            {props.addText}
          </button>
        </form>
      )}
      {props.extra && <div className="row wait-extra">{props.extra}</div>}
      {added.length > 0 && (
        <div className="wait-added" title={added.join("\n")}>
          {props.addedText} {added.length} 則{props.addedHint ? `：${props.addedHint}` : ""}
        </div>
      )}
      {error && <ErrorLine text={error} />}
    </div>
  );
}

/** The wait for the AI: lights by its tail (an estimate), what it is doing, its last line. */
export function WaitingAI(props: {
  client: CoreClient;
  /** Whose tail: the document or the request. */
  subject: string;
  kind: WaitKind;
  /** When this wait began (ms); calls before it are not this wait's. */
  after?: number;
  onSupplement?: (text: string) => Promise<unknown>;
  /** What happens to what is added. */
  supplementHint?: string;
  compact?: boolean;
  /** One line until clicked (the side bar, spec 27). */
  thin?: boolean;
  extra?: ReactNode;
}) {
  const { client, subject } = props;
  const [entries, setEntries] = useState<LiveEntry[]>([]);
  const [now, setNow] = useState(() => Date.now());
  const best = useRef<{ call: string; percent: number }>({ call: "", percent: 0 });
  const after = useRef(props.after ?? 0);

  useEffect(() => {
    let alive = true;
    let cursor = "";
    let timer = 0;
    setEntries([]);
    const read = () =>
      client
        .live(subject, cursor)
        .then((t) => {
          if (!alive) return;
          cursor = t.cursor;
          const fresh = t.entries.filter((e) => e.n > 0);
          if (fresh.length) setEntries((cur) => (cur.length > 4000 ? [...cur.slice(-2000), ...fresh] : [...cur, ...fresh]));
        })
        .catch(() => {})
        .finally(() => {
          if (alive) timer = window.setTimeout(read, 400);
        });
    read();
    return () => {
      alive = false;
      window.clearTimeout(timer);
    };
  }, [client, subject]);
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 150);
    return () => window.clearInterval(t);
  }, []);

  const p = estimate(entries, props.kind, after.current, now);
  // It only moves forward within a call.
  if (p.call !== best.current.call) best.current = { call: p.call, percent: 0 };
  best.current.percent = Math.max(best.current.percent, p.percent);

  return (
    <WaitBox
      percent={best.current.percent}
      now={now}
      verb={verb(props.kind, p.phase)}
      meta={`${p.seconds} 秒${p.chars > 0 ? ` · 已收到 ${p.chars.toLocaleString("en-US")} 字` : ""}`}
      line={p.line}
      lineKind={p.lineKind}
      lightsTitle="估算：依 AI 已經送回來的內容與經過的時間，不是確切的進度"
      onAdd={props.onSupplement}
      addText="補充"
      placeholder={props.compact ? "想到什麼可以補充…" : "等待時想到什麼，可以在這裡補充…"}
      addedText="已補充"
      addedHint={props.supplementHint}
      thin={props.thin}
      extra={props.extra}
      compact={props.compact}
    />
  );
}
