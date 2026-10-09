import { useEffect, useState } from "react";
import type { BlockMark, CoreClient, RevertCheck } from "./api/client";

// What construction really did to a block (the iron rule: every change is
// marked), with your CRUD over each change, all on record:
//   read   – the label, the blocks it belongs to, the diff or output
//   update – your own label and note, or ask the AI to rework it
//   delete – take the change back (asks first when it affects more)
// Hovering a change lights up its blocks in the 3D view; a block chip opens it.

const OP: Record<BlockMark["mark"]["op"], { text: string; cls: string }> = {
  add: { text: "新增", cls: "add" },
  modify: { text: "修改", cls: "modify" },
  delete: { text: "刪除", cls: "delete" },
  command: { text: "指令", cls: "command" },
  install: { text: "安裝", cls: "install" },
  uninstall: { text: "卸載", cls: "uninstall" },
  baseline: { text: "接受現況", cls: "baseline" },
};

/** The human label of a change: the one given, or one made from it. */
export function markLabel(m: BlockMark["mark"]): string {
  if (m.label) return m.label;
  const what = m.path ?? m.command ?? "";
  return `${OP[m.op]?.text ?? m.op} ${what.split("/").pop()}`;
}

type Edit =
  | { kind: "none" }
  | { kind: "label"; label: string; note: string }
  | { kind: "revert"; check: RevertCheck }
  | { kind: "rework"; text: string };

