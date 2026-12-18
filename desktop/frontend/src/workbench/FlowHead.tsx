import { useEffect, useRef, useState } from "react";
import type { AIDecision, CoreClient } from "../api/client";
import { DocText } from "./DocRefs";
import { RemoteButton } from "./AgentCommands";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// The head of 施工 (W1, W2): how many constructions are running and how many
// wait on you, the 暢通 switch (the AI decides in your place), and what it
// decided, each with its reason.

const POINT: Record<string, string> = {
  plan: "規劃的問題",
  approve: "開始施工",
  ask: "施工中的提問",
  command: "指令許可",
  result: "確認結果",
};

function when(at: string) {
  const d = new Date(at);
  return new Date().toDateString() === d.toDateString()
    ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : d.toLocaleString([], { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

export default function FlowHead(props: { client: CoreClient; version: unknown; running: number; waiting: number; onOpenSession: (changeSet: string) => void }) {
  const { client } = props;
  const [smooth, setSmooth] = useState<boolean | null>(null);
  const [parallel, setParallel] = useState(1);
  const [decisions, setDecisions] = useState<AIDecision[]>([]);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    client
      .setup()
      .then((s) => {
        setSmooth(!!s.project.smooth);
        setParallel(s.project.parallel || 1);
      })
      .catch(() => {});
    client
      .decisions()
      .then((d) => setDecisions(d ?? []))
      .catch(() => {});
  }, [client, props.version]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    window.addEventListener("mousedown", close);
    return () => window.removeEventListener("mousedown", close);
  }, [open]);

  const toggle = async () => {
    setError(null);
    try {
      const s = await client.updateProject({ smooth: !smooth });
      setSmooth(!!s.project.smooth);
    } catch (e) {
      setError(errorWords(e));
    }
  };
  const changeParallel = async (n: number) => {
    setError(null);
    try {
      const s = await client.updateProject({ parallel: n });
      setParallel(s.project.parallel || 1);
    } catch (e) {
      setError(errorWords(e));
    }
  };

  return (
    <div className="flow-head" ref={box}>
      <span className={`flow-chip run ${props.running ? "" : "zero"}`} title="正在規劃或施工的數量">
        施工中 {props.running}
      </span>
      <span className={`flow-chip wait ${props.waiting ? "" : "zero"}`} title="等你回答或批准的數量">
        等你 {props.waiting}
      </span>
      {decisions.length > 0 && (
        <button className={`flow-chip ai ${open ? "on" : ""}`} onClick={() => setOpen((v) => !v)} title="暢通模式下 AI 替你做的決定與理由">
          AI 決定 {decisions.length}
        </button>
      )}
      <label
        className="parallel-pick"
        title="同時施工的數量。1：一次一個，直接在專案資料夾施工。2 以上：每個施工在自己的工作區（專案的複本）施工，結束時把變更合併回專案；改到同一個積木的不會同時施工，施工期間專案裡同一個檔案也被改了就不合併。每個施工可以在它的對話裡選自己的模型。"
      >
        同時
        <select value={parallel} onChange={(e) => changeParallel(Number(e.target.value))}>
          {[1, 2, 3, 4].map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
        個
      </label>
      <label className={`smooth-switch ${smooth ? "on" : ""}`} title="暢通：規劃的問題、提案批准、施工中的提問、安裝與連網指令、結果確認都交給 AI 判斷，不過問；每個決定都留下紀錄。危險指令仍一律拒絕。">
        <input type="checkbox" checked={!!smooth} disabled={smooth === null} onChange={toggle} />
        <span className="smooth-track">
          <span className="smooth-knob" />
        </span>
        暢通
      </label>
      <RemoteButton className="flow-chip remote" />
      {error && <ErrorLine text={error} />}
      {open && (
        <div className="decision-pop">
          <div className="decision-title">AI 替你做的決定</div>
          <ul>
            {decisions.map((d) => (
              <li key={d.seq} className={d.answer ? "" : "failed"}>
                <div className="decision-line">
                  <span className="decision-point">{POINT[d.point] ?? d.point}</span>
                  <span className="decision-q" title={d.text}>
                    <DocText text={d.text} />
                  </span>
                  <span className="decision-time">{when(d.at)}</span>
                </div>
                <div className="decision-a">
                  {d.answer ? (
                    <>
                      → <b>{d.answer}</b>
                    </>
                  ) : (
                    "沒有決定，留給你"
                  )}
                </div>
                <div className="hint">
                  <DocText text={d.reason} />
                </div>
                {d.changeSet && (
                  <button className="link" onClick={() => (setOpen(false), props.onOpenSession(d.changeSet!))}>
                    看這次施工
                  </button>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
