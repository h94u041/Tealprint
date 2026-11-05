import { useEffect, useState } from "react";
import type { CoreClient, DocView } from "../api/client";

// The 文檔 side bar: the documents, the main one first; it opens them in the
// document viewer.

export default function DocsPanel(props: { client: CoreClient; projectName: string; version: number; active: string | null; onOpen: (id: string) => void }) {
  const { client } = props;
  const [docs, setDocs] = useState<DocView[] | null>(null);
  const [counts, setCounts] = useState<Map<string, { all: number; open: number }>>(new Map());

  useEffect(() => {
    let alive = true;
    client
      .docs()
      .then((d) => alive && setDocs(d.documents))
      .catch(() => alive && setDocs([]));
    client
      .tigRelations()
      .then((r) => {
        if (!alive) return;
        const out = new Map<string, { all: number; open: number }>();
        for (const s of r.sentences) {
          const c = out.get(s.path) ?? { all: 0, open: 0 };
          c.all++;
          if (s.inferred || !s.ids?.length) c.open++;
          out.set(s.path, c);
        }
        setCounts(out);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, props.version]);

  const list = [...(docs ?? [])].sort((a, b) => Number(b.kind === "project") - Number(a.kind === "project") || a.name.localeCompare(b.name));
  return (
    <div className="view explorer">
      <div className="view-header">
        <span>文檔</span>
      </div>
      <div className="section-header root-row">
        <span>{props.projectName || "沒有開啟專案"}</span>
      </div>
      <div className="tree" role="tree">
        {!docs && <div className="view-empty">載入文檔…</div>}
        {docs && list.length === 0 && <div className="view-empty hint">還沒有文檔。到「開始施工前」完成問答，就會寫出主文檔。</div>}
        {list.map((d) => {
          const c = counts.get(d.path);
          return (
            <div key={d.id} className={`tree-row ${props.active === d.id ? "active" : ""}`} style={{ paddingLeft: 20 }} title={d.path} onClick={() => props.onOpen(d.id)}>
              <span className="tree-label">{d.name}</span>
              {c && <span className="tree-desc">{d.kind === "inferred" ? `${c.all} 句等你確認` : c.open ? `${c.open} 句還沒對照` : `${c.all} 句`}</span>}
            </div>
          );
        })}
      </div>
    </div>
  );
}
