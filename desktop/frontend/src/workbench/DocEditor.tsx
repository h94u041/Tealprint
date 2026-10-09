import { useEffect, useState } from "react";
import type { CoreClient, DocVersion, DocView, Skeleton } from "../api/client";
import Markdown from "../Markdown";

// A working document (spec 7) opened in the editor: read it, edit it (the
// edit is your version, and TealPrint asks whether to build from it), and
// look at every earlier version.

const ACTOR: Record<string, string> = { user: "你", "tealprint-ai": "TealPrint", "tealprint-agent": "施工者" };

export default function DocEditor(props: {
  id: string;
  client: CoreClient;
  skeleton: Skeleton | null;
  version: number; // changes when something happened: reload
  onSelectBlock: (id: string) => void;
  onHighlight: (ids: string[]) => void;
}) {
  const { id, client } = props;
  const [doc, setDoc] = useState<DocView | null>(null);
  const [versions, setVersions] = useState<DocVersion[]>([]);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [old, setOld] = useState<{ version: number; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    Promise.all([client.docs(), client.docVersions(id)])
      .then(([d, v]) => {
        if (!alive) return;
        setDoc(d.documents.find((x) => x.id === id) ?? null);
        setVersions(v);
      })
      .catch((e) => setNote(String(e)));
    return () => {
      alive = false;
    };
  }, [id, client, props.version]);

  if (!doc) return <div className="editor-message">{note ?? "載入工作文檔…"}</div>;
  const names = new Map(props.skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []);

  const save = async () => {
    setBusy(true);
    try {
      const r = await client.saveDoc(id, draft);
      setEditing(false);
      setNote(`存成第 ${r.version} 版。TealPrint 會問你要不要依照修改提出施工（在「施工」）。`);
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  };
  const show = async (v: DocVersion) => {
    if (old?.version === v.version) return setOld(null);
    setOld({ version: v.version, text: await client.objectText(v.object) });
  };

  return (
    <div className="doc-editor">
      <div className="be-head">
        <div className="be-title">
          <h1>{doc.name}</h1>
          <span className="be-badge">{doc.kind === "project" ? "專案總文檔" : doc.kind === "block" ? "積木文檔" : "需求工作文檔"}</span>
          {doc.version > 0 && <span className="be-badge">第 {doc.version} 版</span>}
        </div>
        <div className="be-facts">
          <div>
            <span className="fact-key">檔案</span>
            <span className="mono">{doc.path}</span>
          </div>
          {doc.blocks.length > 0 && (
            <div>
              <span className="fact-key">寫到的積木</span>
              {doc.blocks.map((b) => (
                <button key={b} className="chip block" onClick={() => props.onSelectBlock(b)} onMouseEnter={() => props.onHighlight([b])} onMouseLeave={() => props.onHighlight([])}>
                  {names.get(b) ?? b}
                </button>
              ))}
            </div>
          )}
        </div>
        <div className="doc-actions">
          {!editing ? (
            <button
              className="vsc-button secondary small"
              onClick={() => {
                setDraft(doc.content);
                setEditing(true);
                setNote(null);
              }}
            >
              修改
            </button>
          ) : (
            <>
              <button className="vsc-button small" disabled={busy || draft === doc.content} onClick={save}>
                存成新版本
              </button>
              <button className="vsc-button secondary small" onClick={() => setEditing(false)}>
                取消
              </button>
            </>
          )}
          <span className="hint">你也可以直接改檔案；TealPrint 會認出來，記成你的版本。</span>
        </div>
        {note && <div className="notice-box">{note}</div>}
      </div>

      {editing ? (
        <textarea className="doc-draft" value={draft} onChange={(e) => setDraft(e.target.value)} spellCheck={false} />
      ) : (
        <div className="doc-body md">
          <Markdown text={doc.content || "（還沒有內容）"} />
        </div>
      )}

      <section className="be-section doc-versions">
        <div className="be-section-head">版本（{versions.length}）</div>
        <ul>
          {[...versions].reverse().map((v) => (
            <li key={v.seq}>
              <button className="be-link" onClick={() => show(v)}>
                第 {v.version} 版
              </button>
              <span className="hint">
                {ACTOR[v.actor] ?? v.actor} · {v.reason} · {new Date(v.at).toLocaleString("zh-TW", { hour12: false })}
              </span>
              {old?.version === v.version && <pre className="doc-old">{old.text}</pre>}
            </li>
          ))}
        </ul>
      </section>
    </div>
  );
}
