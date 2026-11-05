import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import type { CheckOut, CoreClient, HandAsk, Require, RunStatus, Stage, Verification } from "../api/client";
import Clamp from "./Clamp";
import { FoldMark, Shut } from "./Shut";
import { IconChat, IconCheck, IconClose, IconInstall, IconLayers, IconList, IconOpen, IconPlay, IconSparkle, IconStop, IconTerminal, IconVerify, IconWindow } from "./Icons";
import { endedInstalls, nextStep, openTarget, shows } from "./prepare";
import { openOutput, openWindow } from "./popup";

// 驗證 (spec 28): the stages — constructions that can be verified — newest
// first, each with the verifications the builder left. One click runs one,
// and what it shows pops out (spec 29): its output in a window of its own, a
// web page in a new browser window, a program's own window, or a console
// window you type into. What it needs is checked first; when something is
// missing the item opens 「準備」, one 「下一步」 at a time. What runs goes
// through the hands rules; when they ask, you answer right here. When a run
// fails, the AI reads its output right away. One that does not pass becomes
// a request with one click; 「問這個驗證」 opens its conversation.

const KIND: Record<Verification["kind"], { icon: ReactNode; text: string; run: string }> = {
  command: { icon: <IconTerminal size={14} />, text: "指令", run: "執行" },
  service: { icon: <IconPlay size={14} />, text: "服務", run: "啟動並打開" },
  app: { icon: <IconWindow size={14} />, text: "程式", run: "啟動" },
  open: { icon: <IconOpen size={14} />, text: "打開", run: "打開" },
  steps: { icon: <IconList size={14} />, text: "步驟", run: "開始" },
};

const STATE: Record<RunStatus["state"], { text: string; tone: string }> = {
  running: { text: "執行中", tone: "run" },
  ready: { text: "已啟動", tone: "run" },
  passed: { text: "通過", tone: "check" },
  failed: { text: "沒有通過", tone: "fail" },
  stopped: { text: "已停止", tone: "" },
  closed: { text: "已關閉", tone: "" },
};

const STAGE_STATUS: Record<string, string> = { built: "施工完成，等你確認", confirmed: "已確認", building: "施工中", undone: "已撤回", failed: "施工沒有成功" };

const CHECK_TEXT: Record<CheckOut["state"], string> = {
  ok: "已經有了",
  missing: "還沒有",
  ask: "檢查要你允許",
  denied: "TealPrint 不能執行這個檢查",
  unchecked: "",
};

const CAUSE: Record<string, string> = {
  missing: "AI 判斷缺少需要的東西",
  bug: "AI 判斷是程式的問題",
  unknown: "AI 看不出原因",
};

/** Confirm a construction or undo it, right where it was verified (the same as in 施工). */
function Decide({ client, stage, onDone }: { client: CoreClient; stage: Stage; onDone: () => void }) {
  const [undoing, setUndoing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const act = async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await f();
      onDone();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
      setUndoing(false);
    }
  };
  return (
    <span className="stage-decide">
      {undoing ? (
        <>
          <button className="vsc-button secondary small" onClick={() => setUndoing(false)}>
            取消
          </button>
          <button className="vsc-button danger small" disabled={busy} onClick={() => act(() => client.undo(stage.changeSet))}>
            確定還原檔案
          </button>
        </>
      ) : (
        <button className="vsc-button secondary small" disabled={busy} onClick={() => setUndoing(true)} title="把這次施工改到的檔案還原成施工前的樣子">
          撤回這次施工
        </button>
      )}
      {stage.status === "built" && !undoing && (
        <button className="vsc-button small" disabled={busy} onClick={() => act(() => client.confirm(stage.changeSet))} title="驗證過了，確認這次施工的結果">
          <IconCheck size={13} /> 確認結果
        </button>
      )}
      {error && <span className="error-text">{error}</span>}
    </span>
  );
}

const live = (r?: RunStatus) => r?.state === "running" || r?.state === "ready";

/** Something to wait on: a run, an install, or the AI reading a failed run. */
const busyItem = (v: Verification) => live(v.run) || !!v.run?.diagnosis?.looking || Object.values(v.installs ?? {}).some(live);

