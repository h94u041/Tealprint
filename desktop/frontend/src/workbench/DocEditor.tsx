import { useEffect, useState } from "react";
import type { CoreClient, DocVersion, DocView } from "../api/client";
import DocRelations from "./DocRelations";

// A working document (spec 7) opened in the editor: read it beside what tig binds
// it to (spec 32), edit it (the edit is your version, and TealPrint asks whether
// to build from it), and look at every earlier version.

const ACTOR: Record<string, string> = { user: "你", "tealprint-ai": "TealPrint", "tealprint-agent": "施工者" };

export default function DocEditor(props: {
  id: string;
  client: CoreClient;
  version: number; // changes when something happened: reload
  onSelectBlock: (id: string) => void;
  onOpenFile: (path: string) => void;
  onHighlight: (ids: string[]) => void;
  /** A construction was asked for from here. */
  onRequested: () => void;
  /** A quote to jump to (n changes on every jump). */
  focus?: { quote: string; n: number } | null;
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
        const found = d.documents.find((x) => x.id === id) ?? null;
        setDoc(found);
        setVersions(v ?? []);
        if (!found) setNote("這份文檔還不存在（可能還沒寫，或已經搬走）。到「專案」開始問答就會產生。");
      })
      .catch((e) => setNote(String(e)));
    return () => {
      alive = false;
    };
  }, [id, client, props.version]);

  if (!doc) return <div className="editor-message">{note ?? "載入工作文檔…"}</div>;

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
          <span className="be-badge">{doc.kind === "project" ? "專案總文檔" : doc.kind === "inferred" ? "推測文檔" : doc.kind === "block" ? "積木文檔" : "需求工作文檔"}</span>
          {doc.version > 0 && <span className="be-badge">第 {doc.version} 版</span>}
        </div>
        <div className="be-facts">
          <div>
            <span className="fact-key">檔案</span>
            <span className="mono">{doc.path}</span>
          </div>
        </div>
        <div className="doc-actions">
          {!editing && (
            <>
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
            </>
          )}
          {editing && (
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
        <DocRelations
          client={client}
          path={doc.path}
          content={doc.content}
          version={props.version}
          focus={props.focus}
          onOpenBlock={props.onSelectBlock}
          onOpenFile={props.onOpenFile}
          onHighlight={props.onHighlight}
          onRequested={props.onRequested}
        />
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
