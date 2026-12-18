import { useEffect, useState } from "react";
import type { CoreClient, DocVersion, DocView } from "../api/client";
import DocRelations from "./DocRelations";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";
import { useLead } from "./Facts";
import { notify } from "./noticestore";
import { useAction } from "./useAction";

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
  /** A quote or a line to jump to (n changes on every jump). */
  focus?: { quote: string; line?: number; n: number } | null;
}) {
  const { id, client } = props;
  const [doc, setDoc] = useState<DocView | null>(null);
  const [versions, setVersions] = useState<DocVersion[]>([]);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [old, setOld] = useState<{ version: number; text: string } | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // U4: saving answers at once and the corner says which version it became.
  const action = useAction();
  const busy = action.isBusy("save");
  // U3: the hint is behind an ⓘ.
  const hint = useLead("你也可以直接改檔案；TealPrint 會認出來，記成你的版本。", "也可以直接改檔案");
  useEffect(() => {
    let alive = true;
    // One document with its texts (the list carries none).
    Promise.all([client.doc(id).catch(() => null), client.docVersions(id)])
      .then(([found, v]) => {
        if (!alive) return;
        setDoc(found);
        setVersions(v ?? []);
        if (!found) setNote("這份文檔還不存在（可能還沒寫，或已經搬走）。到「專案」開始問答就會產生。");
      })
      .catch((e) => setNote(errorWords(e)));
    return () => {
      alive = false;
    };
  }, [id, client, props.version]);

  if (!doc) return <div className="editor-message">{note ?? "載入工作文檔…"}</div>;

  const save = () => {
    setError(null);
    return action.run(
      "save",
      async () => {
        const r = await client.saveDoc(id, draft);
        setEditing(false);
        notify({ tone: "ok", text: `已存成第 ${r.version} 版。TealPrint 會在「施工」問你要不要照這次修改施工。` });
      },
      { onError: setError },
    );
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
          <span className="be-badge">{doc.kind === "project" ? "專案總文檔" : doc.kind === "inferred" ? "推測文檔" : doc.kind === "actions" ? "按鍵文檔" : doc.kind === "block" ? "積木文檔" : doc.kind === "detail" ? "明細文檔" : "需求工作文檔"}</span>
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
                  setDraft(doc.content ?? "");
                  setEditing(true);
                  setError(null);
                }}
              >
                修改
              </button>
            </>
          )}
          {editing && (
            <>
              <button className={`vsc-button small ${action.state("save").className}`} disabled={busy || draft === doc.content} aria-busy={busy} onClick={save}>
                {busy ? "存檔中…" : "存成新版本"}
              </button>
              <button className="vsc-button secondary small" disabled={busy} onClick={() => setEditing(false)}>
                取消
              </button>
            </>
          )}
          {hint.icons}
        </div>
        {hint.texts}
        {error && <ErrorLine text={error} />}
      </div>

      {editing ? (
        <textarea className="doc-draft" value={draft} onChange={(e) => setDraft(e.target.value)} spellCheck={false} />
      ) : (
        <DocRelations
          client={client}
          path={doc.path}
          content={doc.content ?? ""}
          text={doc.text}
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
