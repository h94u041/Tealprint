import { useState } from "react";
import { failureText } from "./SettingsPanel";
import type { ActionEvent, CoreClient, Flow, FlowNode, Skeleton } from "./api/client";

// The construction loop (spec 7): request -> proposal -> your answers and
// approval -> construction -> your confirmation. Every decision here is yours.

const STATUS: Record<string, string> = {
  waiting_answers: "等你回答問題",
  proposed: "提案，等你批准",
  approved: "已批准，準備施工",
  building: "施工中",
  built: "施工完成，等你確認",
  failed: "施工沒有成功",
  confirmed: "已確認",
  rejected: "已退回",
  undone: "已撤回",
  done: "已套用",
  superseded: "已被新提案取代",
};

const DEGREE: Record<string, { label: string; color: string }> = {
  small: { label: "小幅", color: "#2de2e6" },
  notable: { label: "明顯", color: "#ffd166" },
  major: { label: "重構／高風險", color: "#ff5c7a" },
};

const ACTIVE = new Set(["waiting_answers", "proposed", "approved", "building", "built", "failed"]);

/** ChangeSets waiting on the user: answers, approval or a result to confirm. */
export function waitingOnUser(flow: Flow | null): number {
  return flow?.changeSets.filter((c) => ["waiting_answers", "proposed", "built", "failed"].includes(c.attrs.status)).length ?? 0;
}

/** The latest construction progress (0..1) of a ChangeSet's action events. */
export function latestProgress(events: ActionEvent[]): { value: number; message?: string } {
  const p = [...events].reverse().find((e) => e.type === "BuildProgress");
  return { value: Math.max(0.03, Math.min(1, Number(p?.payload.progress ?? 0))), message: p?.payload.message };
}

const SCAN_REQUEST ="請掃描這個專案的程式碼，依功能建立積木圖：功能區與裡面的功能，並把每個檔案歸屬到對應的功能。";

export default function FlowPanel(props: {
  client: CoreClient;
  skeleton: Skeleton | null;
  flow: Flow | null;
  buildEvents: ActionEvent[];
  reload: () => Promise<void>;
}) {
  const { client, skeleton, flow, buildEvents, reload } = props;
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [showOld, setShowOld] = useState(false);

  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      await reload();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  if (!flow) return <div className="loading">載入工作…</div>;

  const names = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []);
  const empty = skeleton !== null && skeleton.nodes.every((n) => n.type !== "Block");
  const planning = flow.requests.filter((r) => r.attrs.status === "planning");
  // Only the latest request's failure matters; older ones were retried or dropped.
  const failedRequests = flow.requests.slice(0, 1).filter((r) => r.attrs.status === "failed");
  const active = flow.changeSets.filter((c) => ACTIVE.has(c.attrs.status));
  const old = flow.changeSets.filter((c) => !ACTIVE.has(c.attrs.status));

  return (
    <div className="detail flow">
      <h2>工作</h2>
      {error && <div className="error">{error}</div>}
      <div className="form">
        <textarea
          rows={3}
          value={text}
          placeholder={empty ? "例如：請掃描這個專案的程式碼，建立功能積木圖" : "說明你想做什麼。TealPrint 會先整理成提案給你看，不會直接動手。"}
          onChange={(e) => setText(e.target.value)}
        />
        <div className="row">
          <button disabled={busy || !text.trim()} onClick={() => act(() => client.request(text.trim()).then(() => setText("")))}>
            送出需求
          </button>
          {empty && (
            <button disabled={busy} onClick={() => act(() => client.request(SCAN_REQUEST))} title="AI 掃描程式碼提出積木圖，你批准後才建立">
              建立積木圖
            </button>
          )}
        </div>
      </div>

      {planning.map((r) => (
        <div key={r.id} className="card">
          <span className="spinner" /> 規劃中：{r.attrs.text}
        </div>
      ))}
      {failedRequests.map((r) => (
        <div key={r.id} className="card failed">
          規劃失敗：{r.attrs.text}
          <div className="warn-box">{failureText(r.attrs.errorCode, String(r.attrs.error ?? ""))}</div>
        </div>
      ))}

      {active.map((cs) => (
        <ChangeSetCard key={cs.id} cs={cs} flow={flow} names={names} client={client} busy={busy} act={act} buildEvents={buildEvents} />
      ))}
      {active.length === 0 && planning.length === 0 && <p className="hint">目前沒有進行中的提案。</p>}

      {old.length > 0 && (
        <>
          <button className="link" onClick={() => setShowOld((v) => !v)}>
            {showOld ? "隱藏" : "顯示"}過去的提案（{old.length}）
          </button>
          {showOld &&
            old.map((cs) => (
              <div key={cs.id} className="card old">
                <b>{cs.attrs.goal}</b> <span className="state">{STATUS[cs.attrs.status] ?? cs.attrs.status}</span>
              </div>
            ))}
        </>
      )}
    </div>
  );
}

