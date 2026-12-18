import { useEffect, useMemo, useRef, useState } from "react";
import type { CoreClient, TigCommitLink, TigIntentRelation, TigIntentView, TigRelations, TigSentence, TigSentenceIntent, TigSentenceLink, TigSet } from "../api/client";
import Markdown, { inline, MdLinkBase } from "../Markdown";
import BuildChoice from "./BuildChoice";
import { HashChip, IntentChip } from "./Chips";
import { DocLinks, useDocGraph } from "./DocGraph";
import { inferred } from "./docmap";
import { IconChevron } from "./Icons";
import { intentWords, isMatched, linkWords, pendingLinks, pieces, reasonWords, segments, sentenceKey, unfolded, whyWords } from "./docpieces";
import { KIND_TEXT } from "./kinds";
import { headingSlug } from "./place";
import SquareLights from "./SquareLights";
import { sentenceLights } from "./standing";
import { useGo, useLit, useTigView } from "./tigview";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// The document viewer (spec 32): the document on the left, each sentence as tig
// reads it; click one and the right shows what it is bound to — its hashids, what
// they changed, the files and the blocks. Ctrl+click picks several; what they lead
// to is the set a construction would be handed. A line can mean several things:
// each intent covers its own range of it, and you decide on each. A line only
// counts as matched when it is in the design, you agreed some code goes with it,
// and that code is accepted. 逆向標記 only proposes: you decide here, one by one.

type Show = "all" | "open" | "bound" | "pending" | "trouble" | "disputed";

