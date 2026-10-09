import { useEffect, useState } from "react";
import type { CoreClient, DocCheck, DocSource } from "../api/client";

// 比對文檔 (E4/E8): a block's own document (.tealprint/blocks/, written by
// the agent, yours to edit) and the parts of other documents about it are
// compared with its code and the project document. What the AI finds is a
// provisional 不符文檔 mark: you can correct it.

const KIND: Record<string, string> = { block: "積木文檔", request: "需求工作文檔", "project-section": "專案工作文檔的段落" };

export default function DocCompare(props: { client: CoreClient; blockId: string; version?: number; mismatch?: string; onOpenDoc: (id: string) => void }) {
  const { client, blockId } = props;
  const [sources, setSources] = useState<DocSource[] | null>(null);
  const [check, setCheck] = useState<DocCheck | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<number | null>(null);

  useEffect(() => {
    const abort = new AbortController();
    client
      .blockDocs(blockId, abort.signal)
      .then((r) => {
        setSources(r.sources);
        setCheck(r.check ?? null);
      })
      .catch((e) => !abort.signal.aborted && setError(String(e)));
    return () => abort.abort();
  }, [blockId, props.version, client]);

  const compare = async () => {
    setBusy(true);
    setError(null);
    try {
      const c = await client.compareDoc(blockId);
      setCheck(c);
      setSources(c.sources);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const clear = () => client.setConformance(blockId, "").catch((e) => setError(String(e)));

  if (!sources) return <div className="hint">{error ?? "載入…"}</div>;
  const own = sources.find((s) => s.kind === "block");

  return (
    <div className="doc-compare">
      <ul className="doc-sources">
        {own ? (
          <li>
            <span className="doc-kind">{KIND.block}</span>
            <button className="be-link" onClick={() => own.document && props.onOpenDoc(own.document)}>
              {own.path}
            </button>
          </li>
        ) : (
          <li className="hint">這個積木還沒有自己的文檔：比對時 AI 會依照程式碼寫一份（你可以改）。</li>
        )}
        {sources
          .filter((s) => s.kind !== "block")
          .map((s, i) => (
            <li key={i}>
              <span className="doc-kind">{KIND[s.kind] ?? s.kind}</span>
              <button className="be-link" onClick={() => setOpen(open === i ? null : i)} title="看選取的內容">
                {s.name}
              </button>
              {s.document && (
                <button className="link" onClick={() => props.onOpenDoc(s.document!)}>
                  開啟
                </button>
              )}
              {open === i && <pre className="doc-excerpt">{s.excerpt}</pre>}
            </li>
          ))}
        {sources.every((s) => s.kind === "block") && <li className="hint">其他文檔沒有提到這個積木；只會和整份專案工作文檔對照。</li>}
      </ul>
      <div className="row">
        <button className="vsc-button" disabled={busy} onClick={compare}>
          {busy ? "比對中…" : "比對文檔"}
        </button>
        <span className="hint">和程式碼、專案工作文檔對照（呼叫一次模型）</span>
      </div>
      {error && <div className="error-text">{error}</div>}
      {check && (
        <div className={`doc-check ${check.conforms ? "ok" : "bad"}`}>
          <div>
            <b>{check.conforms ? "符合文檔" : "不符文檔"}</b>：{check.summary}
            <span className="hint">（{new Date(check.at).toLocaleString()}）</span>
          </div>
          {check.wrote && <div className="hint">這次比對寫了積木文檔；可以打開修改，修改會被認出來並問你要不要依照修改施工。</div>}
          {check.mismatches.length > 0 && (
            <ul>
              {check.mismatches.map((m, i) => (
                <li key={i}>
                  {m.text}
                  <span className="hint">（{m.source}）</span>
                </li>
              ))}
            </ul>
          )}
          {props.mismatch && (
            <div className="row">
              <span className="hint">「不符文檔」是 AI 的判斷（暫定）。</span>
              <button className="link" onClick={clear}>
                這不算不符，取消標記
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
