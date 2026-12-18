import { useEffect, useMemo, useState, type PointerEvent as ReactPointerEvent } from "react";
import type { CoreClient, TigDocGraph } from "../api/client";
import BlockBadge from "./BlockBadge";
import { BlockChip, DocChip, IntentChip } from "./Chips";
import { edgePath, inferred, inferredWords, layout, NODE_H, NODE_W, type Inferred, type Placed } from "./docmap";
import { followDrag, loadOffsets, saveOffsets, type Offset } from "./drag";
import type { Place } from "./place";
import { useGo, useSetLit, useTigView } from "./tigview";
import { errorWords } from "./errors";

// The map of documents: solid arrows are links someone wrote; thin grey lines are
// relations worked out from the blocks and intents they share, and they say so. Grey,
// not dashed: on this workbench a dashed line means something that does not exist yet.

const RELATION: Record<string, string> = { depends_on: "依賴", part_of: "屬於", parallel: "獨立於" };

/** What the documents say about each other, read when asked for. */
export function useDocGraph(client: CoreClient, version: number) {
  const [graph, setGraph] = useState<TigDocGraph | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let alive = true;
    client
      .tigDocGraph()
      .then((g) => {
        if (!alive) return;
        setGraph(g);
        setError(null);
      })
      .catch((e) => alive && setError(errorWords(e)));
    return () => {
      alive = false;
    };
  }, [client, version]);
  return { graph, error };
}

export const placeOfDoc = (d: { path: string; orphan?: boolean }): Place => (d.orphan ? { kind: "file", path: d.path } : { kind: "doc", path: d.path });

