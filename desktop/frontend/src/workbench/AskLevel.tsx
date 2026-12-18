import { useEffect, useRef, useState } from "react";
import type { CoreClient, PolicyState } from "../api/client";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// 提問程度 (E10): how much TealPrint asks before it starts a construction.
// Four small circles at the top left; the more are filled, the more it asks.
// Your answers move it (three approvals in a row relax it a step, a refusal
// or an undo tightens it), and every move is told here and in 工程記憶.

export const LEVELS: { key: string; name: string; text: string }[] = [
  { key: "never", name: "不過問", text: "不問也不提示（只有你能設定）" },
  { key: "notify", name: "事後提示", text: "自己開始施工，事後告訴你；可以停止或撤回" },
  { key: "if_major", name: "重大才問", text: "重大或高風險的提案才問你" },
  { key: "always", name: "每次問", text: "每個提案都先等你批准" },
];

export default function AskLevel(props: { client: CoreClient; version: unknown; onOpenSettings: () => void }) {
  const { client } = props;
  const [state, setState] = useState<PolicyState | null>(null);
  const [open, setOpen] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const box = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    client.policy().then(setState).catch(() => {});
  }, [client, props.version]);

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    window.addEventListener("mousedown", close);
    return () => window.removeEventListener("mousedown", close);
  }, [open]);

  const point = state?.points.find((p) => p.key === "changeset");
  if (!point) return null;
  const rank = Math.max(0, LEVELS.findIndex((l) => l.key === point.effective));
  const level = LEVELS[rank];
  const learned = state?.changes.find((c) => c.point === "changeset");

  const choose = (key: string) => {
    setErr(null);
    client
      .setPolicy("changeset", key)
      .then((s) => {
        setState(s);
        setOpen(false);
      })
      .catch((e) => setErr(errorWords(e)));
  };

  return (
    <span className="ask-level" ref={box}>
      <button className={open ? "on" : ""} onClick={() => setOpen((v) => !v)} title={`提問程度：${level.name}（施工前）`}>
        {LEVELS.map((l, i) => (
          <span key={l.key} className={`ask-dot ${i <= rank ? "filled" : ""}`} />
        ))}
      </button>
      {open && (
        <div className="ask-menu">
          <div className="ask-menu-title">提問程度（施工前）</div>
          {LEVELS.map((l, i) => (
            <button key={l.key} className={i === rank ? "current" : ""} disabled={!!point.tightened && l.key !== "always"} onClick={() => choose(l.key)}>
              <span className="ask-dots">
                {LEVELS.map((_, j) => (
                  <span key={j} className={`ask-dot ${j <= i ? "filled" : ""}`} />
                ))}
              </span>
              <span className="ask-name">{l.name}</span>
              <span className="ask-text">{l.text}</span>
            </button>
          ))}
          {point.tightened && <div className="hint">{point.tightened}</div>}
          {learned && (
            <div className="ask-learned">
              {learned.by === "memory" ? "學到的：" : "你設定的："}
              {LEVELS.find((l) => l.key === learned.level)?.name ?? learned.level}（{learned.reason}）
            </div>
          )}
          <div className="hint">你連續 {state?.relaxAfter ?? 3} 次直接同意會放寬一級（最多到事後提示），拒絕或撤回會收緊一級。碰到 Focus 的提案提高一級。</div>
          {err && <ErrorLine text={err} />}
          <button
            className="ask-more"
            onClick={() => {
              setOpen(false);
              props.onOpenSettings();
            }}
          >
            所有確認點與學習紀錄…
          </button>
        </div>
      )}
    </span>
  );
}
