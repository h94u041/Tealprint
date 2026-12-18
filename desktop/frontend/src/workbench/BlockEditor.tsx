import { useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import type { CoreClient, NodeDetail, Skeleton, TigSentence } from "../api/client";
import { detailKey } from "../api/client";
import ParametersPanel from "../ParametersPanel";
import RollbackBlock from "./RollbackBlock";
import BlockBadge from "./BlockBadge";
import { DocChip, HashChip, IntentChip } from "./Chips";
import { BlockCommits } from "./Commit";
import BuildChoice from "./BuildChoice";
import ClaudeTalk from "./ClaudeTalk";
import Reminders from "../Reminders";
import { IconChat, IconChevron, IconSparkle, IconVerify, StatusDot } from "./Icons";
import { countForBlock } from "./verifyview";
import { composing } from "./ime";
import { sentenceKey } from "./docpieces";
import { KIND_TEXT } from "./kinds";
import type { TigFilter } from "./place";
import { FILTER_TEXT, inFilter } from "./standing";
import { useTigView } from "./tigview";
import { errorWords } from "./errors";

// One block opened in the editor. A block is what tig says belongs together
// (spec 32): its sentences, its hashids and its files, each leading to where it
// lives. Nothing here is kept apart from tig; the page only reads it.

export default function BlockEditor(props: {
  id: string;
  client: CoreClient;
  skeleton: Skeleton | null;
  onRequest: (text: string, scope?: string[]) => void;
  onOpenWork: () => void;
  onHighlight: (blocks: string[]) => void;
  onSelectBlock: (id: string) => void;
  /** 施工: now (the click is the approval) or into the queue. */
  onBuild: (id: string, now: boolean) => void;
  onOpenSentence: (s: TigSentence) => void;
  onOpenFile: (path: string) => void;
  onOpenChat: () => void;
  /** The verification page, only what is about this block. */
  onOpenVerify: () => void;
  /** Review a reminder: the memory panel. */
  onOpenMemory: () => void;
  /** In Focus now (spec 5.4), and putting it in or out yourself. */
  inFocus: boolean;
  onFocus: (kind: "pin" | "remove") => void;
  /** Go into the block in the graph. */
  onLook: () => void;
  onOpenCommit: (ref: string) => void;
  /** Came here from a square: shows those sentences (n changes on every jump). */
  filter?: { filter: TigFilter; n: number } | null;
}) {
  const { id, client, skeleton } = props;
  const view = useTigView();
  const [filter, setFilter] = useState<TigFilter>(props.filter?.filter ?? "all");
  useEffect(() => {
    if (props.filter) setFilter(props.filter.filter);
  }, [props.filter?.n]); // eslint-disable-line react-hooks/exhaustive-deps
  const related = useMemo(() => new Map((view.rel?.sentences ?? []).map((s) => [sentenceKey(s), s])), [view.rel]);
  const [detail, setDetail] = useState<NodeDetail | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const self = skeleton?.nodes.find((n) => n.id === id);
  const rev = skeleton?.seq;
  const key = detailKey(skeleton, id);

  useEffect(() => {
    const abort = new AbortController();
    setErr(null);
    client
      .cachedNode(id, key, abort.signal)
      .then(setDetail)
      .catch((e) => !abort.signal.aborted && setErr(errorWords(e)));
    return () => abort.abort();
  }, [id, key, client]);

  // How many things can be looked at for this block, shown on its link to them.
  const [verifications, setVerifications] = useState(0);
  useEffect(() => {
    const abort = new AbortController();
    client.verifications(abort.signal).then(
      (stages) => setVerifications(countForBlock(stages, id)),
      () => {},
    );
    return () => abort.abort();
  }, [id, rev, client]);

  if (err) return <div className="editor-message error-text">{err}</div>;
  if (!detail || detail.node.id !== id) return <div className="editor-message">載入積木…</div>;
  const a = detail.node.attrs;
  const name = String(a.name ?? id);
  const kind = String(a.kind ?? "");
  const top = !self?.parent;
  const sentences = (a.sentences ?? []) as TigSentence[];
  const files = (a.files ?? []) as string[];
  const shared = (a.shared ?? []) as { block: string; files: string[] }[];
  const nameOf = (b: string) => skeleton?.nodes.find((n) => n.id === b)?.name ?? b;
  const dashed = self?.status === "planned";
  const standing = view.standings.get(id);
  const stateOf = (s: TigSentence) => view.states.get(sentenceKey(s));
  const filters = (["all", "pending", "candidate", "trouble", "disputed", "open"] as TigFilter[]).filter((f) => f === "all" || sentences.some((s) => inFilter(stateOf(s), f)));
  const shownSentences = sentences.filter((s) => inFilter(stateOf(s), filter));
  const docsHere = [...new Set(sentences.map((s) => s.path))];

  return (
    <div className="block-editor">
      <div className="be-main">
        <div className="be-head">
          <div className="be-title">
            <StatusDot status={self?.status} />
            <h1>{name}</h1>
            <span className={`be-badge ${self?.status ?? ""}`}>{KIND_TEXT[kind] ?? kind}</span>
            <span className="be-head-actions">
              {top && (
                <>
                  <button
                    className={`vsc-button secondary ${props.inFocus ? "in-focus" : ""}`}
                    onClick={() => props.onFocus(props.inFocus ? "remove" : "pin")}
                    title={props.inFocus ? "現在在 Focus（你最近關注的）：碰到它的提案提高一級確認。按一下移出" : "放進 Focus：碰到它的提案提高一級確認"}
                  >
                    {props.inFocus ? "移出 Focus" : "加入 Focus"}
                  </button>
                  <button className="vsc-button secondary" onClick={props.onOpenChat} title="和 AI 討論這個積木：它只拿到這塊的文句、hashid 和檔案">
                    <IconChat size={14} /> 積木對話
                  </button>
                </>
              )}
              <button className="vsc-button secondary" onClick={props.onOpenVerify} title="到驗證頁看這個積木的實作成果；還沒有的話可以直接提出">
                <IconVerify size={14} /> 驗證{verifications > 0 ? ` ${verifications}` : ""}
              </button>
              {top && (
                <button className="vsc-button secondary" onClick={props.onLook} title="在積木圖裡進到這個積木">
                  打開
                </button>
              )}
            </span>
          </div>
          <div className="be-facts">
            <div>
              <span className="fact-key">對照</span>
              {sentences.length} 句文句 · {(a.commits as string[] | undefined)?.length ?? 0} 個 hashid · {files.length} 個檔案
              <BlockBadge standing={standing} onLight={setFilter} />
            </div>
          </div>
        </div>

        {top && <Reminders client={client} blocks={[id]} version={rev} onReview={props.onOpenMemory} />}

        {top && dashed && (
          <div className="be-build">
            <div>
              <b>這些文句還沒有程式（虛線）。</b>
              <div className="hint">按「施工」選「現在施作」就是批准：TealPrint 先問清楚，回答完才開始做；施工者只拿到這塊的文句和相關檔案。</div>
            </div>
            <BuildChoice onChoose={(now) => props.onBuild(id, now)} />
          </div>
        )}

        {top && <WorkOnBlock name={name} onSend={(text) => props.onRequest(text, [id])} />}

        {sentences.length > 0 && (
          <Section title={`文句（${sentences.length}）`} open>
            {filters.length > 1 && (
              <div className="seg small be-filter">
                {filters.map((f) => (
                  <button key={f} className={filter === f ? "on" : ""} onClick={() => setFilter(f)}>
                    {FILTER_TEXT[f]} {f === "all" ? sentences.length : sentences.filter((s) => inFilter(stateOf(s), f)).length}
                  </button>
                ))}
              </div>
            )}
            {shownSentences.length === 0 && <div className="hint">這個積木沒有這類的文句了。</div>}
            <ul className="be-sentences">
              {shownSentences.map((s) => {
                const st = stateOf(s);
                const full = related.get(sentenceKey(s)) ?? s;
                return (
                  <li key={`${s.path}#${s.line}#${s.text}`}>
                    <button className="be-link" title={`${s.path}:${s.line}`} onClick={() => props.onOpenSentence(s)}>
                      {s.text}
                    </button>
                    {st?.disputed && <span className="tag state dispute">有爭議</span>}
                    {!!st?.stale.length && <span className="tag state fail" title={st.stale.join("\n")}>沒跟上</span>}
                    {st?.pending && <span className="tag state ask">等你確認</span>}
                    {!st?.matched && !st?.pending && !st?.stale.length && !st?.disputed && <span className="tag">還沒對照</span>}
                    {full.intents?.map((i) => <IntentChip key={i.ref} id={i.short} revision={i.revision} />)}
                    {st?.disputes.filter((d) => !full.intents?.some((i) => i.short === d)).map((d) => <IntentChip key={d} id={d} />)}
                    {s.ids?.map((h) => <HashChip key={h} id={h} candidate={st?.candidates.includes(h)} />)}
                  </li>
                );
              })}
            </ul>
          </Section>
        )}

        {docsHere.length > 0 && (
          <Section title={`涉及的文檔（${docsHere.length}）`} open>
            <div className="chip-row">
              {docsHere.map((p) => <DocChip key={p} path={p} />)}
            </div>
          </Section>
        )}

        {top && <BlockCommits client={client} blockId={id} revision={rev} onOpen={props.onOpenCommit} />}

        {files.length > 0 && (
          <Section title={`檔案（${files.length}）`} open={files.length <= 40}>
            <ul className="be-files">
              {files.map((f) => (
                <li key={f}>
                  <button className="be-link mono" title={f} onClick={() => props.onOpenFile(f)}>
                    {f}
                  </button>
                </li>
              ))}
            </ul>
          </Section>
        )}

        {shared.length > 0 && (
          <Section title={`共用檔案的積木（${shared.length}）`} open>
            <ul className="be-files">
              {shared.map((s) => (
                <li key={s.block} onMouseEnter={() => props.onHighlight([s.block])} onMouseLeave={() => props.onHighlight([])}>
                  <button className="be-link" onClick={() => props.onSelectBlock(s.block)}>
                    {nameOf(s.block)}
                  </button>
                  <span className="hint"> {s.files.length} 個檔案：{s.files.slice(0, 3).join("、")}{s.files.length > 3 ? "…" : ""}</span>
                </li>
              ))}
            </ul>
          </Section>
        )}

        {top && !dashed && <ParametersPanel client={client} blockId={id} name={name} paths={files} revision={rev} onHighlight={props.onHighlight} onRequest={props.onRequest} />}
      </div>

      {top && (
        <BottomPanel
          tabs={[
            {
              key: "talk",
              label: "Claude Code 對話",
              title: "Claude Code 對話（這個積木）",
              body: <ClaudeTalk client={client} object={id} version={rev} />,
            },
            !dashed && {
              key: "rollback",
              label: "回滾",
              title: "回滾這個積木",
              body: <RollbackBlock client={client} blockId={id} version={rev} onRequest={props.onOpenWork} />,
            },
          ]}
        />
      )}
    </div>
  );
}

function Section(props: { title: string; open?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(props.open ?? false);
  return (
    <section className="be-section">
      <button className="be-section-head" onClick={() => setOpen((v) => !v)}>
        <IconChevron open={open} size={14} /> {props.title}
      </button>
      {open && <div className="be-section-body">{props.children}</div>}
    </section>
  );
}

// The panel along the bottom: only its tabs at first; a tab opens it to half
// the editor, the top edge drags, and the corner button folds it back. Its
// height stays the same from block to block.
let panelShare = 0.5;

type PanelTab = { key: string; label: string; title: string; body: ReactNode };

function BottomPanel(props: { tabs: (PanelTab | false)[] }) {
  const tabs = props.tabs.filter((t): t is PanelTab => !!t);
  const [active, setActive] = useState<string | null>(null);
  const [share, setShare] = useState(panelShare);
  const self = useRef<HTMLDivElement>(null);
  const current = tabs.find((t) => t.key === active);

  const drag = (down: ReactPointerEvent) => {
    const host = self.current?.parentElement;
    if (!host) return;
    down.preventDefault();
    const box = host.getBoundingClientRect();
    const move = (e: PointerEvent) => {
      const next = Math.min(0.85, Math.max(0.15, (box.bottom - e.clientY) / box.height));
      panelShare = next;
      setShare(next);
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      document.body.classList.remove("dragging-row");
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    document.body.classList.add("dragging-row");
  };

  return (
    <div ref={self} className={`be-panel ${current ? "open" : ""}`} style={current ? { height: `${share * 100}%` } : undefined}>
      {current && <div className="be-panel-sash" onPointerDown={drag} title="拖動調整高度" />}
      <div className="be-panel-bar">
        {tabs.map((t) => (
          <button key={t.key} className={`be-panel-tab ${t.key === active ? "active" : ""} ${t.key === "danger" ? "danger" : ""}`} title={t.title} onClick={() => setActive(t.key)}>
            {t.label}
          </button>
        ))}
        {current && (
          <button className="be-panel-close" onClick={() => setActive(null)} title="收回">
            <IconChevron open size={14} />
          </button>
        )}
      </div>
      {current && (
        <div className="be-panel-body">
          <div key={current.key}>{current.body}</div>
        </div>
      )}
    </div>
  );
}

// Create: ask the AI to work on this one block. It starts from the block's set;
// anything beyond it is recorded and joins the set.
function WorkOnBlock({ name, onSend }: { name: string; onSend: (text: string) => void }) {
  const [text, setText] = useState("");
  return (
    <div className="be-work">
      <IconSparkle size={16} className="be-work-icon" />
      <textarea
        rows={1}
        value={text}
        placeholder={`要對「${name}」做什麼？施工者只拿到這塊對照到的文句、hashid 和檔案；超出的會記下來併入集合（Ctrl+Enter 送出）`}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && e.ctrlKey && text.trim() && !composing(e)) {
            onSend(text.trim());
            setText("");
          }
        }}
      />
      <button
        className="vsc-button"
        disabled={!text.trim()}
        onClick={() => {
          onSend(text.trim());
          setText("");
        }}
      >
        讓 AI 施作
      </button>
    </div>
  );
}