export default function DocGraph(props: { client: CoreClient; version: number; project: string | null }) {
  const { graph, error } = useDocGraph(props.client, props.version);
  const view = useTigView();
  const go = useGo();
  const setLit = useSetLit();
  const [showLinks, setShowLinks] = useState(true);
  const [showInferred, setShowInferred] = useState(true);
  const [near, setNear] = useState<string | null>(null);
  const [offsets, setOffsets] = useState<Record<string, Offset>>({});
  const [moving, setMoving] = useState<{ path: string; to: Offset } | null>(null);
  const storeKey = props.project ? `docgraph.${props.project}` : null;
  useEffect(() => setOffsets(loadOffsets(storeKey)), [storeKey]);

  const worked = useMemo(() => inferred(view.rel), [view.rel]);
  const docs = graph?.docs ?? [];
  const known = useMemo(() => new Set(docs.map((d) => d.path)), [docs]);
  // Relations worked out are about documents on the map, and add nothing to a pair already linked.
  const linked = useMemo(() => new Set((graph?.links ?? []).flatMap((l) => [`${l.from}\n${l.to}`, `${l.to}\n${l.from}`])), [graph]);
  const lines = useMemo(() => worked.filter((e) => known.has(e.a) && known.has(e.b)), [worked, known]);
  const drawn = useMemo(() => lines.filter((e) => !linked.has(`${e.a}\n${e.b}`)), [lines, linked]);
  const placed = useMemo(() => layout(docs, graph?.links ?? []), [docs, graph]);

  const at = (path: string): Placed | undefined => {
    const base = placed.at.get(path);
    if (!base) return undefined;
    const off = moving?.path === path ? moving.to : offsets[path];
    return off ? { x: base.x + off[0], y: base.y + off[1] } : base;
  };

  const neighbours = useMemo(() => {
    if (!near) return null;
    const out = new Set([near]);
    for (const l of graph?.links ?? []) {
      if (l.from === near) out.add(l.to);
      if (l.to === near) out.add(l.from);
    }
    for (const e of lines) {
      if (e.a === near) out.add(e.b);
      if (e.b === near) out.add(e.a);
    }
    return out;
  }, [near, graph, lines]);

  if (error) return <div className="editor-message error-text">{error}</div>;
  if (!graph) return <div className="editor-message">載入文檔關係圖…</div>;

  const boxes = docs.map((d) => at(d.path)).filter((p): p is Placed => !!p);
  const width = Math.max(placed.width, ...boxes.map((p) => p.x + NODE_W)) + 80;
  const height = Math.max(placed.height, ...boxes.map((p) => p.y + NODE_H)) + 40;

  const blocksOf = (path: string) => [...new Set((view.rel?.sentences ?? []).filter((s) => s.path === path).flatMap((s) => s.blocks ?? []))];

  const press = (e: ReactPointerEvent, d: TigDocGraph["docs"][number]) => {
    // The node is a button itself: only something inside it keeps the press for its own.
    const inner = (e.target as HTMLElement).closest("button,[role=button]");
    if (e.button !== 0 || (inner && inner !== e.currentTarget)) return;
    const [x0, y0] = offsets[d.path] ?? [0, 0];
    followDrag(e, {
      move: (dx, dy) => setMoving({ path: d.path, to: [x0 + dx, y0 + dy] }),
      end: (dx, dy) => {
        setMoving(null);
        setOffsets((all) => {
          const next = { ...all, [d.path]: [x0 + dx, y0 + dy] as Offset };
          saveOffsets(storeKey, next);
          return next;
        });
      },
      click: () => go?.(placeOfDoc(d)),
    });
  };
  const near1 = docs.find((d) => d.path === near);
  const titleOf = (p: string) => docs.find((d) => d.path === p)?.title ?? p;

  return (
    <div className="doc-graph">
      <div className="doc-graph-bar">
        <label>
          <input type="checkbox" checked={showLinks} onChange={(e) => setShowLinks(e.target.checked)} /> 寫出來的連結 {graph.links.length}
        </label>
        <label>
          <input type="checkbox" checked={showInferred} onChange={(e) => setShowInferred(e.target.checked)} /> 推算的關係 {drawn.length}
        </label>
        <span className="hint">
          {docs.length} 份文檔 · 點一下打開，拖曳可以移動
          {Object.keys(offsets).length > 0 && (
            <button
              className="link doc-graph-reset"
              onClick={() => {
                saveOffsets(storeKey, {});
                setOffsets({});
              }}
            >
              放回原位
            </button>
          )}
        </span>
      </div>
      <div className="doc-graph-body">
        <div className="doc-graph-canvas">
          <div className="doc-graph-stage" style={{ width, height }}>
            <svg width={width} height={height} className="doc-graph-lines" aria-hidden="true">
              <defs>
                <marker id="doc-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
                  <path d="M0,0 L8,4 L0,8 z" className="doc-arrow" />
                </marker>
              </defs>
              {showInferred &&
                drawn.map((e) => {
                  const a = at(e.a);
                  const b = at(e.b);
                  if (!a || !b) return null;
                  const dim = neighbours && !(neighbours.has(e.a) && neighbours.has(e.b));
                  return <path key={`${e.a}\n${e.b}`} d={edgePath(a, b).d} className={`doc-line inferred ${dim ? "dim" : ""}`} />;
                })}
              {showLinks &&
                graph.links.map((l) => {
                  const a = at(l.from);
                  const b = at(l.to);
                  if (!a || !b) return null;
                  const dim = neighbours && !(neighbours.has(l.from) && neighbours.has(l.to));
                  return <path key={`${l.from}\n${l.to}`} d={edgePath(a, b).d} className={`doc-line link ${dim ? "dim" : ""}`} markerEnd="url(#doc-arrow)" />;
                })}
            </svg>
            {showInferred &&
              drawn.map((e) => {
                const a = at(e.a);
                const b = at(e.b);
                if (!a || !b) return null;
                const { mid } = edgePath(a, b);
                return (
                  <span key={`${e.a}\n${e.b}`} className="doc-line-tag" style={{ left: mid.x, top: mid.y }} title={inferredWords(e)}>
                    推算
                  </span>
                );
              })}
            {docs.map((d) => {
              const p = at(d.path);
              if (!p) return null;
              const dim = neighbours && !neighbours.has(d.path);
              return (
                <div
                  key={d.path}
                  className={`doc-node ${d.main ? "main" : ""} ${d.inferred ? "inferred" : ""} ${d.orphan ? "orphan" : ""} ${dim ? "dim" : ""} ${moving?.path === d.path ? "moving" : ""}`}
                  style={{ left: p.x, top: p.y, width: NODE_W, height: NODE_H }}
                  role="button"
                  tabIndex={0}
                  title={d.path}
                  onPointerDown={(e) => press(e, d)}
                  onKeyDown={(e) => e.key === "Enter" && go?.(placeOfDoc(d))}
                  onMouseEnter={() => {
                    setNear(d.path);
                    setLit(blocksOf(d.path));
                  }}
                  onMouseLeave={() => setLit([])}
                >
                  <div className="doc-node-title">{d.title}</div>
                  <div className="doc-node-path mono">{d.path}</div>
                  <div className="doc-node-foot">
                    {d.main && <span className="tag">主文檔</span>}
                    {d.inferred && <span className="tag">推測</span>}
                    {d.orphan && <span className="tag state fail">主文檔沒有連到</span>}
                    <BlockBadge standing={view.docs.get(d.path)} compact />
                  </div>
                </div>
              );
            })}
          </div>
          {!!graph.missing?.length && (
            <div className="doc-graph-missing">
              <div className="fact-key">連到不存在的文檔（{graph.missing.length}）</div>
              <ul>
                {graph.missing.map((m) => (
                  <li key={`${m.path}:${m.line}:${m.message}`}>
                    <button className="be-link mono" onClick={() => go?.({ kind: "sentence", path: m.path, line: m.line, text: "" })}>
                      {m.path}
                      {m.line ? `:${m.line}` : ""}
                    </button>
                    <span className="hint">連到 {m.message}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
        <aside className="doc-graph-side">
          {!near1 && <div className="hint">滑到一份文檔上，這裡會說明它和哪些文檔有關、為什麼。</div>}
          {near1 && (
            <>
              <div className="doc-rel-title">{near1.title}</div>
              <DocChip path={near1.path} />
              <DocLinks path={near1.path} graph={graph} worked={worked} titleOf={titleOf} blocks={blocksOf(near1.path)} />
            </>
          )}
        </aside>
      </div>
    </div>
  );
}

/** What a document has to do with others: what is written, then what is worked out and why. */
export function DocLinks(props: { path: string; graph: TigDocGraph; worked: Inferred[]; titleOf: (path: string) => string; blocks: string[] }) {
  const { path, graph, worked, titleOf } = props;
  const view = useTigView();
  const names = new Map((view.rel?.blocks ?? []).map((b) => [b.id, b.name]));
  const to = graph.links.filter((l) => l.from === path);
  const from = graph.links.filter((l) => l.to === path);
  const mine = worked.filter((e) => e.a === path || e.b === path);
  return (
    <>
      <h4>連到（{to.length}）</h4>
      {to.length === 0 && <div className="hint">這份文檔沒有連到其他文檔。</div>}
      <div className="chip-row">
        {to.map((l) => (
          <DocChip key={l.to} path={l.to} label={titleOf(l.to)} />
        ))}
      </div>
      <h4>被連到（{from.length}）</h4>
      {from.length === 0 && <div className="hint">沒有文檔連到這裡。</div>}
      <div className="chip-row">
        {from.map((l) => (
          <DocChip key={l.from} path={l.from} label={titleOf(l.from)} />
        ))}
      </div>
      <h4>推算相關（{mine.length}）</h4>
      {mine.length === 0 && <div className="hint">從積木和意圖算不出其他關係。</div>}
      {mine.map((e) => {
        const other = e.a === path ? e.b : e.a;
        return (
          <div key={other} className="doc-worked">
            <div className="doc-worked-head">
              <span className="tag">推算</span>
              <DocChip path={other} label={titleOf(other)} />
              <span className="hint">{inferredWords(e)}</span>
            </div>
            {e.blocks.length > 0 && (
              <div className="chip-row">
                {e.blocks.map((b) => (
                  <BlockChip key={b.id} id={b.id} name={b.name} />
                ))}
              </div>
            )}
            {e.relations.map((r) => (
              <div key={`${r.from}:${r.to}:${r.kind}`} className="doc-worked-relation">
                <IntentChip id={r.from} /> {RELATION[r.kind] ?? r.kind} <IntentChip id={r.to} />
                {r.state === "proposed" && <span className="tag state ask">提議</span>}
              </div>
            ))}
          </div>
        );
      })}
      <h4>積木（{props.blocks.length}）</h4>
      <div className="chip-row">
        {props.blocks.map((b) => (
          <BlockChip key={b} id={b} name={names.get(b) ?? b} />
        ))}
      </div>
    </>
  );
}
