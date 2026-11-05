import { useEffect, useMemo, useRef, useState } from "react";
import type { CoreClient, TigCommitLink, TigIntentView, TigRelations, TigSentence, TigSentenceIntent, TigSet } from "../api/client";
import Markdown, { inline } from "../Markdown";
import BuildChoice from "./BuildChoice";
import { HashChip } from "./Commit";
import { IconChevron } from "./Icons";
import { intentWords, pieces, segments, sentenceKey, unfolded, whyWords } from "./docpieces";
import { KIND_TEXT } from "./kinds";

// The document viewer (spec 32): the document on the left, each sentence as tig
// reads it; click one and the right shows what it is bound to — its hashids, what
// they changed, the files and the blocks. Ctrl+click picks several; what they lead
// to is the set a construction would be handed. A line can mean several things:
// each intent covers its own range of it, and you decide on each. A line only
// counts as matched when it is agreed with and a commit on it is accepted.

type Show = "all" | "open" | "bound";

export default function DocRelations(props: {
  client: CoreClient;
  path: string;
  /** The document as you have it, for one tig does not read. */
  content: string;
  version: number;
  /** A sentence to pick (n changes on every jump). */
  focus?: { quote: string; n: number } | null;
  onOpenBlock: (id: string) => void;
  onOpenFile: (path: string) => void;
  onHighlight: (ids: string[]) => void;
  onRequested: () => void;
}) {
  const { client, path } = props;
  const [rel, setRel] = useState<TigRelations | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [picked, setPicked] = useState<string[]>([]);
  const [closed, setClosed] = useState<Set<number>>(new Set());
  const [show, setShow] = useState<Show>("all");
  const [tick, setTick] = useState(0); // a decision made here: read again
  const host = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let alive = true;
    client
      .tigRelations()
      .then((r) => {
        if (!alive) return;
        setRel(r);
        setError(null);
      })
      .catch((e) => alive && setError(String(e)));
    return () => {
      alive = false;
    };
  }, [client, props.version, tick]);

  const sentences = useMemo(() => (rel?.sentences ?? []).filter((s) => s.path === path), [rel, path]);
  const byKey = useMemo(() => new Map(sentences.map((s) => [sentenceKey(s), s])), [sentences]);
  const text = rel?.docs[path] ?? props.content;
  const all = useMemo(() => pieces(text, sentences), [text, sentences]);
  const shown = useMemo(() => unfolded(all, closed), [all, closed]);
  const accepted = useMemo(() => new Set((rel?.commits ?? []).filter((c) => c.acceptance === "accepted").map((c) => c.short)), [rel]);
  const isBound = (s: TigSentence) => !s.inferred && !!s.ids?.some((id) => accepted.has(id));
  const bound = sentences.filter(isBound).length;
  const chosen = picked.map((k) => byKey.get(k)).filter((s): s is TigSentence => !!s);

  // What it lit on the graph goes out when you leave.
  const highlight = useRef(props.onHighlight);
  highlight.current = props.onHighlight;
  useEffect(() => () => highlight.current([]), []);

  // Jumping to a sentence: it is picked and brought into view.
  const jumped = useRef(0);
  const focus = props.focus;
  useEffect(() => {
    if (!focus || jumped.current === focus.n || sentences.length === 0) return;
    jumped.current = focus.n;
    const hit = sentences.find((s) => s.text === focus.quote) ?? sentences.find((s) => s.text.includes(focus.quote));
    if (!hit) return;
    setClosed(new Set());
    setShow("all");
    setPicked([sentenceKey(hit)]);
    window.setTimeout(() => host.current?.querySelector(`[data-line="${hit.line}"]`)?.scrollIntoView({ block: "center" }), 30);
  }, [focus?.n, sentences]); // eslint-disable-line react-hooks/exhaustive-deps

  const pick = (s: TigSentence, more: boolean) => {
    const k = sentenceKey(s);
    const next = more ? (picked.includes(k) ? picked.filter((x) => x !== k) : [...picked, k]) : picked.length === 1 && picked[0] === k ? [] : [k];
    setPicked(next);
    props.onHighlight(next.flatMap((x) => byKey.get(x)?.blocks ?? []));
  };
  const toggle = (line: number) =>
    setClosed((c) => {
      const next = new Set(c);
      next.has(line) ? next.delete(line) : next.add(line);
      return next;
    });
  const dim = (s: TigSentence) => (show === "open" && isBound(s)) || (show === "bound" && !isBound(s));

  return (
    <div className="doc-rel-host" ref={host}>
    <div className="doc-rel">
      <div className="doc-rel-text">
        <div className="doc-rel-bar">
          <div className="seg small">
            <button className={show === "all" ? "on" : ""} onClick={() => setShow("all")}>
              全部 {sentences.length}
            </button>
            <button className={show === "bound" ? "on" : ""} onClick={() => setShow("bound")}>
              已對照 {bound}
            </button>
            <button className={show === "open" ? "on" : ""} onClick={() => setShow("open")}>
              還沒對照 {sentences.length - bound}
            </button>
          </div>
          <span className="hint">點一句看對照；Ctrl＋點可以選多句</span>
        </div>
        {error && <div className="error-text">{error}</div>}
        {!text.trim() && <div className="hint">（還沒有內容）</div>}
        <div className="md">
          {shown.map((p) => {
            if (p.kind === "raw") return <Markdown key={p.line} text={p.text} />;
            if (p.kind === "heading")
              return (
                <button key={p.line} className={`doc-rel-heading md-h md-h${p.level}`} onClick={() => toggle(p.line)} title={closed.has(p.line) ? "展開這一段" : "收起這一段"}>
                  <IconChevron open={!closed.has(p.line)} size={12} />
                  <span>{inline(p.text, `h${p.line}`)}</span>
                </button>
              );
            return (
              <div key={p.line} data-line={p.line} className={`doc-rel-line ${p.list ? "list" : ""} ${p.quote ? "quote" : ""}`} style={p.depth ? { marginLeft: p.depth * 16 } : undefined}>
                {p.sentences.length === 0 && <span className="doc-rel-plain">{inline(p.text, `p${p.line}`)}</span>}
                {p.sentences.map((s) => (
                  <span
                    key={sentenceKey(s)}
                    role="button"
                    tabIndex={0}
                    className={`doc-sentence ${isBound(s) ? "bound" : "open"} ${s.inferred ? "inferred" : ""} ${s.intents?.some((i) => i.review) ? "review" : ""} ${picked.includes(sentenceKey(s)) ? "picked" : ""} ${dim(s) ? "dim" : ""}`}
                    onClick={(e) => pick(s, e.ctrlKey || e.metaKey)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        pick(s, e.ctrlKey || e.metaKey);
                      }
                    }}
                  >
                    <Covered s={s} />
                    {s.ids?.map((id) => (
                      <span key={id} className={`hash-chip ${accepted.has(id) ? "" : "candidate"}`} title={accepted.has(id) ? undefined : "候選：還沒有接受"}>
                        {id}
                      </span>
                    ))}
                  </span>
                ))}
              </div>
            );
          })}
        </div>
      </div>
      <aside className="doc-rel-side">
        <RelationSide
          client={client}
          rel={rel}
          chosen={chosen}
          total={sentences.length}
          bound={bound}
          onPick={(s) => pick(s, false)}
          onOpenBlock={props.onOpenBlock}
          onOpenFile={props.onOpenFile}
          onHighlight={props.onHighlight}
          onRequested={props.onRequested}
          onDecided={() => setTick((n) => n + 1)}
          version={props.version + tick}
        />
      </aside>
    </div>
    </div>
  );
}