export default function VerifyPage(props: {
  client: CoreClient;
  root: string;
  version: number;
  /** The stage to open first (from a construction's 「驗證」). */
  focus?: string;
  onOpenRelated: (changeSet: string) => void;
  onOpenChat: (verification: string) => void;
  /** A request was made from a verification that did not pass. */
  onRequested: () => void;
}) {
  const { client } = props;
  const [stages, setStages] = useState<Stage[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [opened, setOpened] = useState<Set<string>>(new Set(props.focus ? [props.focus] : []));
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const ac = new AbortController();
    client
      .verifications(ac.signal)
      .then((s) => {
        setStages(s);
        setError(null);
        // The newest stage starts open when none is asked for.
        setOpened((o) => (o.size === 0 && s[0] ? new Set([s[0].changeSet]) : o));
      })
      .catch((e) => !ac.signal.aborted && setError(String(e)));
    return () => ac.abort();
  }, [client, props.version, tick]);
  useEffect(() => {
    if (props.focus) setOpened((o) => new Set([...o, props.focus!]));
  }, [props.focus]);
  // While something runs, installs or is being read, look again every second.
  const running = stages?.some((s) => s.items.some(busyItem));
  useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setTick((x) => x + 1), 1000);
    return () => clearInterval(t);
  }, [running]);

  const toggle = (id: string) =>
    setOpened((o) => {
      const next = new Set(o);
      next.has(id) ? next.delete(id) : next.add(id);
      return next;
    });

  return (
    <div className="verify-page">
      <h1>
        <IconVerify size={20} /> 驗證
      </h1>
      <p className="lead">
        施工完成、可以親自檢查的時候，就是一個階段。每個驗證按一下就執行，結果在彈出的視窗看；缺東西時先帶你一步一步準備。指令照施工者之手的規則，需要時先問你。沒有通過的，AI 會先看輸出，再一鍵變成修正的需求。
      </p>
      {error && <div className="error-line">{error}</div>}
      {!stages && !error && <div className="editor-message">載入驗證…</div>}
      {stages?.length === 0 && (
        <div className="verify-empty">
          還沒有可以驗證的階段。施工者做出可以檢查的東西時（可以跑的指令、可以打開的服務或畫面、自己有視窗的程式、可以照著操作的功能），會在這裡留下驗證方式。
        </div>
      )}
      {stages?.map((s) => {
        const isOpen = opened.has(s.changeSet);
        const runs = s.items.filter((v) => v.run);
        const passed = runs.filter((v) => v.run!.state === "passed").length;
        const failed = runs.filter((v) => v.run!.state === "failed").length;
        return (
          <section key={s.changeSet} className={`stage ${isOpen ? "open" : ""}`}>
            <div className="stage-head" role="button" tabIndex={0} onClick={() => toggle(s.changeSet)} onKeyDown={(e) => e.key === "Enter" && toggle(s.changeSet)}>
              <FoldMark open={isOpen} />
              <span className="stage-goal" title={s.goal}>
                {s.goal}
              </span>
              <span className="hint">
                {s.items.length ? `${s.items.length} 個驗證` : "只有提案寫的驗證方式"}
                {passed ? ` · 通過 ${passed}` : ""}
                {failed ? ` · 沒有通過 ${failed}` : ""}
              </span>
              <span className="stage-status">{STAGE_STATUS[s.status] ?? s.status}</span>
            </div>
            {isOpen && (
              <div className="stage-body">
                <div className="row stage-tools">
                  <button className="link" onClick={() => props.onOpenRelated(s.changeSet)}>
                    <IconLayers size={13} /> 相關積木
                  </button>
                  {(s.status === "built" || s.status === "failed") && <Decide client={client} stage={s} onDone={() => setTick((x) => x + 1)} />}
                </div>
                {s.verifyHow.length > 0 && (
                  <div className="verify-how">
                    <span className="hint">提案寫的驗證方式：</span>
                    <ul>
                      {s.verifyHow.map((h, i) => (
                        <li key={i}>{h}</li>
                      ))}
                    </ul>
                  </div>
                )}
                {s.items.length === 0 && <div className="hint">施工者沒有留下可以一鍵執行的驗證；照上面的方式自己檢查，或在施工對話裡請它補上。</div>}
                {s.items.map((v) => (
                  <VerifyItem key={v.id} v={v} client={client} root={props.root} onChanged={() => setTick((x) => x + 1)} onOpenChat={() => props.onOpenChat(v.id)} onRequested={props.onRequested} />
                ))}
              </div>
            )}
          </section>
        );
      })}
    </div>
  );
}

