import { useEffect, useState } from "react";
import type { CoreClient, HistoryChange, HistoryEntry, HistoryLane } from "./api/client";

// A block's change history as a git graph: the block and each feature inside
// it are lanes; every change is a node on the lanes it touched, joined across
// lanes when it touched several. Newest first. Click a node for its changes;
// hover to light up its blocks in the 3D view.

const COLORS = ["#2de2e6", "#ffd166", "#6ee7a8", "#ff9f6b", "#b39dff", "#ff5c7a", "#5fb3ff", "#f0f0a0"];
const LANE = 16; // px between lanes
const DOT_Y = 12; // px from the top of a row to its node

const ACTOR: Record<string, string> = {
  user: "你",
  "tealprint-agent": "施工者",
  "claude-code": "Claude Code",
  "tealprint-ai": "TealPrint AI",
  seed: "TealPrint 同步",
};

const STATUS: Record<string, string> = {
  building: "施工中",
  built: "等你確認",
  failed: "沒有成功",
  confirmed: "已確認",
  undone: "已撤回",
};

const OPS: [string, string][] = [
  ["add", "+"],
  ["modify", "~"],
  ["delete", "−"],
  ["install", "⬇"],
  ["uninstall", "⬆"],
  ["command", "›"],
];

const OP_TEXT: Record<string, string> = { add: "新增", modify: "修改", delete: "刪除", install: "安裝", uninstall: "卸載", command: "指令", baseline: "接受現況" };

