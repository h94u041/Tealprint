import { useMemo, useState } from "react";
import type { DriftFinding, Skeleton, SkeletonNode } from "../api/client";
import { IconBlocks, IconChevron, IconCollapse, IconSparkle, IconSync, StatusDot } from "./Icons";

// The blueprint as an explorer tree, like VS Code's: feature areas fold open
// to their features. Colours tell the state the way Git decorations do; a
// count shows what needs you; a spinner shows what is being built.

const STATUS_TEXT: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在（虛線）" };

export default function Explorer(props: {
  projectName: string;
  skeleton: Skeleton | null;
  issues: Map<string, DriftFinding[]>;
  building: Map<string, number>;
  activeBlock: string | null;
  /** Blocks in Focus and what contains them: a faint glow (spec 5.4). */
  focused?: Set<string>;
  onOpen: (id: string) => void;
  onHighlight: (ids: string[]) => void;
  onBuildBlueprint: () => void;
}) {
  const { skeleton, issues, building } = props;
  const [closed, setClosed] = useState<Set<string>>(new Set());
  const [legend, setLegend] = useState(false);

  const { roots, children } = useMemo(() => {
    const children = new Map<string, SkeletonNode[]>();
    const roots: SkeletonNode[] = [];
    for (const n of skeleton?.nodes ?? []) {
      if (n.type !== "Block") continue;
      if (n.parent) children.set(n.parent, [...(children.get(n.parent) ?? []), n]);
      else roots.push(n);
    }
    // Core at the bottom, like the 3D stack; names within a layer.
    roots.sort((a, b) => b.layer - a.layer || (a.name ?? "").localeCompare(b.name ?? ""));
    for (const list of children.values()) list.sort((a, b) => (a.name ?? "").localeCompare(b.name ?? ""));
    return { roots, children };
  }, [skeleton]);

  const issueCount = (id: string): number => (issues.has(id) ? 1 : 0) + (children.get(id) ?? []).reduce((n, c) => n + issueCount(c.id), 0);

  const toggle = (id: string) =>
    setClosed((s) => {
      const next = new Set(s);
      next.has(id) ? next.delete(id) : next.add(id);
      return next;
    });

  const item = (n: SkeletonNode, depth: number) => {
    const kids = children.get(n.id) ?? [];
    const open = !closed.has(n.id);
    const count = issueCount(n.id);
    const progress = building.get(n.id);
    return (
      <div key={n.id}>
        <div
          className={`tree-row ${props.activeBlock === n.id ? "active" : ""} ${n.status ?? ""} ${n.provisional ? "provisional" : ""} ${count ? "has-issues" : ""} ${props.focused?.has(n.id) ? "focus" : ""}`}
          style={{ paddingLeft: 8 + depth * 12 }}
          title={`${n.name ?? n.id}${n.status ? ` · ${STATUS_TEXT[n.status]}` : ""}${n.provisional ? " · 暫定" : ""}${props.focused?.has(n.id) ? " · Focus（你目前關注的）" : ""}`}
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
          {depth === 0 ? <IconBlocks size={15} className="tree-icon area" /> : <StatusDot status={n.status} provisional={n.provisional} />}
          <span className="tree-label">{n.name ?? n.id.slice(0, 8)}</span>
          {depth === 0 && kids.length > 0 && <span className="tree-desc">{kids.length} 項</span>}
          <span className="tree-deco">
            {progress !== undefined && (
              <span className="deco-building" title="施工中">
                <IconSync size={12} /> {Math.round(progress * 100)}%
              </span>
            )}
            {count > 0 && (
              <span className="deco-count" title="需要你處理">
                {count}
              </span>
            )}
            {!count && progress === undefined && n.status && <span className={`deco-letter ${n.status}`}>{n.status === "constructed" ? "C" : n.status === "partial" ? "P" : "·"}</span>}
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
          <button title="建立積木圖（AI 掃描程式碼提出，你批准後建立）" onClick={props.onBuildBlueprint}>
            <IconSparkle size={14} />
          </button>
          <button title="全部摺疊" onClick={() => setClosed(new Set(roots.map((r) => r.id)))}>
            <IconCollapse size={14} />
          </button>
        </span>
      </div>
      <div className="section-header">
        <IconChevron open size={14} />
        <span>{props.projectName || "沒有開啟專案"}</span>
      </div>
      <div className="tree" role="tree">
        {!skeleton && <div className="view-empty">載入積木圖…</div>}
        {empty && (
          <div className="view-empty">
            這個專案還沒有積木圖。
            <button className="vsc-button" onClick={props.onBuildBlueprint}>
              建立積木圖
            </button>
            <div className="hint">AI 會掃描程式碼提出功能積木，你批准後才建立。</div>
          </div>
        )}
        {roots.map((r) => item(r, 0))}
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
            <StatusDot status="partial" /> 部分施工 <span className="deco-letter partial">P</span>
          </div>
          <div>
            <StatusDot status="planned" /> 還不存在（虛線，可以施工）
          </div>
          <div>
            <StatusDot provisional /> <i>暫定（AI 提出，等你確認）</i>
          </div>
          <div>
            <span className="deco-count">2</span> 需要你處理的問題
          </div>
          <div>
            <IconSync size={12} /> 施工中與進度
          </div>
        </div>
      )}
    </div>
  );
}
