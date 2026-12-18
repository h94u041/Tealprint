import type { Skeleton } from "../api/client";
import BlockBadge from "./BlockBadge";
import { IconBlocks, IconSparkle, StatusDot } from "./Icons";
import { useGo, useSetLit, useTigView } from "./tigview";
import { useFloats } from "./floats";
import { KIND_ORDER, KIND_TEXT } from "./kinds";

// 母層: the project as a whole. Everything under it is worked out from tig (spec
// 32); this page says what the whole is made of and where it stands.

export default function RootView(props: {
  projectName: string;
  skeleton: Skeleton | null;
  building: Map<string, number>;
  onOpen: (id: string) => void;
  onAnalyze: () => void;
  onGraph: () => void;
}) {
  const floats = useFloats();
  const view = useTigView();
  const go = useGo();
  const setLit = useSetLit();
  const first = (props.skeleton?.nodes ?? []).filter((n) => n.type === "Block" && !n.parent);
  const ofKind = (k: string) => first.filter((n) => n.origin === k).sort((a, b) => (a.name ?? "").localeCompare(b.name ?? ""));

  return (
    <div className="editor-page root-view">
      <div className="root-head">
        <IconBlocks size={22} />
        <div>
          <div className="hint">母層</div>
          <h1>{props.projectName || "專案"}</h1>
        </div>
      </div>
      <p className="hint">積木都由 tig 的對照算出來：共用 hashid 的文句是同一塊，還沒有 hashid 的文句是虛線，沒有文句對到的程式在最下面。</p>
      <div className="root-stats">
        {KIND_ORDER.map((k) => (
          <span key={k}>
            <b>{ofKind(k).length}</b> {KIND_TEXT[k]}
          </span>
        ))}
        {props.building.size > 0 && <span className="root-building">施工中 {props.building.size} 個</span>}
      </div>
      <div className="root-actions">
        <button className="vsc-button small" onClick={props.onAnalyze} title="先由程式找出文句和程式的對應，不花 token；剩下的要不要讓 AI 讀，會先問你">
          <IconSparkle size={13} /> 逆向標記
        </button>
        <button className="vsc-button secondary small" onClick={props.onGraph}>
          看積木圖
        </button>
      </div>
      {KIND_ORDER.map(
        (k) =>
          ofKind(k).length > 0 && (
            <div key={k}>
              <h3>{KIND_TEXT[k]}</h3>
              <ul className="root-list">
                {ofKind(k).map((n) => {
                  const progress = props.building.get(n.id);
                  return (
                    <li key={n.id}>
                      <button className="root-item" onClick={() => props.onOpen(n.id)} onMouseEnter={() => setLit([n.id])} onMouseLeave={() => setLit([])}>
                        <StatusDot status={n.status} />
                        <span className="root-name">{n.name ?? n.id}</span>
                        {floats.get(n.id)?.map((f) => (
                          <span key={f.key} className={`float-text ${f.tone}`}>
                            {f.text}
                          </span>
                        ))}
                        {progress !== undefined && <span className="root-building">施工中 {Math.round(progress * 100)}%</span>}
                        <BlockBadge standing={view.standings.get(n.id)} onLight={(filter) => go?.({ kind: "block", id: n.id, filter })} />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </div>
          ),
      )}
    </div>
  );
}