/** A question of the hands rules, answered right where it was asked. */
function AskBox(props: { ask: HandAsk; what: string; onAnswer: (allow: "once" | "always" | null) => void }) {
  return (
    <div className="verify-ask">
      <div>
        {props.what}要你允許才會執行：<code>{props.ask.command}</code>（{props.ask.reason}）
      </div>
      <div className="row">
        <button className="vsc-button" onClick={() => props.onAnswer("once")}>
          允許這一次
        </button>
        <button className="vsc-button secondary" onClick={() => props.onAnswer("always")}>
          允許，這個專案以後不再問
        </button>
        <button className="vsc-button secondary" onClick={() => props.onAnswer(null)}>
          不允許
        </button>
      </div>
    </div>
  );
}

/** Text with its web addresses as links that open in a new browser window. */
function Linked({ text }: { text: string }) {
  const parts = text.split(/(https?:\/\/[^\s，。、）)]+)/g);
  return (
    <>
      {parts.map((p, i) =>
        /^https?:\/\//.test(p) ? (
          <button key={i} className="link" onClick={() => openWindow(p)}>
            {p}
          </button>
        ) : (
          <Fragment key={i}>{p}</Fragment>
        ),
      )}
    </>
  );
}

/** How an install of one thing is doing. */
function InstallLine({ r }: { r?: RunStatus }) {
  if (!r) return null;
  if (live(r)) return <div className="prep-install run">安裝中：{r.last || "…"}</div>;
  if (r.state === "passed") return <div className="prep-install check">安裝完成</div>;
  return (
    <div className="prep-install fail">
      安裝沒有成功（結束代碼 {r.exit}）：{r.error || r.last || "沒有輸出"}
    </div>
  );
}

/** One thing a verification needs, as checked. */
function NeedLine(props: { c: CheckOut; install?: RunStatus; current: boolean }) {
  const { c } = props;
  const mark = c.state === "ok" ? <IconCheck size={13} /> : c.state === "ask" ? "?" : <IconClose size={13} />;
  const firstLine = (s?: string) => s?.split("\n").find((l) => l.trim()) ?? "";
  return (
    <li className={`prep-line ${c.state} ${props.current ? "current" : ""}`}>
      <span className="prep-mark">{mark}</span>
      <div className="prep-body">
        <div>
          <b>{c.what}</b> <span className="hint">{CHECK_TEXT[c.state]}</span>
          {c.state === "ok" && c.output && <span className="hint"> · {firstLine(c.output)}</span>}
        </div>
        {c.check && (
          <div className="hint">
            檢查：<code>{c.check}</code>
          </div>
        )}
        {c.state === "denied" && c.reason && <div className="hint">（{c.reason}）</div>}
        {c.state !== "ok" && c.install && (
          <div className="hint">
            安裝：<code>{c.install}</code>
          </div>
        )}
        {c.state !== "ok" && c.how && (
          <div className="prep-how">
            自己安裝：<Linked text={c.how} />
          </div>
        )}
        <InstallLine r={props.install} />
      </div>
    </li>
  );
}

