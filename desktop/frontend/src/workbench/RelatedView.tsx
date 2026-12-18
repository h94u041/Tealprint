import { lazy, Suspense, useMemo } from "react";
import type { FlowNode, Skeleton } from "../api/client";
import { ownBlocks, related } from "./related";
import BlockBadge from "./BlockBadge";
import { IconBlocks, IconLayers, StatusDot } from "./Icons";
import type { TigFilter } from "./place";
import { useGo, useTigView } from "./tigview";

const BlockScene = lazy(() => import("../view3d/BlockScene"));

// 相關積木 (spec 28): only the blocks of a construction's set, lit, and the blocks
// they share files with. 「回到總體積木」 goes back to the whole graph (opening it
// again if it was closed).

export default function RelatedView(props: {
  skeleton: Skeleton;
  cs: FlowNode;
  mode: "3d" | "2d";
  building: Map<string, number>;
  degrees: Map<string, string>;
  onOpenBlock: (id: string) => void;
  onBack: () => void;
}) {
  const { cs } = props;
  const view = useTigView();
  const go = useGo();
  const onLight = (id: string, filter: TigFilter) => go?.({ kind: "block", id, filter });
  const r = useMemo(() => related(props.skeleton, ownBlocks(cs.attrs)), [props.skeleton, cs]);
  const goal: string = cs.attrs.goal ?? cs.attrs.name ?? "施工";
  const own = r.skeleton.nodes.filter((n) => r.own.has(n.id));
  const near = r.skeleton.nodes.filter((n) => r.near.has(n.id));
  const open = (id: string) => props.onOpenBlock(id);
  const layers = useMemo(() => {
    const by = new Map<number, typeof r.skeleton.nodes>();
    for (const n of r.skeleton.nodes) by.set(n.layer, [...(by.get(n.layer) ?? []), n]);
    return [...by.entries()].sort((a, b) => b[0] - a[0]);
  }, [r]);

  const item = (n: (typeof own)[number]) => (
    <li key={n.id}>
      <button className="link" onClick={() => open(n.id)} title={n.id.startsWith("new:") ? "這次提案要新增的積木（批准後建立）" : "打開這個積木"}>
        <StatusDot status={n.status} />
        {n.name ?? n.id.slice(0, 8)}
      </button>
      <BlockBadge standing={view.standings.get(n.id)} compact onLight={(f) => onLight(n.id, f)} />
      {r.area.get(n.id) && <span className="hint">在「{r.area.get(n.id)}」裡</span>}
    </li>
  );

  return (
    <div className="related-view">
      <div className="related-head">
        <IconLayers size={14} />
        <span className="related-title" title={goal}>
          相關積木：{goal}
        </span>
        <span className="hint">
          這次 {own.length} 個 · 相連 {near.length} 個
        </span>
        <button className="vsc-button secondary" onClick={props.onBack} title="回到整張積木圖">
          <IconBlocks size={14} /> 回到總體積木
        </button>
      </div>
      <div className="related-body">
        {r.skeleton.nodes.length === 0 ? (
          <div className="editor-message">這次施工還沒有對應到積木（例如只是整理文檔）。</div>
        ) : props.mode === "3d" ? (
          <section className="scene" aria-label="相關積木（立體）">
            <Suspense fallback={<div className="editor-message">載入立體畫面…</div>}>
              <BlockScene
                skeleton={r.skeleton}
                selected={null}
                building={props.building}
                highlight={r.own}
                onSelect={(id) => id && open(id)}
                focus={[...r.own]}
                degrees={props.degrees}
                tig={view.standings}
                onLight={onLight}
              />
            </Suspense>
          </section>
        ) : (
          <section className="stack" aria-label="相關積木（依依賴層級堆疊）">
            {layers.map(([layer, nodes]) => (
              <div className="layer" key={layer}>
                <span className="layer-label">L{layer}</span>
                <div className="layer-blocks">
                  {nodes.map((n) => (
                    <button
                      key={n.id}
                      className={`block confirmed ${n.status ?? ""} ${r.own.has(n.id) ? "lit" : "near"}`}
                      onClick={() => open(n.id)}
                    >
                      <span className="block-name">{n.name ?? n.id.slice(0, 8)}</span>
                      <span className="block-meta">{r.own.has(n.id) ? "這次" : "相連"}</span>
                      <BlockBadge standing={view.standings.get(n.id)} onLight={(f) => onLight(n.id, f)} />
                    </button>
                  ))}
                </div>
              </div>
            ))}
          </section>
        )}
        {r.skeleton.nodes.length > 0 && (
          <aside className="related-list">
            <div className="related-group">這次的積木</div>
            <ul>{own.map(item)}</ul>
            {near.length > 0 && (
              <>
                <div className="related-group">相連的積木（依賴它們，或它們依賴的）</div>
                <ul>{near.map(item)}</ul>
              </>
            )}
          </aside>
        )}
      </div>
    </div>
  );
}