function ChangeSetCard(props: {
  cs: FlowNode;
  flow: Flow;
  names: Map<string, string>;
  client: CoreClient;
  busy: boolean;
  act: (fn: () => Promise<unknown>) => void;
  buildEvents: ActionEvent[];
}) {
  const { cs, flow, names, client, busy, act } = props;
  const [confirmUndo, setConfirmUndo] = useState(false);
  const a = cs.attrs;
  const questions = flow.questions.filter((q) => q.attrs.changeSet === cs.id);
  const open = questions.filter((q) => q.attrs.status === "open");
  const building = a.status === "approved" || a.status === "building";

  return (
    <div className={`card ${a.status}`}>
      <div className="title">
        <b>{a.goal}</b>
        <span className="state">{STATUS[a.status] ?? a.status}</span>
      </div>
      <div className="hint">
        風險：{a.risk}
        {a.major ? " · 重大變更" : ""}
        {cs.provisional ? " · AI 提出（暫定）" : ""}
      </div>

      {(a.items ?? []).length > 0 && (
        <ul className="items">
          {a.items.map((it: any, i: number) => (
            <li key={i}>
              <span className="dot" style={{ borderColor: DEGREE[it.degree]?.color }} />
              <b>{it.name || names.get(it.block) || it.block}</b>：{it.summary}
              <span className="state" style={{ color: DEGREE[it.degree]?.color }}>
                {DEGREE[it.degree]?.label}
              </span>
            </li>
          ))}
        </ul>
      )}
      {(a.newBlocks ?? []).length > 0 && (
        <>
          <div className="label-row">新增的功能</div>
          <ul className="items">
            {a.newBlocks.map((nb: any) => (
              <li key={nb.ref}>
                <span className="dot planned" /> <b>{nb.name}</b>：{nb.description}
                {nb.files?.length > 0 && <div className="files">{nb.files.join("、")}</div>}
              </li>
            ))}
          </ul>
        </>
      )}
      {(a.indirect ?? []).length > 0 && <div className="hint">間接受影響：{a.indirect.map((id: string) => names.get(id) ?? id).join("、")}</div>}
      {(a.doneWhen ?? []).length > 0 && (
        <>
          <div className="label-row">完成條件</div>
          <ul>
            {a.doneWhen.map((d: string, i: number) => (
              <li key={i}>{d}</li>
            ))}
          </ul>
        </>
      )}
      {(a.warnings ?? []).length > 0 && <div className="warn-box">{a.warnings.join("；")}</div>}

      {questions.map((q) => (
        <QuestionBox key={q.id} q={q} busy={busy} onAnswer={(ans) => act(() => client.answer(q.id, ans))} />
      ))}

      {a.status === "waiting_answers" && (
        <div className="row">
          <button disabled={busy || open.length > 0} onClick={() => act(() => client.replan(cs.id))} title={open.length ? "先回答所有問題" : ""}>
            依回答重新提案
          </button>
          <button disabled={busy} onClick={() => act(() => client.reject(cs.id))}>
            退回
          </button>
        </div>
      )}
      {a.status === "proposed" && (
        <div className="row">
          <button className="primary" disabled={busy} onClick={() => act(() => client.approve(cs.id))}>
            {(a.items ?? []).length > 0 ? "批准並施工" : "批准"}
          </button>
          <button disabled={busy} onClick={() => act(() => client.reject(cs.id))}>
            退回
          </button>
        </div>
      )}
      {building && <BuildProgress events={props.buildEvents} />}
      {(a.status === "built" || a.status === "failed") && <BuildResult result={a.result ?? {}} />}
      {(a.status === "built" || a.status === "failed") && (
        <div className="row">
          {a.status === "built" && (
            <button className="primary" disabled={busy} onClick={() => act(() => client.confirm(cs.id))}>
              確認結果
            </button>
          )}
          {confirmUndo ? (
            <>
              <button className="danger" disabled={busy} onClick={() => act(() => client.undo(cs.id))}>
                確定還原檔案
              </button>
              <button onClick={() => setConfirmUndo(false)}>取消</button>
            </>
          ) : (
            <button disabled={busy} onClick={() => setConfirmUndo(true)} title="把這次施工改到的檔案還原成施工前的樣子">
              撤回這次施工
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function QuestionBox({ q, busy, onAnswer }: { q: FlowNode; busy: boolean; onAnswer: (a: string) => void }) {
  const [custom, setCustom] = useState("");
  const a = q.attrs;
  const kind = a.kind === "gap" ? "積木圖缺少的東西" : a.kind === "promote" ? "記憶" : "需要你決定";
  return (
    <div className={`question ${a.status}`}>
      <div className="hint">
        {kind}
        {q.actor === "claude-code" ? "（施工者提出）" : ""}
      </div>
      <div>{a.text}</div>
      {a.status === "answered" ? (
        <div className="answered">你的回答：{a.answer}</div>
      ) : (
        <>
          <div className="row">
            {(a.options ?? []).map((o: string) => (
              <button key={o} disabled={busy} onClick={() => onAnswer(o)}>
                {o}
              </button>
            ))}
          </div>
          <div className="row">
            <input value={custom} placeholder="或自己輸入" onChange={(e) => setCustom(e.target.value)} />
            <button disabled={busy || !custom.trim()} onClick={() => onAnswer(custom.trim())}>
              回答
            </button>
          </div>
        </>
      )}
    </div>
  );
}

/** A clockwise ring (spec 13.1: construction shows as loading). */
export function Ring({ value, size = 44 }: { value: number; size?: number }) {
  const r = size / 2 - 5;
  const c = 2 * Math.PI * r;
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="ring">
      <circle cx={size / 2} cy={size / 2} r={r} className="track" />
      <circle cx={size / 2} cy={size / 2} r={r} className="fill" strokeDasharray={`${c * value} ${c}`} transform={`rotate(-90 ${size / 2} ${size / 2})`} />
    </svg>
  );
}

function BuildProgress({ events }: { events: ActionEvent[] }) {
  const { value, message } = latestProgress(events);
  const recent = events.filter((e) => e.type === "ToolActionRecorded").slice(-6);
  return (
    <div className="progress">
      <Ring value={value} />
      <div>
        <div>{message ?? "準備施工…"}</div>
        <ul className="actions">
          {recent.map((e) => (
            <li key={e.seq}>
              {e.payload.tool ? <b>{e.payload.tool}</b> : null} {e.payload.summary}
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

function BuildResult({ result }: { result: Record<string, any> }) {
  const outOfScope = Object.entries(result.outOfScope ?? {});
  const tests = result.tests ?? {};
  return (
    <div className="result">
      {result.error && <div className="warn-box">{result.error}</div>}
      <div>
        改了 {(result.changedFiles ?? []).length} 個檔案
        {result.attempts > 1 ? `（施工 ${result.attempts} 次）` : ""}
      </div>
      {(result.changedFiles ?? []).length > 0 && <div className="files">{result.changedFiles.join("、")}</div>}
      {outOfScope.length > 0 && <div className="warn-box">改到範圍外：{outOfScope.map(([f, b]) => `${f}（屬於 ${b}）`).join("、")}</div>}
      {(result.unowned ?? []).length > 0 && <div className="warn-box">沒有歸屬的檔案：{result.unowned.join("、")}</div>}
      {result.adopted > 0 && (
        <div className="hint">已標成 {result.adopted} 個半透明的暫定積木（在「圖紙上沒有的程式碼」裡）；不處理而繼續施工，就會轉成確定。</div>
      )}
      <div>
        測試：
        {!tests.ran ? "沒有找到測試指令" : tests.passed ? "通過" : `沒有通過（${tests.classification === "environment" ? "環境問題" : "實作錯誤"}）`}
      </div>
      {tests.ran && !tests.passed && tests.tail && <pre className="tail">{tests.tail}</pre>}
      {result.drift && result.drift.errors + result.drift.warnings > 0 && (
        <div className="hint">
          積木圖比對：{result.drift.errors} 個錯誤、{result.drift.warnings} 個警告
        </div>
      )}
      {result.summary && <div className="hint">施工者的說明：{result.summary}</div>}
    </div>
  );
}
