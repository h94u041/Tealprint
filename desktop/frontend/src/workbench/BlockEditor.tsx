import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import type { CoreClient, NodeDetail, Skeleton, TigSentence } from "../api/client";
import { detailKey } from "../api/client";
import ParametersPanel from "../ParametersPanel";
import RollbackBlock from "./RollbackBlock";
import { BlockCommits } from "./Commit";
import BuildChoice from "./BuildChoice";
import ClaudeTalk from "./ClaudeTalk";
import Reminders from "../Reminders";
import { IconChat, IconChevron, IconSparkle, StatusDot } from "./Icons";
import { composing } from "./ime";
import { KIND_TEXT } from "./kinds";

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
  /** Review a reminder: the memory panel. */
  onOpenMemory: () => void;
  /** In Focus now (spec 5.4), and putting it in or out yourself. */
  inFocus: boolean;
  onFocus: (kind: "pin" | "remove") => void;
  /** Go into the block in the graph. */
  onLook: () => void;
  onOpenCommit: (ref: string) => void;
}) {
  const { id, client, skeleton } = props;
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
      .catch((e) => !abort.signal.aborted && setErr(String(e)));
    return () => abort.abort();
  }, [id, key, client]);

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

  return (
    <div className="block-editor">
      <div className="be-main">
        <div className="be-head">
          <div className="be-title">
            <StatusDot status={self?.status} />
            <h1>{name}</h1>
            <span className={`be-badge ${self?.status ?? ""}`}>{KIND_TEXT[kind] ?? kind}</span>
            {top && (
              <span className="be-head-actions">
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
                <button className="vsc-button secondary" onClick={props.onLook} title="在積木圖裡進到這個積木">
                  打開
                </button>
              </span>
            )}
          </div>
          <div className="be-facts">
            <div>
              <span className="fact-key">對照</span>
              {sentences.length} 句文句 · {(a.commits as string[] | undefined)?.length ?? 0} 個 hashid · {files.length} 個檔案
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
            <ul className="be-sentences">
              {sentences.map((s) => (
                <li key={`${s.path}#${s.line}#${s.text}`}>
                  <button className="be-link" title={`${s.path}:${s.line}`} onClick={() => props.onOpenSentence(s)}>
                    {s.text}
                  </button>
                  {s.ids?.map((h) => (
                    <span key={h} className="hash-chip">
                      {h}
                    </span>
                  ))}
                </li>
              ))}
            </ul>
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
