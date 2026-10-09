import { useEffect, useState } from "react";
import type { CoreClient, DriftReport, ProjectInfo, StreamEvent, UsageSum } from "../api/client";
import { IconAdd, IconBlocks, IconError, IconInfo, IconProject, IconWarning } from "./Icons";

// The bottom panel's views (like VS Code's Problems and Output) and the
// welcome page shown when no project is open.

/** Problems: the blueprint compared with the code (drift, spec 9). */
export function ProblemsPanel(props: { report: DriftReport | null; error: string | null; client: CoreClient | null; names: Map<string, string>; onOpen: (block: string) => void }) {
  const { report, error } = props;
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  if (error) return <div className="panel-message error-text">{error}</div>;
  if (!report) return <div className="panel-message">檢查中…</div>;
  const unowned = report.findings.filter((f) => f.kind === "unowned_file").length;
  const adopt = async () => {
    if (!props.client) return;
    setBusy(true);
    try {
      const r = await props.client.adopt();
      setNote(r.adopted ? `標出了 ${r.adopted} 個暫定積木，在「圖紙上沒有的程式碼」裡` : "積木圖還是空的：請先建立積木圖");
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  };
  const shown = report.findings.filter((f) => !filter || f.message.includes(filter));
  return (
    <div className="problems">
      <div className="panel-toolbar">
        <input className="vsc-input small" value={filter} placeholder="篩選（例如：缺塊、沒有歸屬）" onChange={(e) => setFilter(e.target.value)} />
        <span className="hint">
          掃描 {report.files} 個檔案 · {report.errors} 個錯誤 · {report.warnings} 個警告
        </span>
        {unowned > 0 && (
          <button className="vsc-button secondary small" disabled={busy} onClick={adopt} title="每個資料夾一個半透明的暫定積木；不處理而繼續施工就會轉成確定">
            把 {unowned} 個沒有歸屬的檔案標成暫定積木
          </button>
        )}
        {note && <span className="hint">{note}</span>}
      </div>
      {report.findings.length === 0 && (
        <div className="panel-message">
          <IconInfo size={14} /> 沒有問題：每個檔案都有對應的功能積木，狀態與依賴也和程式碼一致。
        </div>
      )}
      <div className="problem-list">
        {shown.map((f, i) => (
          <div key={i} className={`problem ${f.severity} ${f.block ? "clickable" : ""}`} onClick={() => f.block && props.onOpen(f.block)} title={f.block ? "打開這個積木處理" : undefined}>
            {f.severity === "error" ? <IconError size={14} className="sev error" /> : <IconWarning size={14} className="sev warning" />}
            <span className="problem-msg">{f.message}</span>
            {f.block && <span className="problem-where">{props.names.get(f.block) ?? f.block}</span>}
            {f.path && <span className="problem-where mono">{f.path}</span>}
          </div>
        ))}
      </div>
    </div>
  );
}

const STREAM_TEXT: Record<string, string> = {
  NodeCreated: "建立節點",
  NodeUpdated: "更新節點",
  NodeConfirmed: "確認",
  NodeRemoved: "移除節點",
  EdgeCreated: "建立關係",
  EdgeRemoved: "移除關係",
  ChangeMarked: "施工標記",
  ToolActionRecorded: "施工者動作",
  BuildProgress: "施工進度",
  HandGate: "指令判定",
  UserSaid: "你插話",
  SessionTuned: "調整算力",
  LLMUsage: "模型呼叫",
  LLMCalled: "規劃呼叫",
  ChangeReverted: "撤回改動",
  ChangeLabeled: "改標籤",
};
const ACTOR: Record<string, string> = { user: "你", "tealprint-agent": "施工者", "claude-code": "Claude Code", "tealprint-ai": "TealPrint AI", seed: "同步" };

/** Output: the event stream as it arrives (newest last). */
export function OutputPanel({ events }: { events: (StreamEvent & { at: string })[] }) {
  const [stream, setStream] = useState<"all" | "domain" | "action">("all");
  const shown = events.filter((e) => stream === "all" || e.stream === stream);
  return (
    <div className="output">
      <div className="panel-toolbar">
        <select className="vsc-select small" value={stream} onChange={(e) => setStream(e.target.value as typeof stream)}>
          <option value="all">全部事件</option>
          <option value="domain">積木圖的變更</option>
          <option value="action">施工動作</option>
        </select>
        <span className="hint">這次開啟後收到的事件（完整紀錄在每個積木的變動歷史與施工對話）</span>
      </div>
      <div className="output-lines">
        {shown.length === 0 && <div className="panel-message">還沒有事件。</div>}
        {shown.slice(-400).map((e) => (
          <div key={e.seq} className={`out-line ${e.stream}`}>
            <span className="out-time">{e.at}</span>
            <span className="out-seq">#{e.seq}</span>
            <span className="out-type">{STREAM_TEXT[e.type] ?? e.type}</span>
            <span className="out-actor">{ACTOR[e.actor] ?? e.actor}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Usage: the project's model calls and their estimated price. */
export function UsagePanel({ client, version }: { client: CoreClient | null; version: number }) {
  const [u, setU] = useState<UsageSum | null>(null);
  useEffect(() => {
    client?.usage().then(setU).catch(() => {});
  }, [client, version]);
  if (!u) return <div className="panel-message">載入用量…</div>;
  const t = u.tokens;
  const k = (n = 0) => (n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1000 ? `${(n / 1000).toFixed(1)}k` : String(n));
  return (
    <div className="usage-panel">
      <div className="usage-total">
        <div>
          <div className="usage-num">US${u.cost.toFixed(2)}</div>
          <div className="hint">這個專案的估計花費</div>
        </div>
        <div>
          <div className="usage-num">{u.calls}</div>
          <div className="hint">模型呼叫</div>
        </div>
        <div>
          <div className="usage-num">{k(t.inputTokens)}</div>
          <div className="hint">輸入 token</div>
        </div>
        <div>
          <div className="usage-num">{k(t.outputTokens)}</div>
          <div className="hint">輸出 token</div>
        </div>
        <div>
          <div className="usage-num">{k(t.cacheRead)}</div>
          <div className="hint">快取讀取（便宜）</div>
        </div>
      </div>
      <table className="usage-table">
        <tbody>
          {Object.entries(u.byModel).map(([m, c]) => (
            <tr key={m}>
              <td className="mono">{m || "（未知模型）"}</td>
              <td>US${c.toFixed(3)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {u.unknown > 0 && <div className="hint">{u.unknown} 次呼叫的模型沒有價格資料，沒有算進花費。</div>}
    </div>
  );
}

/** Welcome: what to do when nothing is open, like VS Code's welcome page. */
export function Welcome(props: { projects: ProjectInfo[]; onAdd: () => void; onOpen: (id: string) => void; onPalette: () => void; onSettings: () => void }) {
  return (
    <div className="welcome">
      <div className="welcome-hero">
        <h1>TealPrint</h1>
        <p>AI 工程 Harness：積木圖、施工、記憶，全部由你掌控。</p>
      </div>
      <div className="welcome-cols">
        <div>
          <h2>開始</h2>
          <button className="welcome-link" onClick={props.onAdd}>
            <IconAdd size={16} /> 新增專案…
          </button>
          <button className="welcome-link" onClick={props.onSettings}>
            <IconBlocks size={16} /> 設定 AI 模型與 API key…
          </button>
          <button className="welcome-link" onClick={props.onPalette}>
            <IconInfo size={16} /> 命令選單（Ctrl+Shift+P）
          </button>
        </div>
        <div>
          <h2>最近的專案</h2>
          {props.projects.length === 0 && <p className="hint">還沒有專案。</p>}
          {props.projects.map((p) => (
            <button key={p.id} className="welcome-link" onClick={() => props.onOpen(p.id)} title={p.root}>
              <IconProject size={16} /> {p.name} <span className="hint">{p.root}</span>
            </button>
          ))}
        </div>
      </div>
      <div className="welcome-keys">
        <h2>快捷鍵</h2>
        <table>
          <tbody>
            {[
              ["Ctrl+Shift+P / F1", "命令選單"],
              ["Ctrl+P", "快速開啟積木"],
              ["Ctrl+B", "顯示或隱藏側邊欄"],
              ["Ctrl+J", "顯示或隱藏面板"],
              ["Ctrl+W", "關閉分頁"],
              ["Ctrl+Tab", "下一個分頁"],
              ["Ctrl+,", "設定"],
            ].map(([k, v]) => (
              <tr key={k}>
                <td>
                  <kbd>{k}</kbd>
                </td>
                <td>{v}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
