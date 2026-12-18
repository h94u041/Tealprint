import { useEffect, useState } from "react";
import type { CoreClient, RollbackPlan, RollbackResult } from "../api/client";
import { errorWords } from "./errors";
import { notify } from "./noticestore";
import { pressed } from "./useAction";

// Rolling back one block (spec 8): first what it involves — its changes,
// the ones other features also contain, the same batches' changes to other
// blocks, the blocks built on it — then directly or by the AI.

const OP: Record<string, string> = { add: "新增", modify: "修改", delete: "刪除", install: "安裝", uninstall: "卸載", command: "指令", baseline: "接受現況" };

export default function RollbackBlock(props: { client: CoreClient; blockId: string; version?: number; onRequest: () => void }) {
  const { client, blockId } = props;
  const [plan, setPlan] = useState<RollbackPlan | null>(null);
  const [shared, setShared] = useState(false);
  const [batch, setBatch] = useState(false);
  const [aware, setAware] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<RollbackResult | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = () =>
    client
      .rollbackPlan(blockId)
      .then(setPlan)
      .catch((e) => setError(errorWords(e)));
  useEffect(() => {
    setResult(null);
    load();
  }, [blockId, props.version]);

  if (!plan) return <div className="hint">{error ?? "載入…"}</div>;
  if (plan.marks.length === 0) return <div className="hint">這個積木沒有可以回滾的施工標記。</div>;
  const ready = plan.dependents.length === 0 || aware;

  const run = async (mode: "direct" | "ai") => {
    setBusy(true);
    setError(null);
    try {
      if (mode === "ai") {
        await pressed(() => client.rollback(blockId, { mode, shared, batch }));
        notify({ tone: "ok", text: "已交給 AI 回滾這個積木，在「施工」看得到進度。" });
        props.onRequest();
      } else {
        setResult((await pressed(() => client.rollback(blockId, { mode, shared, batch }))) as RollbackResult);
        load();
      }
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rollback">
      <div className="hint">回滾會撤回標記到「{plan.name}」（含內部功能）的改動：</div>
      <ul className="rollback-marks">
        {plan.marks.map((m) => (
          <li key={m.seq} className={m.shared && !shared ? "kept" : ""}>
            <span className={`op ${m.op}`}>{OP[m.op] ?? m.op}</span> {m.label}
            {m.shared && <span className="chip warn">也被其他積木包含</span>}
            {!m.automatic && <span className="chip muted">要交給 AI</span>}
          </li>
        ))}
      </ul>
      {plan.marks.some((m) => m.shared) && (
        <label className="check">
          <input type="checkbox" checked={shared} onChange={(e) => setShared(e.target.checked)} /> 也撤回被其他積木包含的改動
        </label>
      )}
      {plan.batchMarks.length > 0 && (
        <label className="check">
          <input type="checkbox" checked={batch} onChange={(e) => setBatch(e.target.checked)} /> 同一批次施工的其他積木的改動也一起回滾（{plan.batchMarks.length} 個）
        </label>
      )}
      {plan.dependents.length > 0 && (
        <label className="check warn-text">
          <input type="checkbox" checked={aware} onChange={(e) => setAware(e.target.checked)} /> 我知道 {plan.dependents.join("、")} 依賴這個積木，回滾後可能受影響
        </label>
      )}
      <div className="row">
        <button className="danger" disabled={busy || !ready} onClick={() => run("direct")} title="把每個改動的差異反過來套用：只撤這幾段，同檔案裡其他改動保留；對不上的列出來">
          直接回滾
        </button>
        <button disabled={busy || !ready} onClick={() => run("ai")} title="產生鎖定在這個積木的施工：AI 判斷怎麼撤，超出範圍照規則處理（按下就是批准）">
          交給 AI 回滾
        </button>
      </div>
      {error && <div className="warn-box">{error}</div>}
      {result && (
        <div className="notice-box">
          撤回了 {result.reverted} 個改動。
          {result.conflicts.length > 0 && (
            <>
              {" "}
              {result.conflicts.length} 個沒有直接撤回：
              <ul>
                {result.conflicts.map((c) => (
                  <li key={c.seq}>
                    {c.label}：{c.reason}
                  </li>
                ))}
              </ul>
              <button disabled={busy} onClick={() => run("ai")}>
                把剩下的交給 AI
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}