export default function DocRelations(props: {
  client: CoreClient;
  path: string;
  /** The document as you have it, for one tig does not read. */
  content: string;
  /** The file as it is now: what tig's line numbers count. */
  text?: string;
  version: number;
  /** A sentence to pick (n changes on every jump); a line says which, when words repeat. */
  focus?: { quote: string; line?: number; n: number } | null;
  onOpenBlock: (id: string) => void;
  onOpenFile: (path: string) => void;
  onHighlight: (ids: string[]) => void;
  onRequested: () => void;
}) {
  const { client, path } = props;
  const view = useTigView();
  const lit = useLit();
  const { rel, error, states } = view;
  const [picked, setPicked] = useState<string[]>([]);
  const [closed, setClosed] = useState<Set<number>>(new Set());
  const [show, setShow] = useState<Show>("all");
  const [tick, setTick] = useState(0); // a decision made here: read again
  const host = useRef<HTMLDivElement>(null);

  const sentences = useMemo(() => (rel?.sentences ?? []).filter((s) => s.path === path), [rel, path]);
  const byKey = useMemo(() => new Map(sentences.map((s) => [sentenceKey(s), s])), [sentences]);
  const text = props.text ?? props.content;
  const all = useMemo(() => pieces(text, sentences), [text, sentences]);
  const shown = useMemo(() => unfolded(all, closed), [all, closed]);
  const accepted = useMemo(() => new Set((rel?.commits ?? []).filter((c) => c.acceptance === "accepted").map((c) => c.short)), [rel]);
  const bound = sentences.filter(isMatched).length;
  const stateOf = (s: TigSentence) => states.get(sentenceKey(s));
  const pending = sentences.filter((s) => stateOf(s)?.pending).length;
  const trouble = sentences.filter((s) => stateOf(s)?.stale.length).length;
  const disputed = sentences.filter((s) => stateOf(s)?.disputed).length;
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
    const onLine = focus.line ? sentences.filter((s) => s.line === focus.line) : [];
    const hit = (focus.quote ? onLine.find((s) => s.text === focus.quote) : onLine[0]) ?? (focus.quote ? (sentences.find((s) => s.text === focus.quote) ?? sentences.find((s) => s.text.includes(focus.quote))) : undefined);
    if (!hit) {
      // Not a sentence: a heading a link named, or a line tig reports that holds no sentence.
      const want = headingSlug(focus.quote);
      const line = focus.line ?? all.find((p) => p.kind === "heading" && headingSlug(p.text) === want)?.line;
      if (!line) return;
      setClosed(new Set());
      window.setTimeout(() => {
        const row = host.current?.querySelector(`[data-line="${line}"]`);
        row?.scrollIntoView({ block: "center" });
        row?.classList.add("flash");
        window.setTimeout(() => row?.classList.remove("flash"), 2500);
      }, 30);
      return;
    }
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
  const dim = (s: TigSentence) => (show === "open" && isMatched(s)) || (show === "bound" && !isMatched(s)) || (show === "pending" && !stateOf(s)?.pending) || (show === "trouble" && !stateOf(s)?.stale.length) || (show === "disputed" && !stateOf(s)?.disputed);

  return (
    <MdLinkBase.Provider value={path}>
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
            {pending > 0 && (
              <button className={show === "pending" ? "on" : ""} onClick={() => setShow("pending")}>
                等你確認 {pending}
              </button>
            )}
            {trouble > 0 && (
              <button className={show === "trouble" ? "on" : ""} onClick={() => setShow("trouble")}>
                沒跟上 {trouble}
              </button>
            )}
            {disputed > 0 && (
              <button className={show === "disputed" ? "on" : ""} onClick={() => setShow("disputed")}>
                有爭議 {disputed}
              </button>
            )}
          </div>
          <span className="hint">點一句看對照；Ctrl＋點可以選多句</span>
        </div>
        {error && <ErrorLine text={error} />}
        {!text.trim() && <div className="hint">（還沒有內容）</div>}
        <div className="md">
          {shown.map((p) => {
            if (p.kind === "raw") return <Markdown key={p.line} text={p.text} />;
            if (p.kind === "heading")
              return (
                <button key={p.line} data-line={p.line} className={`doc-rel-heading md-h md-h${p.level}`} onClick={() => toggle(p.line)} title={closed.has(p.line) ? "展開這一段" : "收起這一段"}>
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
                    className={`doc-sentence ${isMatched(s) ? "bound" : "open"} ${s.inferred ? "inferred" : ""} ${s.intents?.some((i) => i.review) ? "review" : ""} ${picked.includes(sentenceKey(s)) ? "picked" : ""} ${dim(s) ? "dim" : ""} ${s.blocks?.some((b) => lit.has(b)) ? "lit" : ""}`}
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
                      <HashChip key={id} id={id} candidate={!accepted.has(id)} />
                    ))}
                    {pendingLinks(s) > 0 && <span className="hash-chip candidate" title="程式或 AI 找到的對應，確認之後才算已對照">等你確認</span>}
                    <SquareLights list={sentenceLights(stateOf(s))} />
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
          path={path}
          rel={rel}
          chosen={chosen}
          total={sentences.length}
          bound={bound}
          onPick={(s) => pick(s, false)}
          onOpenBlock={props.onOpenBlock}
          onOpenFile={props.onOpenFile}
          onHighlight={props.onHighlight}
          onRequested={props.onRequested}
          onDecided={() => {
            setTick((n) => n + 1);
            view.refresh();
          }}
          version={props.version + tick}
        />
      </aside>
    </div>
    </div>
    </MdLinkBase.Provider>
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

/** Code someone says goes with an intent, why they say so, and your decision on it. */
function LinkRow(props: { client: CoreClient; intent: string; link: TigSentenceLink; onOpenFile: (path: string) => void; onDecided: (note: string) => void; onError: (e: string) => void }) {
  const { link: l } = props;
  const [busy, setBusy] = useState(false);
  const decide = async (state: "confirmed" | "rejected", note: string) => {
    setBusy(true);
    try {
      await props.client.tigDecideLink(props.intent, l.commit, state);
      props.onDecided(note);
    } catch (e) {
      props.onError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="doc-rel-link">
      <div className="hint">{linkWords(l)}</div>
      {l.files && l.files.length > 0 && (
        <ul className="doc-rel-files">
          {l.files.map((f) => (
            <li key={f}>
              <button className="be-link mono" onClick={() => props.onOpenFile(f)}>
                {f}
              </button>
            </li>
          ))}
        </ul>
      )}
      {l.reason && <div className="hint">依據：{reasonWords(l.reason)}</div>}
      {l.state === "proposed" && (
        <div className="doc-rel-actions">
          <button className="vsc-button small" disabled={busy} title="這段程式和這句對得上。文句還沒確認的話也會一起確認" onClick={() => decide("confirmed", "已確認這個對應。")}>
            程式對得上
          </button>
          <button className="vsc-button small secondary" disabled={busy} title="這段程式和這句無關，之後不會再提議" onClick={() => decide("rejected", "已否決這個對應，不會再提議。")}>
            程式對不上
          </button>
        </div>
      )}
    </div>
  );
}

/** One intent of a line, and your decision on it. */
function IntentRow(props: { client: CoreClient; intent: TigSentenceIntent; version: number; onOpenFile: (path: string) => void; onDecided: (note: string) => void; onError: (e: string) => void }) {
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
      props.onError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  const open = i.state === "proposed";
  return (
    <div className="doc-rel-intent-row">
      <div className="doc-rel-commit">
        <IntentChip id={i.short} revision={i.revision} />
        <span className={`doc-rel-intent-state ${i.review ? "review" : ""}`}>{intentWords(i)}</span>
        {i.disputed && <span className="tag state dispute">有爭議</span>}
      </div>
      <div className="doc-rel-intent">{i.text}</div>
      {before && <div className="hint">上一版：{before.text}</div>}
      {i.disputed && <div className="hint">對這句有互相衝突的決定，打開意圖看誰決定了什麼。</div>}
      {i.relations?.map((r) => <RelationLine key={`${r.kind}:${r.with}:${r.incoming ? 1 : 0}`} relation={r} />)}
      {i.links?.map((l) => (
        <LinkRow key={l.commit} client={client} intent={i.short} link={l} onOpenFile={props.onOpenFile} onDecided={props.onDecided} onError={props.onError} />
      ))}
      <div className="doc-rel-actions">
        {(open || i.review) && (
          <button className="vsc-button small" disabled={busy} onClick={() => decide("confirm", "已確認這句。")} title="這句的意思沒錯；和程式對不對得上是另一回事">
            這句沒錯
          </button>
        )}
        {open && (
          <button className="vsc-button small secondary" disabled={busy} onClick={() => decide("reject", "已否決這句。")} title="這句不是原本的意思">
            這句不對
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

const RELATION: Record<string, string> = { depends_on: "依賴", part_of: "屬於", parallel: "獨立於" };

/** What is said about this intent and another. */
function RelationLine({ relation: r }: { relation: TigIntentRelation }) {
  const word = RELATION[r.kind] ?? r.kind;
  return (
    <div className="doc-rel-relation">
      {r.incoming ? <><IntentChip id={r.with} /> {word} 這句</> : <>這句 {word} <IntentChip id={r.with} /></>}
      {r.state === "proposed" && <span className="tag state ask">提議</span>}
    </div>
  );
}

/** With nothing picked: how this document stands among the others. */
function DocAmong(props: { client: CoreClient; path: string; version: number; total: number; bound: number }) {
  const view = useTigView();
  const go = useGo();
  const { graph } = useDocGraph(props.client, props.version);
  const worked = useMemo(() => inferred(view.rel), [view.rel]);
  const blocks = useMemo(() => [...new Set((view.rel?.sentences ?? []).filter((s) => s.path === props.path).flatMap((s) => s.blocks ?? []))], [view.rel, props.path]);
  const titleOf = (p: string) => graph?.docs.find((d) => d.path === p)?.title ?? p;
  return (
    <div className="doc-rel-empty">
      <div className="doc-rel-title">關聯</div>
      <p className="hint">點左邊一句文句，這裡會列出它的 hashid、改動、檔案和積木。</p>
      <p className="hint">
        這份文檔 {props.total} 句：{props.bound} 句已對照，{props.total - props.bound} 句還沒對照。沒有 hashid 的文句在積木圖上是虛線。
      </p>
      <button className="vsc-button secondary small" onClick={() => go?.({ kind: "docgraph" })}>
        看文檔關係圖
      </button>
      {graph && <DocLinks path={props.path} graph={graph} worked={worked} titleOf={titleOf} blocks={blocks} />}
    </div>
  );
}

/** The right side: what the picked sentences are bound to. */
function RelationSide(props: {
  client: CoreClient;
  path: string;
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
  const view = useTigView();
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
      .catch((e) => alive && setNote(errorWords(e)));
    return () => {
      alive = false;
    };
  }, [client, key, props.version]); // eslint-disable-line react-hooks/exhaustive-deps

  if (chosen.length === 0) {
    return <DocAmong client={client} path={props.path} version={props.version} total={props.total} bound={props.bound} />;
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
      setNote(errorWords(e));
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
      setNote(errorWords(e));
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
          {!one.intents?.length && !view.states.get(sentenceKey(one))?.disputes.length && <div className="hint">這行還沒有記下意圖。</div>}
          {view.states
            .get(sentenceKey(one))
            ?.disputes.filter((d) => !one.intents?.some((i) => i.short === d))
            .map((d) => (
              <div key={d} className="doc-rel-intent-row">
                <div className="doc-rel-commit">
                  <IntentChip id={d} />
                  <span className="tag state dispute">有爭議</span>
                </div>
                <div className="hint">對這句有互相衝突的決定，打開意圖看誰決定了什麼，再定案。</div>
              </div>
            ))}
          {one.intents?.map((i) => (
            <IntentRow key={i.ref} client={client} intent={i} version={props.version} onOpenFile={props.onOpenFile} onDecided={decided} onError={setNote} />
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
            {c?.result === "described" && <span className="chip muted" title="沒有改程式，只記下這句在講哪些既有的檔案">描述既有程式</span>}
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
      {note && <ErrorLine text={note} />}
    </div>
  );
}