function VerifyItem(props: { v: Verification; client: CoreClient; root: string; onChanged: () => void; onOpenChat: () => void; onRequested: () => void }) {
  const { v, client } = props;
  const [ask, setAsk] = useState<HandAsk | null>(null);
  const [checks, setChecks] = useState<CheckOut[] | null>(null);
  const [needAsk, setNeedAsk] = useState<{ index: number; purpose: "check" | "install"; ask: HandAsk } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [steps, setSteps] = useState<("" | "ok" | "bad")[] | null>(null);
  const [failing, setFailing] = useState(false);
  const [note, setNote] = useState("");
  const [sent, setSent] = useState(false);
  const opened = useRef<string>("");
  const seen = useRef(v.installs);
  const run = v.run;
  const k = KIND[v.kind];
  const target = v.open ? openTarget(v.open, props.root) : "";
  const diagnosis = run?.state === "failed" ? run.diagnosis : undefined;
  const base = v.requires?.length ?? 0; // the AI's suggestions come after the builder's

  // A service is opened once it is up (once per run), in a new browser window.
  useEffect(() => {
    if (v.kind === "service" && target && run?.state === "ready" && opened.current !== run.started) {
      opened.current = run.started;
      openWindow(target);
    }
  }, [run?.state, run?.started]);
  // An install that ended: check that thing again.
  useEffect(() => {
    const ended = endedInstalls(seen.current, v.installs);
    seen.current = v.installs;
    for (const i of ended) if (checks?.some((c) => c.index === i)) recheck(i);
  }, [v.installs]);

  const act = async (f: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await f();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };
  const start = (allow?: "once" | "always", skipChecks?: boolean) =>
    act(async () => {
      const r = await client.runVerification(v.id, allow, skipChecks);
      if (r.prepare) {
        setChecks(r.prepare);
        setAsk(null);
      } else if (r.ask) {
        setAsk(r.ask);
      } else {
        setAsk(null);
        setChecks(null);
        setNeedAsk(null);
        setSent(false);
        if (r.open && target) openWindow(target);
        // What it shows pops out; a service's page once it is up, a program's own window by itself.
        if (r.started && shows(v) === "output") openOutput(client.projectId, v.id, v.title);
      }
      props.onChanged();
    });
  const recheck = (i: number, allow?: "once" | "always") =>
    act(async () => {
      const r = await client.checkRequire(v.id, i, allow);
      if (r.ask) setNeedAsk({ index: i, purpose: "check", ask: r.ask });
      else if (r.check) {
        setNeedAsk(null);
        setChecks((cs) => cs && cs.map((c) => (c.index === i ? r.check! : c)));
      }
    });
  const install = (i: number, allow?: "once" | "always") =>
    act(async () => {
      const r = await client.installRequire(v.id, i, allow);
      if (r.ask) setNeedAsk({ index: i, purpose: "install", ask: r.ask });
      else {
        setNeedAsk(null);
        props.onChanged();
      }
    });
  const stop = () => act(async () => void (await client.stopVerification(v.id))).then(props.onChanged);
  const fail = () =>
    act(async () => {
      const bad = (steps ?? []).flatMap((s, i) => (s === "bad" ? [i] : []));
      await client.failVerification(v.id, note.trim(), bad);
      setFailing(false);
      setNote("");
      setSent(true);
      props.onRequested();
    });

  const stepsBad = steps?.some((s) => s === "bad");
  const canFail = run !== undefined || v.kind === "steps" || v.kind === "open";
  const state = run ? STATE[run.state] : null;
  const step = checks ? nextStep(checks, v.installs) : null;
  const stepNeed = step && step.kind !== "run" ? checks!.find((c) => c.index === step.index) : undefined;

  return (
    <div className={`verify-item ${run?.state ?? ""}`}>
      <div className="verify-line">
        <span className="verify-kind" title={k.text + (v.interactive ? "（在命令列視窗互動）" : "")}>
          {k.icon}
        </span>
        <span className="verify-title" title={v.title}>
          {v.title}
        </span>
        {state && <span className={`cs-chip state ${state.tone}`}>{state.text}</span>}
        <span className="verify-actions">
          {v.kind === "steps" ? (
            !steps && (
              <button className="vsc-button" onClick={() => setSteps(v.steps!.map(() => ""))}>
                <IconList size={13} /> {k.run}
              </button>
            )
          ) : live(run) ? (
            <button className="vsc-button secondary" onClick={stop}>
              <IconStop size={13} /> 停止
            </button>
          ) : (
            <button className="vsc-button" disabled={busy} onClick={() => start()} title={v.command ?? v.open}>
              {v.kind === "open" ? <IconOpen size={13} /> : <IconPlay size={13} />} {run ? "再執行一次" : k.run}
            </button>
          )}
          {v.open && v.kind !== "open" && (
            <button className="vsc-button secondary" onClick={() => openWindow(target)} title={`在瀏覽器的新視窗打開 ${v.open}`}>
              <IconOpen size={13} /> 打開
            </button>
          )}
          <button className="vsc-button secondary" onClick={props.onOpenChat} title="問這個驗證：怎麼執行、去哪裡看、背後的實現原理">
            <IconChat size={13} /> 問這個驗證
          </button>
        </span>
      </div>
      <div className="verify-where">
        <span className="hint">去哪裡看：</span>
        {v.where}
        {v.open && <span className="verify-open"> · {v.open}</span>}
        {v.interactive && <span className="verify-open"> · 在命令列視窗裡互動</span>}
      </div>
      {v.command && (
        <div className="verify-command" title="這個驗證執行的指令">
          <code>{v.command}</code>
        </div>
      )}
      {v.principle && (
        <div className="verify-principle">
          <Clamp text={v.principle} prefix="原理：" />
        </div>
      )}
      {checks && step && (
        <div className="verify-prep expand-box">
          <div className="expand-head">
            <Shut
              onClick={() => {
                setChecks(null);
                setNeedAsk(null);
              }}
            />
            準備：執行前需要的東西
          </div>
          <ol className="prep-list">
            {checks.map((c) => (
              <NeedLine key={c.index} c={c} install={v.installs?.[c.index]} current={step.kind !== "run" && step.index === c.index} />
            ))}
          </ol>
          {needAsk && (
            <AskBox
              ask={needAsk.ask}
              what={needAsk.purpose === "check" ? "這個檢查" : "這個安裝"}
              onAnswer={(a) => (a ? (needAsk.purpose === "check" ? recheck(needAsk.index, a) : install(needAsk.index, a)) : setNeedAsk(null))}
            />
          )}
          <div className="row prep-next">
            {step.kind === "run" && (
              <button className="vsc-button" disabled={busy} onClick={() => start()}>
                <IconPlay size={13} /> 下一步：{k.run}
              </button>
            )}
            {step.kind === "install" && (
              <button className="vsc-button" disabled={busy || !!needAsk} onClick={() => install(step.index)} title={stepNeed?.install}>
                <IconInstall size={13} /> 下一步：安裝「{stepNeed?.what}」
              </button>
            )}
            {step.kind === "installing" && (
              <button className="vsc-button" disabled>
                安裝「{stepNeed?.what}」中…
              </button>
            )}
            {step.kind === "allow-check" && (
              <button className="vsc-button" disabled={busy || !!needAsk} onClick={() => recheck(step.index)}>
                下一步：檢查「{stepNeed?.what}」
              </button>
            )}
            {step.kind === "manual" && (
              <button className="vsc-button" disabled={busy} onClick={() => recheck(step.index)}>
                我裝好「{stepNeed?.what}」了，再檢查
              </button>
            )}
            <span className="hint">{step.kind === "run" ? "需要的東西都有了。" : `還差 ${checks.filter((c) => c.state !== "ok" && c.state !== "unchecked").length} 項。`}</span>
            <button className="link" disabled={busy} onClick={() => start(undefined, true)}>
              略過檢查，直接{k.run}
            </button>
          </div>
        </div>
      )}
      {ask && <AskBox ask={ask} what="這個指令" onAnswer={(a) => (a ? start(a) : setAsk(null))} />}
      {run && (
        <div className="verify-run">
          <button
            className="expand-line"
            disabled={run.console}
            onClick={() => openOutput(client.projectId, v.id, v.title)}
            title={run.console ? "輸出在另開的命令列視窗" : "在獨立視窗看完整輸出"}
          >
            <IconTerminal size={12} />
            <span className="verify-last">{run.console ? (live(run) ? "在另開的命令列視窗裡執行，到那個視窗操作" : "在命令列視窗裡執行過，輸出在那個視窗") : run.error || run.last || (live(run) ? "執行中…" : "（沒有輸出）")}</span>
            {run.ended && run.state !== "stopped" && <span className="hint">結束代碼 {run.exit}</span>}
          </button>
        </div>
      )}
      {diagnosis && (
        <div className={`verify-diagnosis ${diagnosis.cause ?? ""}`}>
          {diagnosis.looking ? (
            <div className="hint">
              <IconSparkle size={13} /> AI 正在看輸出，判斷沒有通過的原因…
            </div>
          ) : diagnosis.error ? (
            <div className="hint">{diagnosis.error}</div>
          ) : (
            <>
              <div>
                <IconSparkle size={13} /> <b>{CAUSE[diagnosis.cause ?? "unknown"]}</b>
                {diagnosis.summary ? `：${diagnosis.summary}` : ""}
              </div>
              {diagnosis.cause === "missing" &&
                (diagnosis.missing ?? []).map((m: Require, j) => {
                  const i = base + j;
                  const r = v.installs?.[i];
                  return (
                    <div key={i} className="prep-line ai">
                      <span className="prep-mark"><IconClose size={12} /></span>
                      <div className="prep-body">
                        <div>
                          <b>{m.what}</b>
                        </div>
                        {m.install && (
                          <div className="hint">
                            安裝：<code>{m.install}</code>
                          </div>
                        )}
                        {m.how && (
                          <div className="prep-how">
                            自己安裝：<Linked text={m.how} />
                          </div>
                        )}
                        <InstallLine r={r} />
                        {m.install && !live(r) && r?.state !== "passed" && (
                          <div className="row">
                            <button className="vsc-button" disabled={busy || !!needAsk} onClick={() => install(i)}>
                              <IconInstall size={13} /> 安裝「{m.what}」
                            </button>
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}
              {needAsk && needAsk.index >= base && !checks && (
                <AskBox ask={needAsk.ask} what="這個安裝" onAnswer={(a) => (a ? install(needAsk.index, a) : setNeedAsk(null))} />
              )}
              <div className="hint">
                {diagnosis.cause === "missing" ? "裝好之後按「再執行一次」。" : diagnosis.cause === "bug" ? "要修的話，按下面的「變成修正需求…」。" : "可以「問這個驗證」，或把它變成修正需求。"}
              </div>
            </>
          )}
        </div>
      )}
      {steps && (
        <div className="verify-steps expand-box">
          <div className="expand-head">
            <Shut onClick={() => setSteps(null)} />
            照著做，每一步勾通過或不通過
          </div>
          {v.open && (
            <div className="row">
              <button className="vsc-button secondary" onClick={() => openWindow(target)}>
                <IconOpen size={13} /> 先打開 {v.open}
              </button>
            </div>
          )}
          <ol>
            {v.steps!.map((st, i) => (
              <li key={i} className={steps[i]}>
                <div className="step-do">{st.do}</div>
                {st.expect && <div className="hint">應該看到：{st.expect}</div>}
                <div className="row">
                  <button className={`vsc-button ${steps[i] === "ok" ? "" : "secondary"}`} onClick={() => setSteps(steps.map((x, j) => (j === i ? "ok" : x)))}>
                    通過
                  </button>
                  <button className={`vsc-button ${steps[i] === "bad" ? "danger" : "secondary"}`} onClick={() => setSteps(steps.map((x, j) => (j === i ? "bad" : x)))}>
                    不通過
                  </button>
                </div>
              </li>
            ))}
          </ol>
          {steps.every((s) => s === "ok") && <div className="verify-passed">每一步都通過了。</div>}
        </div>
      )}
      {canFail && !failing && !sent && (
        <div className="row verify-fail-row">
          <button className={`vsc-button ${run?.state === "failed" || stepsBad ? "" : "secondary"}`} onClick={() => setFailing(true)}>
            {run?.state === "failed" || stepsBad ? "變成修正需求…" : "不通過…"}
          </button>
        </div>
      )}
      {failing && (
        <div className="verify-fail">
          <textarea rows={2} value={note} autoFocus placeholder="哪裡不對？例如：轉完六面同色沒有顯示完成（可以不寫）" onChange={(e) => setNote(e.target.value)} />
          <div className="row">
            <span className="hint">會帶著這個驗證、它的施工與最後的輸出，變成一個修正的需求。</span>
            <button className="vsc-button secondary" onClick={() => setFailing(false)}>
              取消
            </button>
            <button className="vsc-button" disabled={busy} onClick={fail}>
              送出修正需求
            </button>
          </div>
        </div>
      )}
      {sent && <div className="hint">已變成修正需求，左邊「施工」看得到規劃進度。</div>}
      {error && <div className="error-line">{error}</div>}
    </div>
  );
}
