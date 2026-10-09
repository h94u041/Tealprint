import { useEffect, useRef, useState, type ReactNode } from "react";
import type { CoreClient, DriftFinding, NodeDetail, Skeleton, SkeletonNode } from "../api/client";
import ResolveBox from "../ResolveBox";
import MarksList from "../MarksList";
import RemoveBlock from "../RemoveBlock";
import ParametersPanel from "../ParametersPanel";
import BlockHistory from "../BlockHistory";
import RollbackBlock from "./RollbackBlock";
import DocCompare from "./DocCompare";
import { IconChat, IconChevron, IconSparkle, IconWarning, StatusDot } from "./Icons";

// One block opened in the editor, laid out like VS Code's settings editor:
// an overview, "let the AI work on this", then foldable sections. The detail
// is loaded when the tab opens (the third loading layer, spec 13.3).

const STATUS_TEXT: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在（虛線）" };
const ACTOR: Record<string, string> = { user: "你", "tealprint-agent": "施工者", "claude-code": "Claude Code", "tealprint-ai": "TealPrint AI", seed: "TealPrint 同步" };

export default function BlockEditor(props: {
  id: string;
  client: CoreClient;
  skeleton: Skeleton | null;
  issues: Map<string, DriftFinding[]>;
  onRequest: (text: string, scope?: string[]) => void;
  onOpenWork: () => void;
  onHighlight: (blocks: string[]) => void;
  onSelectBlock: (id: string) => void;
  /** 施工 on a block that does not exist yet (dashed): the click is the approval. */
  onBuild: (id: string) => void;
  onOpenDoc: (id: string) => void;
  onOpenChat: () => void;
}) {
  const { id, client, skeleton, issues } = props;
  const [detail, setDetail] = useState<NodeDetail | null>(null);
  const [handling, setHandling] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const names = useRef(new Map<string, string>());
  names.current = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.type]) ?? []);
  const self = skeleton?.nodes.find((n) => n.id === id);
  const rev = self?.revision;

  useEffect(() => {
    const abort = new AbortController();
    setErr(null);
    client
      .node(id, abort.signal)
      .then(setDetail)
      .catch((e) => !abort.signal.aborted && setErr(String(e)));
    return () => abort.abort();
  }, [id, rev, client]);

  if (err) return <div className="editor-message error-text">{err}</div>;
  if (!detail || detail.node.id !== id) return <div className="editor-message">載入積木…</div>;
  const a = detail.node.attrs;
  const name = String(a.name ?? id);
  const inner = skeleton?.nodes.filter((n) => n.parent === id) ?? [];
  const isBlock = detail.node.type === "Block";
  const resolve = (n: SkeletonNode) =>
    skeleton && (
      <ResolveBox client={client} skeleton={skeleton} node={n} findings={issues.get(n.id) ?? []} onRequest={props.onRequest} onDone={() => setHandling(null)} />
    );
  const pending = inner.filter((n) => issues.has(n.id)).length;
  const code = detail.outgoing.filter((e) => e.type === "binds" || e.type === "shares").map((e) => ({ path: names.current.get(e.to) ?? e.to, shared: e.type === "shares" }));
  const dependsOn = detail.outgoing.filter((e) => e.type === "depends_on");
  const supports = detail.incoming.filter((e) => e.type === "depends_on");

  return (
    <div className="block-editor">
      <div className="be-head">
        <div className="be-title">
          <StatusDot status={self?.status} provisional={detail.node.provisional} />
          <h1>{name}</h1>
          {self?.status && <span className={`be-badge ${self.status}`}>{STATUS_TEXT[self.status]}</span>}
          {detail.node.provisional && <span className="be-badge provisional">暫定</span>}
          {isBlock && !self?.origin && (
            <button className="vsc-button secondary be-chat" onClick={props.onOpenChat} title="和 AI 討論這個積木：會帶入它的施工標記">
              <IconChat size={14} /> 積木對話
            </button>
          )}
        </div>
        {a.description ? <p className="be-desc">{String(a.description)}</p> : null}
        <div className="be-facts">
          <div>
            <span className="fact-key">確認</span>
            {detail.node.provisional ? `暫定（${ACTOR[detail.node.actor] ?? detail.node.actor} 提出）` : "已確認"}
          </div>
          <div>
            <span className="fact-key">版本</span>rev {detail.node.revision}
          </div>
          <div>
            <span className="fact-key">程式碼</span>
            {code.length ? code.map((c) => c.path + (c.shared ? "（共用）" : "")).join("、") : inner.length ? "見內部功能" : "還沒有（還不存在）"}
          </div>
          {self?.docMismatch && (
            <div>
              <span className="fact-key">不符文檔</span>
              {self.docMismatch}
            </div>
          )}
          {self?.missing && self.missing.length > 0 && (
            <div>
              <span className="fact-key">還缺</span>
              {self.missing.join("、")}
            </div>
          )}
        </div>
      </div>

      {isBlock && self?.status === "planned" && (
        <div className="be-build">
          <div>
            <b>這個功能還不存在（虛線）。</b>
            <div className="hint">按「施工」就是批准：TealPrint 先規劃，如果建議已經過時或有問題，會先用問題問你，回答完就開始施工；牽涉其他功能、大幅修改或高風險時，仍然會等你批准。</div>
          </div>
          <button className="vsc-button" onClick={() => props.onBuild(id)}>
            施工
          </button>
        </div>
      )}

      {isBlock && !self?.origin && <WorkOnBlock name={name} onSend={(text) => props.onRequest(text, [id])} />}

      {(pending > 0 || issues.has(id)) && (
        <div className="be-alert">
          <IconWarning size={14} /> {issues.has(id) ? "這個積木有需要你處理的問題" : `有 ${pending} 項內部功能需要你處理，展開下面的 ⚠`}
        </div>
      )}
      {self && issues.has(id) && resolve(self)}

      {inner.length > 0 && (
        <Section title={`內部功能（${inner.length}）`} open>
          <ul className="be-features">
            {inner.map((n) => (
              <li key={n.id} className={n.status} onMouseEnter={() => props.onHighlight([n.id])} onMouseLeave={() => props.onHighlight([])}>
                <div className="be-feature-row">
                  <StatusDot status={n.status} provisional={n.provisional} />
                  <button className="be-link" onClick={() => props.onSelectBlock(n.id)}>
                    {n.name}
                  </button>
                  {issues.has(n.id) && (
                    <button className="be-warn" onClick={() => setHandling(handling === n.id ? null : n.id)} title="需要你處理">
                      <IconWarning size={12} /> 處理
                    </button>
                  )}
                  {n.status === "planned" && (
                    <button className="be-build-small" onClick={() => props.onBuild(n.id)} title="還不存在：施工（按了就是批准）">
                      施工
                    </button>
                  )}
                  <span className="be-state">{STATUS_TEXT[n.status ?? "planned"]}</span>
                </div>
                {n.missing && n.missing.length > 0 && <div className="be-missing">還缺：{n.missing.join("、")}</div>}
                {handling === n.id && resolve(n)}
              </li>
            ))}
          </ul>
        </Section>
      )}

      {(dependsOn.length > 0 || supports.length > 0) && (
        <Section title="依賴" open>
          <div className="be-deps">
            <div>
              <div className="fact-key">建立在</div>
              {dependsOn.length ? dependsOn.map((e) => <DepLink key={e.id} id={e.to} names={names.current} onOpen={props.onSelectBlock} onHighlight={props.onHighlight} />) : <span className="hint">—</span>}
            </div>
            <div>
              <div className="fact-key">支撐</div>
              {supports.length ? supports.map((e) => <DepLink key={e.id} id={e.from} names={names.current} onOpen={props.onSelectBlock} onHighlight={props.onHighlight} />) : <span className="hint">—</span>}
            </div>
          </div>
        </Section>
      )}

      {isBlock && !self?.origin && (
        <ParametersPanel client={client} blockId={id} name={name} paths={code.map((c) => c.path)} revision={rev} onHighlight={props.onHighlight} onRequest={props.onRequest} />
      )}

      <BlockHistory client={client} blockId={id} revision={rev} onHighlight={props.onHighlight} onSelectBlock={props.onSelectBlock} />

      {isBlock && !self?.origin && (
        <Section title="文檔" open={!!self?.docMismatch}>
          <DocCompare client={client} blockId={id} version={rev} mismatch={self?.docMismatch} onOpenDoc={props.onOpenDoc} />
        </Section>
      )}

      <Section title="施工標記（實際做了什麼）" open>
        <MarksList
          client={client}
          blockId={id}
          names={names.current}
          blocks={skeleton?.nodes.filter((n) => n.type === "Block" && !n.origin).map((n) => ({ id: n.id, name: n.name ?? n.id })) ?? []}
          revision={rev}
          onHighlight={props.onHighlight}
          onSelectBlock={props.onSelectBlock}
          onRequest={props.onRequest}
        />
      </Section>

      {isBlock && !self?.origin && (
        <Section title="回滾這個積木">
          <RollbackBlock client={client} blockId={id} version={rev} onRequest={props.onOpenWork} />
        </Section>
      )}

      {isBlock && (
        <Section title="危險區域">
          <RemoveBlock key={id} client={client} blockId={id} name={name} onRequest={props.onOpenWork} />
        </Section>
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

function DepLink(props: { id: string; names: Map<string, string>; onOpen: (id: string) => void; onHighlight: (ids: string[]) => void }) {
  return (
    <button className="be-link block" onClick={() => props.onOpen(props.id)} onMouseEnter={() => props.onHighlight([props.id])} onMouseLeave={() => props.onHighlight([])}>
      {props.names.get(props.id) ?? props.id}
    </button>
  );
}

// Create: ask the AI to work on this one block. The request is locked to it;
// anything the AI must touch elsewhere is flagged as reaching other features.
function WorkOnBlock({ name, onSend }: { name: string; onSend: (text: string) => void }) {
  const [text, setText] = useState("");
  return (
    <div className="be-work">
      <IconSparkle size={16} className="be-work-icon" />
      <textarea
        rows={1}
        value={text}
        placeholder={`要對「${name}」做什麼？AI 只會在這個功能裡施作，牽涉其他功能時會提示你（Ctrl+Enter 送出）`}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && e.ctrlKey && text.trim()) {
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