export default function BlockHistory(props: {
  client: CoreClient;
  blockId: string;
  revision?: number;
  onHighlight: (blocks: string[]) => void;
  onSelectBlock: (id: string) => void;
}) {
  const { client, blockId } = props;
  const [data, setData] = useState<{ lanes: HistoryLane[]; entries: HistoryEntry[] } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState<number | null>(null);
  const [change, setChange] = useState<number | null>(null);
  const [full, setFull] = useState<Record<number, string>>({});
  const [onlyBuilds, setOnlyBuilds] = useState(false);

  useEffect(() => {
    client.history(blockId).then(setData).catch((e) => setError(String(e)));
  }, [client, blockId, props.revision]);
  useEffect(() => () => props.onHighlight([]), []);

  if (error) return <div className="hint">{error}</div>;
  if (!data) return <div className="loading">載入變動歷史…</div>;

  const entries = data.entries.filter((e) => !onlyBuilds || e.kind === "construction" || e.kind === "parameter" || e.kind === "revert");
  const laneIndex = new Map(data.lanes.map((l, i) => [l.id, i]));
  const color = (id: string) => COLORS[(laneIndex.get(id) ?? 0) % COLORS.length];
  // A lane runs from the top down to the oldest node on it.
  const laneEnd = new Map<string, number>();
  entries.forEach((e, row) => e.lanes.forEach((l) => laneEnd.set(l, row)));
  const width = Math.max(1, data.lanes.length) * LANE + 8;

  const loadFull = async (c: HistoryChange) => {
    if (!c.detail || full[c.seq] !== undefined) return;
    try {
      const text = await client.objectText(c.detail);
      setFull((f) => ({ ...f, [c.seq]: text }));
    } catch (err) {
      setFull((f) => ({ ...f, [c.seq]: String(err) }));
    }
  };

  return (
    <details className="history" open>
      <summary>變動歷史（{data.entries.length}）</summary>
      <div className="history-lanes">
        {data.lanes.map((l) => (
          <button
            key={l.id}
            className="lane-chip"
            style={{ borderColor: color(l.id), color: color(l.id), marginLeft: l.depth * 8 }}
            onMouseEnter={() => props.onHighlight([l.id])}
            onMouseLeave={() => props.onHighlight([])}
            onClick={() => l.id !== blockId && props.onSelectBlock(l.id)}
            title={l.id === blockId ? "這個積木" : "打開這個功能"}
          >
            {l.name}
          </button>
        ))}
        <label className="only-builds">
          <input type="checkbox" checked={onlyBuilds} onChange={(e) => setOnlyBuilds(e.target.checked)} /> 只看改動
        </label>
      </div>
      {entries.length === 0 && <p className="hint">還沒有變動。</p>}
      <div className="history-rows">
        {entries.map((e, row) => {
          const xs = e.lanes.map((l) => laneIndex.get(l) ?? 0);
          const isOpen = open === e.seq;
          return (
            <div
              key={`${e.kind}-${e.seq}`}
              className={`history-row ${e.kind} ${e.reverted ? "reverted" : ""} ${isOpen ? "open" : ""}`}
              onMouseEnter={() => props.onHighlight(e.lanes)}
              onMouseLeave={() => props.onHighlight([])}
            >
              <div className="history-graph" style={{ width }}>
                {data.lanes.map((l, i) => {
                  const end = laneEnd.get(l.id);
                  if (end === undefined || row > end) return null;
                  return (
                    <span
                      key={l.id}
                      className="lane-line"
                      style={{ left: i * LANE + LANE / 2, background: color(l.id), bottom: row === end ? `calc(100% - ${DOT_Y}px)` : 0 }}
                    />
                  );
                })}
                {xs.length > 1 && (
                  <span className="lane-join" style={{ left: Math.min(...xs) * LANE + LANE / 2, width: (Math.max(...xs) - Math.min(...xs)) * LANE, top: DOT_Y }} />
                )}
                {e.lanes.map((l) => (
                  <span key={l} className={`lane-dot ${e.kind}`} style={{ left: (laneIndex.get(l) ?? 0) * LANE + LANE / 2, top: DOT_Y, borderColor: color(l), background: e.kind === "construction" || e.kind === "parameter" ? color(l) : undefined }} />
                ))}
              </div>
              <div className="history-body">
                <button className="history-title" onClick={() => setOpen(isOpen ? null : e.seq)}>
                  <span className="title-text">{e.title || "（沒有名稱）"}</span>
                  {e.status && STATUS[e.status] && <span className={`chip status-${e.status}`}>{STATUS[e.status]}</span>}
                  {e.reverted && <span className="chip muted">已撤回</span>}
                </button>
                <div className="history-meta">
                  {OPS.filter(([op]) => e.counts?.[op]).map(([op, sign]) => (
                    <span key={op} className={`count ${op}`} title={OP_TEXT[op]}>
                      {sign}
                      {e.counts![op]}
                    </span>
                  ))}
                  <span className="hint">
                    {ACTOR[e.actor] ?? e.actor} · {e.at}
                  </span>
                  {(e.outside ?? []).length > 0 && <span className="chip warn">牽涉「{e.outside!.join("」「")}」</span>}
                </div>
                {isOpen && (e.changes ?? []).length > 0 && (
                  <ul className="history-changes">
                    {e.changes!.map((c) => (
                      <li key={c.seq} className={c.reverted ? "reverted" : ""}>
                        <button className="change-row" onClick={() => setChange(change === c.seq ? null : c.seq)}>
                          <span className={`op ${c.op}`}>{OP_TEXT[c.op] ?? c.op}</span>
                          <span>{c.label}</span>
                          <span className="hint">{c.path ?? c.command}</span>
                        </button>
                        {change === c.seq && (
                          <>
                            <pre>
                              {(full[c.seq] ?? c.preview ?? "").split("\n").map((line, i) => (
                                <span key={i} className={line.startsWith("+") && !line.startsWith("+++") ? "plus" : line.startsWith("-") && !line.startsWith("---") ? "minus" : ""}>
                                  {line + "\n"}
                                </span>
                              ))}
                            </pre>
                            {c.detail && full[c.seq] === undefined && (c.preview ?? "").endsWith("…") && (
                              <button className="link" onClick={() => loadFull(c)}>
                                看完整內容
                              </button>
                            )}
                          </>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
          );
        })}
      </div>
    </details>
  );
}