export default function MarksList(props: {
  client: CoreClient;
  blockId: string;
  names: Map<string, string>;
  /** Blocks a change can also be marked with. */
  blocks: { id: string; name: string }[];
  revision?: number;
  /** Light up these blocks in the 3D view (empty: none). */
  onHighlight: (blocks: string[]) => void;
  onSelectBlock: (id: string) => void;
  /** A request for the AI, locked to blocks. */
  onRequest: (text: string, scope: string[]) => void;
}) {
  const { client, blockId, names } = props;
  const [marks, setMarks] = useState<BlockMark[] | null>(null);
  const [open, setOpen] = useState<number | null>(null);
  const [full, setFull] = useState<Record<number, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [also, setAlso] = useState("");
  const [edit, setEdit] = useState<Edit>({ kind: "none" });
  const [busy, setBusy] = useState(false);
  const [reload, setReload] = useState(0);
  const [showReverted, setShowReverted] = useState(false);

  useEffect(() => {
    client.marks(blockId).then(setMarks).catch((e) => setError(String(e)));
  }, [client, blockId, props.revision, reload]);

  useEffect(() => () => props.onHighlight([]), []);

  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      setEdit({ kind: "none" });
      setReload((r) => r + 1);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  if (!marks) return error ? <div className="hint">{error}</div> : <div className="loading">載入施工標記…</div>;
  const visible = marks.filter((m) => showReverted || !m.mark.reverted);
  const reverted = marks.length - marks.filter((m) => !m.mark.reverted).length;
  if (marks.length === 0) return <p className="hint">還沒有施工標記。施工者每個實際改動都會標記到積木，之後會出現在這裡。</p>;

  // Group by construction, newest first.
  const groups: { changeSet: string; goal: string; at: string; items: BlockMark[] }[] = [];
  for (const m of visible) {
    const last = groups[groups.length - 1];
    if (last && last.changeSet === (m.changeSet ?? "")) last.items.push(m);
    else groups.push({ changeSet: m.changeSet ?? "", goal: m.goal || (m.actor === "user" ? "你補標的" : ""), at: m.at, items: [m] });
  }

  const loadFull = async (m: BlockMark) => {
    if (!m.mark.detail || full[m.seq] !== undefined) return;
    try {
      const text = await client.objectText(m.mark.detail);
      setFull((f) => ({ ...f, [m.seq]: text }));
    } catch (e) {
      setFull((f) => ({ ...f, [m.seq]: String(e) }));
    }
  };

  // Taking a change back: when it affects more, the answer is a question first.
  const revert = async (m: BlockMark, confirm: boolean) => {
    setBusy(true);
    setError(null);
    try {
      const r = await client.revertMark(m.seq, confirm);
      if (r.needsConfirm) {
        setEdit({ kind: "revert", check: r.check });
        return;
      }
      setEdit({ kind: "none" });
      setReload((n) => n + 1);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="marks">
      {error && <div className="warn-box">{error}</div>}
      {reverted > 0 && (
        <button className="link" onClick={() => setShowReverted((v) => !v)}>
          {showReverted ? "隱藏" : "顯示"}已撤回的改動（{reverted}）
        </button>
      )}
      {groups.map((g) => (
        <div key={g.changeSet + g.items[0].seq} className="mark-group">
          <div className="mark-goal">
            {g.goal || "施工"} <span className="hint">{g.at}</span>
          </div>
          <ul>
            {g.items.map((m) => {
              const op = OP[m.mark.op] ?? { text: m.mark.op, cls: "" };
              const text = full[m.seq] ?? m.mark.preview ?? "";
              const isOpen = open === m.seq;
              return (
                <li key={m.seq} className={`${m.mark.reverted ? "reverted" : ""} ${isOpen ? "open" : ""}`} onMouseEnter={() => props.onHighlight(m.blocks)} onMouseLeave={() => props.onHighlight([])}>
                  <button
                    className="mark-row"
                    onClick={() => {
                      setOpen(isOpen ? null : m.seq);
                      setEdit({ kind: "none" });
                    }}
                  >
                    <span className={`op ${op.cls}`}>{op.text}</span>
                    <span className="mark-label">{markLabel(m.mark)}</span>
                    {m.mark.reverted && <span className="chip muted">已撤回</span>}
                    {(m.mark.outside ?? []).length > 0 && (
                      <span className="chip warn" title={`牽涉到這次範圍外的「${m.mark.outside!.join("」「")}」`}>
                        範圍外
                      </span>
                    )}
                  </button>
                  <div className="mark-sub">
                    <span className="mark-what">{m.mark.path ?? m.mark.command}</span>
                    {m.blocks.map((b) => (
                      <button key={b} className={`chip block ${b === blockId ? "self" : ""}`} onClick={() => props.onSelectBlock(b)} title="打開這個積木">
                        {names.get(b) ?? b}
                      </button>
                    ))}
                  </div>
                  {isOpen && (
                    <div className="mark-detail">
                      {m.mark.note && <div className="note">{m.mark.note}</div>}
                      {m.mark.command && m.mark.path && <div className="hint">由指令：{m.mark.command}</div>}
                      <pre>
                        {text.split("\n").map((line, i) => (
                          <span key={i} className={line.startsWith("+") && !line.startsWith("+++") ? "plus" : line.startsWith("-") && !line.startsWith("---") ? "minus" : ""}>
                            {line + "\n"}
                          </span>
                        ))}
                      </pre>
                      {m.mark.detail && full[m.seq] === undefined && (m.mark.preview ?? "").endsWith("…") && (
                        <button className="link" onClick={() => loadFull(m)}>
                          看完整內容
                        </button>
                      )}

                      {!m.mark.reverted && (
                        <div className="row crud">
                          <button disabled={busy} onClick={() => setEdit({ kind: "label", label: m.mark.label ?? "", note: m.mark.note ?? "" })}>
                            改標籤
                          </button>
                          <button disabled={busy} onClick={() => setEdit({ kind: "rework", text: "" })}>
                            請 AI 修改
                          </button>
                          {(m.changeSet || m.mark.parameter) && (
                            <button className="danger" disabled={busy} onClick={() => revert(m, false)}>
                              撤回這個改動
                            </button>
                          )}
                        </div>
                      )}

                      {edit.kind === "label" && (
                        <div className="form">
                          <input value={edit.label} placeholder={markLabel({ ...m.mark, label: "" })} onChange={(e) => setEdit({ ...edit, label: e.target.value })} />
                          <input value={edit.note} placeholder="說明（選填）" onChange={(e) => setEdit({ ...edit, note: e.target.value })} />
                          <div className="row">
                            <button disabled={busy} onClick={() => run(() => client.labelMark(m.seq, edit.label, edit.note))}>
                              儲存
                            </button>
                            <button onClick={() => setEdit({ kind: "none" })}>取消</button>
                          </div>
                        </div>
                      )}

                      {edit.kind === "rework" && (
                        <div className="form">
                          <textarea
                            rows={2}
                            value={edit.text}
                            placeholder={`要怎麼修改「${markLabel(m.mark)}」？AI 只會在「${m.blocks.map((b) => names.get(b) ?? b).join("、")}」裡施作`}
                            onChange={(e) => setEdit({ ...edit, text: e.target.value })}
                          />
                          <div className="row">
                            <button
                              disabled={!edit.text.trim()}
                              onClick={() => {
                                props.onRequest(`修改「${markLabel(m.mark)}」（${m.mark.path ?? m.mark.command}）：${edit.text.trim()}`, m.blocks);
                                setEdit({ kind: "none" });
                              }}
                            >
                              交給 AI（先提案）
                            </button>
                            <button onClick={() => setEdit({ kind: "none" })}>取消</button>
                          </div>
                        </div>
                      )}

                      {edit.kind === "revert" && (
                        <div className="question">
                          <div className="hint">需要你決定</div>
                          <div>撤回「{markLabel(m.mark)}」會把 {edit.check.path} 還原成那次施工前的樣子，也會影響：</div>
                          <ul className="shared-list">
                            {(edit.check.later ?? []).map((l) => (
                              <li key={l}>之後的改動「{l}」也會一起被還原</li>
                            ))}
                            {(edit.check.shared ?? []).length > 0 && <li>這個改動也屬於「{edit.check.shared!.join("」「")}」</li>}
                          </ul>
                          <div className="row">
                            <button className="danger" disabled={busy} onClick={() => revert(m, true)}>
                              仍然撤回
                            </button>
                            <button
                              onClick={() => {
                                props.onRequest(`撤回「${markLabel(m.mark)}」（${m.mark.path}），但保留其他功能需要的部分`, m.blocks);
                                setEdit({ kind: "none" });
                              }}
                            >
                              交給 AI 處理
                            </button>
                            <button onClick={() => setEdit({ kind: "none" })}>取消</button>
                          </div>
                        </div>
                      )}

                      <div className="row also">
                        <select value={also} onChange={(e) => setAlso(e.target.value)}>
                          <option value="">也屬於其他功能…</option>
                          {props.blocks
                            .filter((b) => !m.blocks.includes(b.id))
                            .map((b) => (
                              <option key={b.id} value={b.id}>
                                {b.name}
                              </option>
                            ))}
                        </select>
                        <button disabled={!also || busy} onClick={() => run(() => client.markAgain(m.seq, [also]).then(() => setAlso("")))}>
                          補標
                        </button>
                      </div>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </div>
  );
}
