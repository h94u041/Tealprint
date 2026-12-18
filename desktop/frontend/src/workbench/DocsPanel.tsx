import { useEffect, useMemo, useState } from "react";
import type { CoreClient, DocView } from "../api/client";
import BlockBadge from "./BlockBadge";
import { IconLayers } from "./Icons";
import { useGo, useSetLit, useTigView } from "./tigview";

// The 文檔 side bar: the documents, the main one first; it opens them in the
// document viewer.

export default function DocsPanel(props: { client: CoreClient; projectName: string; version: number; active: string | null; onOpen: (id: string) => void }) {
  const { client } = props;
  const view = useTigView();
  const go = useGo();
  const setLit = useSetLit();
  const [docs, setDocs] = useState<DocView[] | null>(null);
  const blocksOf = useMemo(() => {
    const out = new Map<string, string[]>();
    for (const s of view.rel?.sentences ?? []) out.set(s.path, [...(out.get(s.path) ?? []), ...(s.blocks ?? [])]);
    return out;
  }, [view.rel]);

  useEffect(() => {
    let alive = true;
    client
      .docs()
      .then((d) => alive && setDocs(d.documents))
      .catch(() => alive && setDocs([]));
    return () => {
      alive = false;
    };
  }, [client, props.version]);

  const list = [...(docs ?? [])].sort((a, b) => Number(b.kind === "project") - Number(a.kind === "project") || a.name.localeCompare(b.name));
  return (
    <div className="view explorer">
      <div className="view-header">
        <span>文檔</span>
        <span className="view-actions">
          <button title="文檔關係圖：文檔之間的連結和推算出的關係" onClick={() => go?.({ kind: "docgraph" })}>
            <IconLayers size={14} />
          </button>
        </span>
      </div>
      <div className="section-header root-row">
        <span>{props.projectName || "沒有開啟專案"}</span>
      </div>
      <div className="tree" role="tree">
        {!docs && <div className="view-empty">載入文檔…</div>}
        {docs && list.length === 0 && <div className="view-empty hint">還沒有文檔。到「開始施工前」完成問答，就會寫出主文檔。</div>}
        {list.map((d) => {
          const c = view.docs.get(d.path);
          return (
            <div
              key={d.id}
              className={`tree-row ${props.active === d.id ? "active" : ""}`}
              style={{ paddingLeft: 20 }}
              title={d.path}
              onClick={() => props.onOpen(d.id)}
              onMouseEnter={() => setLit(blocksOf.get(d.path) ?? [])}
              onMouseLeave={() => setLit([])}
            >
              <span className="tree-label">{d.name}</span>
              {c && <span className="tree-desc">{d.kind === "inferred" ? `${c.sentences} 句等你確認` : c.sentences - c.matched ? `${c.sentences - c.matched} 句還沒對照` : `${c.sentences} 句`}</span>}
              <BlockBadge standing={c} compact />
            </div>
          );
        })}
      </div>
    </div>
  );
}