/** A line's text, with what each intent covers when it is not simply the line. */
function Covered({ s }: { s: TigSentence }) {
  const parts = segments(s.text, s.intents ?? []);
  if (parts.length === 1 && parts[0].intents.length <= 1) return <>{inline(s.text, `s${s.line}`)}</>;
  return (
    <>
      {parts.map((p, n) => (
        <span key={n} className={p.intents.length > 1 ? "doc-cover many" : p.intents.length ? "doc-cover" : ""} title={p.intents.join("、") || undefined}>
          {inline(p.text, `s${s.line}-${n}`)}
        </span>
      ))}
    </>
  );
}

/** One intent of a line, and your decision on it. */
function IntentRow(props: { client: CoreClient; intent: TigSentenceIntent; version: number; onDecided: (note: string) => void; onError: (e: string) => void }) {
  const { client, intent: i } = props;
  const [before, setBefore] = useState<TigIntentView["previous"] | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setBefore(null);
    if (i.revision < 2) return;
    let alive = true;
    client
      .tigShowIntent(i.short)
      .then((v) => alive && setBefore(v.intent?.previous ?? null))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, i.short, i.revision, props.version]);

  const decide = async (action: "confirm" | "reject" | "retire", note: string) => {
    setBusy(true);
    try {
      await client.tigDecideIntent(i.short, action);
      props.onDecided(note);
    } catch (e) {
      props.onError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const open = i.state === "proposed";
  return (
    <div className="doc-rel-intent-row">
      <div className="doc-rel-commit">
        <span className="hash-chip" title={i.ref}>
          {i.short}#{i.revision}
        </span>
        <span className={`doc-rel-intent-state ${i.review ? "review" : ""}`}>{intentWords(i)}</span>
      </div>
      <div className="doc-rel-intent">{i.text}</div>
      {before && <div className="hint">上一版：{before.text}</div>}
      <div className="doc-rel-actions">
        {(open || i.review) && (
          <button className="vsc-button small" disabled={busy} onClick={() => decide("confirm", "已確認。")}>
            確認
          </button>
        )}
        {open && (
          <button className="vsc-button small secondary" disabled={busy} onClick={() => decide("reject", "已否決。")}>
            否決
          </button>
        )}
        {!open && (
          <button className="vsc-button small secondary" disabled={busy} onClick={() => decide("retire", "已淘汰，文句還在文檔裡。")}>
            淘汰
          </button>
        )}
      </div>
    </div>
  );
}

/** The right side: what the picked sentences are bound to. */
function RelationSide(props: {
  client: CoreClient;
  rel: TigRelations | null;
  chosen: TigSentence[];
  total: number;
  bound: number;
  version: number;
  onPick: (s: TigSentence) => void;
  onOpenBlock: (id: string) => void;
  onOpenFile: (path: string) => void;
  onHighlight: (ids: string[]) => void;
  onRequested: () => void;
  onDecided: () => void;
}) {
  const { client, rel, chosen } = props;
  const [set, setSet] = useState<TigSet | null>(null);
  const [words, setWords] = useState("");
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const seeds = chosen.map((s) => s.text);
  const key = seeds.join("\n");

  useEffect(() => {
    setNote(null);
    if (seeds.length === 0) return setSet(null);
    let alive = true;
    client
      .tigSet({ sentences: seeds })
      .then((s) => alive && setSet(s))
      .catch((e) => alive && setNote(String(e)));
    return () => {
      alive = false;
    };
  }, [client, key, props.version]); // eslint-disable-line react-hooks/exhaustive-deps

  if (chosen.length === 0) {
    return (
      <div className="doc-rel-empty">
        <div className="doc-rel-title">關聯</div>
        <p className="hint">點左邊一句文句，這裡會列出它的 hashid、改動、檔案和積木。</p>
        <p className="hint">
          這份文檔 {props.total} 句：{props.bound} 句已對照，{props.total - props.bound} 句還沒對照。沒有 hashid 的文句在積木圖上是虛線。
        </p>
      </div>
    );
  }

  const commitOf = (id: string): TigCommitLink | undefined => rel?.commits.find((c) => c.short === id || c.id.startsWith(id));
  const ids = [...new Set(chosen.flatMap((s) => s.ids ?? []))];
  const blockIds = [...new Set(chosen.flatMap((s) => s.blocks ?? []))];
  const blocks = (rel?.blocks ?? []).filter((b) => blockIds.includes(b.id));
  const seen = new Set(chosen.map(sentenceKey));
  const others = (set?.sentences ?? []).filter((s) => !seen.has(sentenceKey(s)));
  const one = chosen.length === 1 ? chosen[0] : null;
  const decided = (text: string) => {
    setNote(text);
    props.onDecided();
  };
  const decideWork = async (short: string, state: "accepted" | "rejected") => {
    setBusy(true);
    try {
      await client.tigDecideWork(short, state);
      decided(state === "accepted" ? `${short} 已接受。` : `${short} 已記下拒絕；程式碼沒有動，要還原請用回滾。`);
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  };

  const send = async (now: boolean) => {
    setBusy(true);
    setNote(null);
    try {
      await client.requestSet(words.trim() || `施工這 ${seeds.length} 句：${seeds[0]}`, { sentences: seeds }, now);
      setWords("");
      props.onRequested();
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="doc-rel-panel">
      <div className="doc-rel-title">{one ? "這句對照到" : `這 ${chosen.length} 句對照到`}</div>
      {one && (
        <div className="doc-rel-where">
          <span className="mono">
            {one.path}:{one.line}
          </span>
          {one.heading?.length > 0 && <span className="hint">{one.heading.join(" › ")}</span>}
          {one.inferred && <span className="hint">這句是 AI 的推測，確認之後才會進主文檔。</span>}
          {one.unsynced && <span className="hint">這行改過，還沒有同步。</span>}
        </div>
      )}

      {one && (
        <>
          <h4>意圖（{one.intents?.length ?? 0}）</h4>
          {!one.intents?.length && <div className="hint">這行還沒有記下意圖。</div>}
          {one.intents?.map((i) => (
            <IntentRow key={i.ref} client={client} intent={i} version={props.version} onDecided={decided} onError={setNote} />
          ))}
        </>
      )}

      <h4>hashid（{ids.length}）</h4>
      {ids.length === 0 && <div className="hint">還沒有 hashid：這是設計，還沒有施工。</div>}
      {ids.map((id) => {
        const c = commitOf(id);
        return (
          <div key={id} className="doc-rel-commit">
            <HashChip id={id} />
            {!c && <span className="error-text">找不到這個 commit</span>}
            {c && <span className="doc-rel-intent">{c.intent}</span>}
            {c?.undone && <span className="chip muted">已撤回</span>}
            {c?.result === "baseline" && <span className="chip muted">基準</span>}
            {c?.acceptance === "candidate" && !c.undone && (
              <span className="doc-rel-actions">
                <span className="chip warn">候選</span>
                <button className="vsc-button small" disabled={busy} onClick={() => decideWork(id, "accepted")}>
                  接受
                </button>
                <button className="vsc-button small secondary" disabled={busy} title="只記下拒絕，不會動程式碼；要還原請用回滾" onClick={() => decideWork(id, "rejected")}>
                  拒絕
                </button>
              </span>
            )}
          </div>
        );
      })}

      <h4>檔案（{set?.files?.length ?? 0}）</h4>
      {set?.baseline && <div className="hint">對到基準 hashid：它代表整個專案原有的程式，不一一列出。</div>}
      {!set?.baseline && !set?.files?.length && <div className="hint">還沒有對到檔案。</div>}
      <ul className="doc-rel-files">
        {(set?.files ?? []).map((f) => (
          <li key={f}>
            <button className="be-link mono" title={[f, whyWords(set?.fileWhy?.[f])].filter(Boolean).join("　")} onClick={() => props.onOpenFile(f)}>
              {f}
            </button>
          </li>
        ))}
      </ul>

      <h4>積木（{blocks.length}）</h4>
      <div className="doc-rel-blocks">
        {blocks.map((b) => (
          <button
            key={b.id}
            className="chip block"
            title={KIND_TEXT[b.kind] ?? b.kind}
            onClick={() => props.onOpenBlock(b.id)}
            onMouseEnter={() => props.onHighlight([b.id])}
            onMouseLeave={() => props.onHighlight([])}
          >
            {b.name}
          </button>
        ))}
      </div>

      {others.length > 0 && (
        <>
          <h4>同一組的其他文句（{others.length}）</h4>
          <ul className="doc-rel-others">
            {others.map((s) => (
              <li key={sentenceKey(s)}>
                <button className="be-link" onClick={() => props.onPick(s)}>
                  {s.text}
                </button>
                {s.why && <span className="hint">　{whyWords(s.why)}</span>}
              </li>
            ))}
          </ul>
        </>
      )}

      <h4>交給施工</h4>
      <div className="hint">施工者只會拿到上面這一組文句、hashid 和檔案，不是整個專案。</div>
      <textarea className="vsc-input doc-rel-words" rows={3} value={words} placeholder="要做什麼（可以留白：照文句做）" onChange={(e) => setWords(e.target.value)} disabled={busy} />
      <BuildChoice onChoose={send} />
      {note && <div className="error-text">{note}</div>}
    </div>
  );
}
