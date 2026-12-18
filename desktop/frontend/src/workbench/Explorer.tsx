import { useMemo, useState } from "react";
import type { Skeleton, SkeletonNode } from "../api/client";
import BlockBadge from "./BlockBadge";
import { IconBlocks, IconChevron, IconCollapse, IconSparkle, IconSync, StatusDot } from "./Icons";
import { useGo, useTigView } from "./tigview";
import { useFloats } from "./floats";
import { KIND_ORDER, KIND_TEXT } from "./kinds";

// The blocks as an explorer tree, like VS Code's, listed by what tig says they
// are (spec 32): they fold open to their hashids or folders. A spinner shows what
// is being built.

const STATUS_TEXT: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在（虛線）" };

export default function Explorer(props: {
  projectName: string;
  skeleton: Skeleton | null;
  building: Map<string, number>;
  activeBlock: string | null;
  /** Blocks in Focus and what contains them: a faint glow (spec 5.4). */
  focused?: Set<string>;
  onOpen: (id: string) => void;
  onHighlight: (ids: string[]) => void;
  onAnalyze: () => void;
  /** Opens the 母層 page (item 6). */
  onOpenRoot?: () => void;
}) {
  const { skeleton, building } = props;
  const [closed, setClosed] = useState<Set<string>>(new Set());
  const [legend, setLegend] = useState(false);
  const floats = useFloats();
  const view = useTigView();
  const go = useGo();

  const { roots, children } = useMemo(() => {
    const children = new Map<string, SkeletonNode[]>();
    const roots: SkeletonNode[] = [];
    for (const n of skeleton?.nodes ?? []) {
      if (n.type !== "Block") continue;
      if (n.parent) children.set(n.parent, [...(children.get(n.parent) ?? []), n]);
      else roots.push(n);
    }
    roots.sort((a, b) => (a.name ?? "").localeCompare(b.name ?? ""));
    return { roots, children };
  }, [skeleton]);

  const toggle = (id: string) =>
    setClosed((s) => {
      const next = new Set(s);
      next.has(id) ? next.delete(id) : next.add(id);
      return next;
    });

  const item = (n: SkeletonNode, depth: number) => {
    const kids = children.get(n.id) ?? [];
    const open = !closed.has(n.id);
    const progress = building.get(n.id);
    return (
      <div key={n.id}>
        <div
          className={`tree-row ${props.activeBlock === n.id ? "active" : ""} ${n.status ?? ""} ${props.focused?.has(n.id) ? "focus" : ""}`}
          style={{ paddingLeft: 20 + depth * 12 }}
          title={`${n.name ?? n.id}${n.status ? ` · ${STATUS_TEXT[n.status]}` : ""}${props.focused?.has(n.id) ? " · Focus（你目前關注的）" : ""}`}
          onClick={() => props.onOpen(n.id)}
          onMouseEnter={() => props.onHighlight([n.id])}
          onMouseLeave={() => props.onHighlight([])}
        >
          <span
            className="tree-twisty"
            onClick={(e) => {
              if (!kids.length) return;
              e.stopPropagation();
              toggle(n.id);
            }}
          >
            {kids.length > 0 && <IconChevron open={open} size={14} />}
          </span>
          {depth === 0 ? <IconBlocks size={15} className="tree-icon area" /> : <StatusDot status={n.status} />}
          <span className="tree-label">{n.name ?? n.id.slice(0, 8)}</span>
          {floats.get(n.id)?.map((f) => (
            <span key={f.key} className={`float-text ${f.tone}`} title={f.about}>
              {f.text}
            </span>
          ))}
          <BlockBadge standing={view.standings.get(n.id)} compact onLight={(filter) => go?.({ kind: "block", id: n.id, filter })} />
          <span className="tree-deco">
            {progress !== undefined && (
              <span className="deco-building" title="施工中">
                <IconSync size={12} /> {Math.round(progress * 100)}%
              </span>
            )}
            {progress === undefined && n.status && <span className={`deco-letter ${n.status}`}>{n.status === "constructed" ? "C" : n.status === "partial" ? "P" : "·"}</span>}
          </span>
        </div>
        {open && kids.map((k) => item(k, depth + 1))}
      </div>
    );
  };

  const empty = skeleton !== null && roots.length === 0;
  return (
    <div className="view explorer">
      <div className="view-header">
        <span>積木</span>
        <span className="view-actions">
          <button title="逆向標記：先由程式找出文句和程式的對應，不花 token；剩下的要不要讓 AI 讀，會先問你" onClick={props.onAnalyze}>
            <IconSparkle size={14} />
          </button>
          <button title="全部摺疊" onClick={() => setClosed(new Set(roots.map((r) => r.id)))}>
            <IconCollapse size={14} />
          </button>
        </span>
      </div>
      {/* 母層 (item 6): the project itself, above the first level; it opens its page. */}
      <div className="section-header root-row" role="button" tabIndex={0} title="母層：整個專案。點一下看 tig 對照算出的積木" onClick={props.onOpenRoot} onKeyDown={(e) => e.key === "Enter" && props.onOpenRoot?.()}>
        <IconChevron open size={14} />
        <span className="root-tag">母層</span>
        <span>{props.projectName || "沒有開啟專案"}</span>
        {roots.length > 0 && <span className="tree-desc">{roots.length} 塊</span>}
      </div>
      <div className="tree" role="tree">
        {!skeleton && <div className="view-empty">載入積木圖…</div>}
        {empty && (
          <div className="view-empty hint">積木由文檔與 tig 的對照算出來。文檔寫了文句，這裡就有虛線積木。</div>
        )}
        {KIND_ORDER.map((k) => {
          const list = roots.filter((r) => r.origin === k);
          return (
            list.length > 0 && (
              <div key={k}>
                <div className="tree-kind">{KIND_TEXT[k]}</div>
                {list.map((r) => item(r, 0))}
              </div>
            )
          );
        })}
      </div>
      <div className="section-header bottom" onClick={() => setLegend((v) => !v)}>
        <IconChevron open={legend} size={14} />
        <span>圖例</span>
      </div>
      {legend && (
        <div className="legend-list">
          <div>
            <StatusDot status="constructed" /> 已施工 <span className="deco-letter constructed">C</span>
          </div>
          <div>
            <span className="badge-bar legend" /> 進度條：多少文句已對照（點積木看哪幾句）
          </div>
          <div>
            <span className="light dispute">1</span> 有爭議
            <span className="light fail">1</span> 沒跟上
            <span className="light ask">1</span> 等你確認
            <span className="light check">1</span> 候選 （點方塊看是哪幾句）
          </div>
                    <div>
            <StatusDot status="planned" /> 文句還沒有程式（虛線，可以施工）
          </div>
                              <div>
            <IconSync size={12} /> 施工中與進度
          </div>
        </div>
      )}
    </div>
  );
}
