import { Fragment, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import type { ButtonList, ButtonSpec, CheckOut, CoreClient, HandAsk, PortBusy, PortChoice, Require, RunStatus, Stage, Verification } from "../api/client";
import AddButton from "./AddButton";
import { errorWords, notPassed } from "./buttons";
import type { Place } from "./place";
import Results, { type ResultSource } from "./Results";
import { forBlock, openAtFirst, sameButtons, stageWith } from "./verifyview";
import ReviewBox from "./ReviewBox";
import { FoldMark, Shut } from "./Shut";
import { IconChat, IconCheck, IconClose, IconInfo, IconInstall, IconLayers, IconList, IconOpen, IconPlay, IconQuestion, IconSparkle, IconStop, IconTerminal, IconVerify, IconWindow } from "./Icons";
import { endedInstalls, nextStep } from "./prepare";
import { openOutput, openWindow } from "./popup";
import { AskBox, PortQuestion } from "./RunAsk";
import { ButtonHost } from "./TextButton";
import Trouble, { useTrouble } from "./Trouble";
import { troubleLit } from "./troubleview";
import ErrorLine from "./ErrorLine";
import { useFacts, useLead } from "./Facts";
import { notify } from "./noticestore";
import { useAction, type ActionOptions } from "./useAction";

// 驗證: where the results of a project are looked at, whatever it makes and whoever
// offered them: what a construction left, what you asked to see, the buttons you
// kept, and whatever else runs. One click runs one and its result stays right here
// (Results.tsx knows how); only a program with a window of its own, or a console you
// type into, is elsewhere. What it needs is checked first; when something is missing
// the item opens 「準備」, one 「下一步」 at a time. What runs goes through the hands
// rules; when they ask, you answer right here. When a construction's run fails, the
// AI reads its output right away. One that does not pass becomes a request with one
// click; 「問這個驗證」 opens its conversation.

const KIND: Record<Verification["kind"], { icon: ReactNode; text: string; run: string }> = {
  command: { icon: <IconTerminal size={14} />, text: "指令", run: "執行" },
  service: { icon: <IconPlay size={14} />, text: "服務", run: "啟動" },
  app: { icon: <IconWindow size={14} />, text: "程式", run: "開啟" },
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

const STAGE_STATUS: Record<string, string> = { built: "施工完成，等你接受", confirmed: "已確認", building: "施工中", undone: "已撤回", failed: "施工沒有成功" };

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
  // U4: answers at once; the corner says what became of the construction, or why not.
  const action = useAction();
  const busy = action.busy !== null;
  const act = (key: string, f: () => Promise<unknown>, ok: string) =>
    action.run(key, f, { ok }).then((done) => {
      setUndoing(false);
      if (done) onDone();
    });
  return (
    <span className="stage-decide">
      {undoing ? (
        <>
          <button className="vsc-button secondary small" disabled={busy} onClick={() => setUndoing(false)}>
            取消
          </button>
          <button
            className={`vsc-button danger small ${action.state("undo").className}`}
            disabled={busy}
            aria-busy={action.isBusy("undo")}
            onClick={() => act("undo", () => client.undo(stage.changeSet!), stage.candidate ? "已丟棄這次施工。" : "已把這次施工改到的檔案還原。")}
          >
            {action.isBusy("undo") ? "處理中…" : stage.candidate ? "確定丟棄" : "確定還原檔案"}
          </button>
        </>
      ) : (
        <button className="vsc-button secondary small" disabled={busy} onClick={() => setUndoing(true)} title={stage.candidate ? "這次施工還沒有進專案，丟掉就沒了" : "把這次施工改到的檔案還原成施工前的樣子"}>
          {stage.candidate ? "丟棄這次施工" : "撤回這次施工"}
        </button>
      )}
      {(stage.status === "built" || (stage.status === "failed" && stage.candidate && stage.hasResult)) && !undoing && (
        <button
          className={`vsc-button small ${action.state("confirm").className}`}
          disabled={busy}
          aria-busy={action.isBusy("confirm")}
          onClick={() => act("confirm", () => client.confirm(stage.changeSet!), stage.candidate ? "已接受，這次施工合併進專案了。" : "已確認這次施工的結果。")}
          title="驗證過了，確認這次施工的結果"
        >
          <IconCheck size={13} /> {action.isBusy("confirm") ? "處理中…" : stage.status === "failed" ? "還是接受" : stage.candidate ? "接受，合併進專案" : "確認結果"}
        </button>
      )}
    </span>
  );
}

const live = (r?: RunStatus) => r?.state === "running" || r?.state === "ready";

/** Something to wait on: a run, an install, or the AI reading a failed run. */
const busyItem = (v: Verification) => live(v.run) || !!v.run?.diagnosis?.looking || Object.values(v.installs ?? {}).some(live);

/** Where the page was asked to open. Every request counts, even for the same place. */
export type VerifyFocus = { id?: string; block?: string; pressed?: boolean; start?: boolean; n: number };

type RunReply = { started?: boolean; ask?: HandAsk; prepare?: CheckOut[]; open?: boolean; shown?: boolean; busy?: PortBusy };

/** How anything on this page is run: who offered it stays behind this. */
interface Runner {
  start(o: { allow?: "once" | "always"; skipChecks?: boolean; port?: PortChoice; restart?: boolean }): Promise<RunReply>;
  stop(): Promise<unknown>;
  output(): Promise<Partial<RunStatus>>;
  focus(): Promise<boolean>;
  fail(note: string, steps: number[]): Promise<unknown>;
}

function buttonOf(v: Verification): ButtonSpec {
  return {
    kind: v.kind,
    title: v.title,
    ...(v.command ? { command: v.command } : {}),
    ...(v.open ? { open: v.open } : {}),
    ...(v.dir ? { dir: v.dir } : {}),
    ...(v.where ? { where: v.where } : {}),
    ...(v.steps?.length ? { steps: v.steps } : {}),
  };
}

function runnerOf(client: CoreClient, v: Verification): Runner {
  if (v.source) {
    const spec = buttonOf(v);
    return {
      start: ({ allow, port, restart }) => client.pressButton(spec, { ...(allow ? { allow } : {}), ...(port ? { port } : {}), ...(restart ? { restart } : {}) }),
      stop: () => client.stopButton(v.id),
      output: () => client.buttonOutput(v.id),
      focus: () => client.focusButton(v.id),
      fail: async (note, steps) => {
        const run = await client.buttonOutput(v.id);
        await client.request(notPassed(spec, run, note, steps), v.blocks?.length ? v.blocks : undefined);
      },
    };
  }
  return {
    start: ({ allow, skipChecks, port, restart }) => client.runVerification(v.id, allow, skipChecks, port, restart),
    stop: () => client.stopVerification(v.id),
    output: () => client.verificationRun(v.id),
    focus: () => client.focusVerification(v.id),
    fail: (note, steps) => client.failVerification(v.id, note, steps),
  };
}

/** Saying what you want to see. Without any words the AI works out how to show the result. */
function AskVerify(props: { client: CoreClient; block?: string; blockName?: string; onSent: (id: string) => void }) {
  const { client, block, blockName } = props;
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const action = useAction();
  const busy = action.isBusy("send");
  const send = () => {
    setError(null);
    return action.run(
      "send",
      async () => {
        const said = text.trim() || (block ? `我要驗證「${blockName ?? "這個積木"}」這個積木的實作成果，讓我看結果` : "我要驗證這個專案的實作成果，讓我看結果");
        const r = await client.requestVerify(said, block ? [block] : undefined);
        setText("");
        props.onSent(r.request);
      },
      { ok: "已提出驗證，AI 正在找怎麼驗證，找到後會列在下面。", onError: setError },
    );
  };
  return (
    <div className="verify-ask-box">
      <input
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => e.key === "Enter" && !busy && send()}
        aria-label="提出驗證"
        placeholder={block ? `想看「${blockName ?? "這個積木"}」的什麼？不寫就由 AI 找出怎麼驗證它` : "想看什麼？例如：開網站給我測試、跑測試、看報表。不寫就由 AI 找出怎麼驗證"}
      />
      <button className={`vsc-button ${action.state("send").className}`} disabled={busy} aria-busy={busy} onClick={send}>
        {busy ? "送出中…" : "提出驗證"}
      </button>
      {error && <ErrorLine text={error} />}
    </div>
  );
}

/** What became of something you asked to see, while it has nothing to press. */
const ASKED: Record<string, { chip: string; say: string }> = {
  planning: { chip: "AI 正在找", say: "AI 正在找怎麼驗證，找到之後會列在這裡。" },
  waiting_answers: { chip: "等你回答", say: "AI 要先問你才知道怎麼驗證：" },
  proposed: { chip: "AI 提了施工", say: "AI 認為要先施工才有東西可以看：" },
  approved: { chip: "準備施工", say: "這個驗證要先施工，已經批准：" },
  building: { chip: "施工中", say: "這個驗證要先施工，正在施工：" },
  failed: { chip: "沒有成功", say: "AI 沒有找出怎麼驗證：" },
  answered: { chip: "AI 的回覆", say: "" },
};

/** What became of something you asked to see, and what you can do about it. */
function Asked(props: { stage: Stage; client: CoreClient; onChanged: () => void; onAnswer: (changeSet: string) => void; onWork: () => void }) {
  const { stage: s, client } = props;
  const [error, setError] = useState<string | null>(null);
  const action = useAction();
  const busy = action.busy !== null;
  const act = (key: string, f: () => Promise<unknown>, ok: string) => {
    setError(null);
    return action.run(key, f, { ok, onError: setError }).then((done) => done && props.onChanged());
  };
  const words = ASKED[s.status];
  return (
    <div className="verify-asked">
      <div>
        {words?.say && <span className={s.status === "planning" ? "hint" : ""}>{words.say}</span>}
        {s.reply && <span className="verify-asked-reply"> {s.reply}</span>}
      </div>
      <div className="row">
        {s.status === "planning" && (
          <>
            <button className="text-button-link" onClick={props.onWork} title="在「施工」看 AI 正在做什麼">
              看進度
            </button>
            <button className={`text-button-link ${action.state("cancel").className}`} disabled={busy} onClick={() => act("cancel", () => client.cancelRequest(s.id), "已取消這個驗證。")}>
              {action.isBusy("cancel") ? "取消中…" : "取消"}
            </button>
          </>
        )}
        {s.status === "waiting_answers" && (
          <button className="vsc-button small" onClick={() => props.onAnswer(s.changeSet!)}>
            回答問題
          </button>
        )}
        {(s.status === "proposed" || s.status === "approved" || s.status === "building") && (
          <button className="vsc-button secondary small" onClick={props.onWork}>
            到施工看
          </button>
        )}
        {s.status === "failed" && (
          <button className={`vsc-button small ${action.state("retry").className}`} disabled={busy} aria-busy={action.isBusy("retry")} onClick={() => act("retry", () => client.retryRequest(s.id), "已重新交給 AI 找怎麼驗證。")}>
            {action.isBusy("retry") ? "處理中…" : "再試一次"}
          </button>
        )}
        {s.status === "failed" && (
          <Trouble kind="request" id={s.id} lit={troubleLit({ kind: "request", status: s.status })} retry={() => client.retryRequest(s.id)} onChanged={props.onChanged} />
        )}
      </div>
      {error && <ErrorLine text={error} />}
    </div>
  );
}

export default function VerifyPage(props: {
  client: CoreClient;
  root: string;
  version: number;
  /** Where to open. */
  focus?: VerifyFocus;
  names?: Map<string, string>;
  onGo?: (p: Place) => void;
  onOpenRelated: (changeSet: string) => void;
  onOpenChat: (verification: string) => void;
  /** The questions of a proposal. */
  onAnswer: (changeSet: string) => void;
  /** A request was made from a verification that did not pass. */
  onRequested: () => void;
}) {
  const { client } = props;
  const focus = props.focus;
  const [stages, setStages] = useState<Stage[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [opened, setOpened] = useState<Set<string>>(new Set());
  const [tick, setTick] = useState(0);
  const [buttons, setButtons] = useState<ButtonList | null>(null);
  const [adding, setAdding] = useState(false);
  // Removing what you asked to see from this page (U4: answers at once, the corner says so).
  const drop = useAction();
  const first = useRef(true);
  const handled = useRef(0);
  const [block, setBlock] = useState(focus?.block);
  useEffect(() => {
    if (focus?.block) setBlock(focus.block);
    else if (!focus?.id) setBlock(undefined);
  }, [focus?.n]);

  useEffect(() => {
    const ac = new AbortController();
    client
      .verifications(ac.signal)
      .then((s) => {
        setStages(s);
        setError(null);
        if (first.current) {
          first.current = false;
          setOpened((o) => new Set([...o, ...openAtFirst(s)]));
        }
      })
      .catch((e) => !ac.signal.aborted && setError(errorWords(e)));
    return () => ac.abort();
  }, [client, props.version, tick, focus?.n]);
  // The buttons' list changes only by what is kept or removed (events), not by the
  // every-second look while something runs.
  const [buttonsTick, setButtonsTick] = useState(0);
  useEffect(() => {
    const ac = new AbortController();
    client.buttons(ac.signal).then(setButtons, () => {});
    return () => ac.abort();
  }, [client, props.version, buttonsTick]);

  // Asked to open at something: show it, once it is there.
  useEffect(() => {
    if (!stages || !focus?.id || handled.current === focus.n) return;
    const s = stageWith(stages, focus.id);
    if (!s) return;
    handled.current = focus.n;
    // What you asked about a block stays with that block; anything else lifts the filter.
    setBlock((was) => (was && !stageWith(forBlock(stages, was), focus.id!) ? undefined : was));
    setOpened((o) => new Set([...o, s.id]));
    const at = `verify-${focus.id}`;
    requestAnimationFrame(() => document.getElementById(at)?.scrollIntoView({ block: "start" }));
  }, [stages, focus?.n, focus?.id]);

  // While something runs, installs or is being read, look again every second.
  const running = stages?.some((s) => s.review?.status === "running" || s.items.some(busyItem));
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
  // The same button's earlier ways, unfolded under it (U2).
  const [olderOpen, setOlderOpen] = useState<Set<string>>(new Set());
  const toggleOlder = (id: string) =>
    setOlderOpen((o) => {
      const next = new Set(o);
      next.has(id) ? next.delete(id) : next.add(id);
      return next;
    });

  // The status bar counts what runs: it hears as soon as that changes here.
  const host = useContext(ButtonHost);
  const runs = stages?.reduce((n, s) => n + s.items.filter((v) => live(v.run)).length, 0);
  useEffect(() => {
    if (runs !== undefined) host?.changed();
  }, [runs]);

  const refresh = () => {
    setTick((x) => x + 1);
    setButtonsTick((x) => x + 1);
  };
  const setAutoPort = async (on: boolean) => {
    try {
      await client.updateProject({ autoPort: on });
      refresh();
    } catch (e) {
      setError(errorWords(e));
    }
  };
  const blockName = block ? props.names?.get(block) : undefined;
  const shown = stages && block ? forBlock(stages, block) : stages;
  // U3: the lead is behind an ⓘ beside the title.
  const lead = useLead(
    "專案的實作成果都在這一頁看：網頁、指令的輸出、產生的檔案、文件。按下去由 TealPrint 程式自己執行與管理，不經過 AI，照手的規則決定要不要先問你。TealPrint 關閉時，在跑的一起停止；當掉不會自己重新啟動，會顯示在這裡。",
    "這一頁是什麼",
  );

  return (
    <div className="verify-page">
      <h1>
        <IconVerify size={20} /> 驗證 {lead.icons}
      </h1>
      {lead.texts}
      <AskVerify
        client={client}
        block={block}
        blockName={blockName}
        onSent={(id) => {
          setOpened((o) => new Set([...o, id]));
          refresh();
        }}
      />
      <div className="verify-tools">
        <button className="vsc-button secondary small" onClick={() => setAdding((v) => !v)}>
          新增按鍵
        </button>
        {buttons && (
          <button className="text-button-link" onClick={() => props.onGo?.({ kind: "doc", path: buttons.doc })} title={buttons.doc}>
            打開按鍵文檔
          </button>
        )}
        {buttons && (
          <label className="verify-auto" title="取消之後，埠被占用時會再問你">
            <input type="checkbox" checked={buttons.autoPort} onChange={(e) => setAutoPort(e.target.checked)} aria-label="埠被占用時不要問" />
            埠被占用時不要問，直接找空的埠
          </label>
        )}
      </div>
      {adding && <AddButton client={client} onAdded={refresh} onClose={() => setAdding(false)} />}
      {block && (
        <div className="verify-only">
          只列積木「{blockName ?? block}」的驗證。
          <button className="text-button-link" onClick={() => setBlock(undefined)}>
            看全部
          </button>
        </div>
      )}
      {error && <ErrorLine text={error} />}
      {!stages && !error && <div className="editor-message">載入驗證…</div>}
      {shown?.length === 0 && (
        <div className="verify-empty">
          {block
            ? "這個積木還沒有可以看的成果。按上面的「提出驗證」，AI 會找出怎麼驗證它。"
            : "還沒有可以看的成果。按上面的「提出驗證」，AI 會找出怎麼看這個專案的實作成果；施工者做出可以檢查的東西時，也會在這裡留下驗證方式。"}
        </div>
      )}
      {shown?.map((s) => {
        const isOpen = opened.has(s.id);
        const runs = s.items.filter((v) => v.run);
        const passed = runs.filter((v) => v.run!.state === "passed").length;
        const failed = runs.filter((v) => v.run!.state === "failed").length;
        const status = s.source === "changeSet" ? STAGE_STATUS[s.status] ?? s.status : s.source === "request" ? (s.items.length ? "你提出的" : ASKED[s.status]?.chip) : undefined;
        const asking = s.source === "request" && s.items.length === 0;
        return (
          <section key={s.id} id={`verify-${s.id}`} className={`stage ${isOpen ? "open" : ""}`}>
            <div className="stage-head" role="button" tabIndex={0} onClick={() => toggle(s.id)} onKeyDown={(e) => e.key === "Enter" && toggle(s.id)}>
              <FoldMark open={isOpen} />
              <span className="stage-goal" title={s.goal}>
                {s.goal}
              </span>
              <span className="hint">
                {s.items.length ? `${s.items.length} 個驗證` : s.source === "changeSet" ? "只有提案寫的驗證方式" : ""}
                {passed ? ` · 通過 ${passed}` : ""}
                {failed ? ` · 沒有通過 ${failed}` : ""}
              </span>
              {status && <span className="stage-status">{status}</span>}
            </div>
            {isOpen && (
              <div className="stage-body">
                {s.source === "changeSet" && (
                  <div className="row stage-tools">
                    <button className="link" onClick={() => props.onOpenRelated(s.changeSet!)}>
                      <IconLayers size={13} /> 相關積木
                    </button>
                    {(s.status === "built" || s.status === "failed") && <Decide client={client} stage={s} onDone={refresh} />}
                  </div>
                )}
                {s.source === "changeSet" && (s.status === "failed" || failed > 0) && (
                  <Trouble kind="build" id={s.changeSet} lit={troubleLit({ kind: "build", status: s.status, failedChecks: failed })} onChanged={refresh} />
                )}
                {asking && <Asked stage={s} client={client} onChanged={refresh} onAnswer={props.onAnswer} onWork={props.onRequested} />}
                {s.source === "request" && (s.status === "answered" || s.status === "failed") && (
                  <div className="row stage-tools">
                    {!asking && s.reply && <span className="stage-reply">{s.reply}</span>}
                    <button
                      className={`text-button-link ${drop.state(s.id).className}`}
                      disabled={drop.busy !== null}
                      aria-busy={drop.isBusy(s.id)}
                      onClick={() => drop.run(s.id, () => client.dropRequest(s.id), { ok: `已從驗證頁移除「${s.goal}」；按過的按鍵還留著。` }).then(refresh)}
                      title="從這一頁移除；按過的按鍵還會留著"
                    >
                      {drop.isBusy(s.id) ? "移除中…" : "移除"}
                    </button>
                  </div>
                )}
                {s.source === "changeSet" && s.hasResult && <ReviewBox client={client} changeSet={s.changeSet!} review={s.review} checks={s.checks} onChanged={refresh} />}
                {s.candidate && <div className="hint">這次施工還沒有進專案：下面的驗證都在它的複本裡跑。</div>}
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
                {s.source === "changeSet" && s.items.length === 0 && <div className="hint">施工者沒有留下可以一鍵執行的驗證；照上面的方式自己檢查，或在施工對話裡請它補上。</div>}
                {sameButtons(s.items).map(({ item, older }) => {
                  const one = (v: Verification) => (
                    <VerifyItem
                      key={v.id}
                      v={v}
                      client={client}
                      root={props.root}
                      focused={focus?.id === v.id}
                      pressedAt={focus?.pressed && focus.id === v.id ? focus.n : 0}
                      startAt={focus?.start && focus.id === v.id ? focus.n : 0}
                      onChanged={refresh}
                      onOpenChat={() => props.onOpenChat(v.id)}
                      onRequested={props.onRequested}
                    />
                  );
                  // Asked to show an older way: it unfolds.
                  const showOlder = olderOpen.has(item.id) || older.some((v) => v.id === focus?.id);
                  return (
                    <div key={item.id} className="same-button">
                      {one(item)}
                      {older.length > 0 && (
                        <button className="text-button-link same-older" aria-expanded={showOlder} onClick={() => toggleOlder(item.id)} title="同一個按鍵以前的寫法：標題和種類一樣">
                          <FoldMark open={showOlder} /> 之前的寫法（{older.length}）
                        </button>
                      )}
                      {showOlder && <div className="same-older-list">{older.map(one)}</div>}
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        );
      })}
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

function VerifyItem(props: {
  v: Verification;
  client: CoreClient;
  root: string;
  focused?: boolean;
  pressedAt?: number;
  /** Asked to press it here (after a troubleshooting fix): the usual way, rules and ports included. */
  startAt?: number;
  onChanged: () => void;
  onOpenChat: () => void;
  onRequested: () => void;
}) {
  const { v, client } = props;
  const runner = runnerOf(client, v);
  const [ask, setAsk] = useState<HandAsk | null>(null);
  const [portBusy, setPortBusy] = useState<PortBusy | null>(null);
  const allowed = useRef<"once" | "always" | undefined>(undefined);
  const [checks, setChecks] = useState<CheckOut[] | null>(null);
  const [needAsk, setNeedAsk] = useState<{ index: number; purpose: "check" | "install"; ask: HandAsk } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [steps, setSteps] = useState<("" | "ok" | "bad")[] | null>(null);
  const [failing, setFailing] = useState(false);
  const [note, setNote] = useState("");
  const [sent, setSent] = useState(false);
  // It was pressed: what it shows may load. Looking at the page alone never does that.
  const [shown, setShown] = useState(false);
  const seen = useRef(v.installs);
  const run = v.run;
  const k = KIND[v.kind];
  // A port that was moved is only this run's: while it runs, this is where it really
  // runs and what really runs; once it stops, what pressing again will run.
  const shownOpen = (live(run) && run?.open) || v.open;
  const shownCommand = (live(run) && run?.command) || v.command;
  const diagnosis = run?.state === "failed" ? run.diagnosis : undefined;
  const base = v.requires?.length ?? 0; // the AI's suggestions come after the builder's

  // Pressed somewhere else: here is where it shows.
  useEffect(() => {
    if (!props.pressedAt) return;
    if (v.kind === "open") setShown(true);
    if (v.kind === "steps") setSteps((s) => s ?? v.steps!.map(() => ""));
  }, [props.pressedAt]);
  // An install that ended: check that thing again.
  useEffect(() => {
    const ended = endedInstalls(seen.current, v.installs);
    seen.current = v.installs;
    for (const i of ended) if (checks?.some((c) => c.index === i)) recheck(i);
  }, [v.installs]);

  // U4: every press answers at once (處理中), shows a check when done, and the corner
  // says what it did; a failure is said here, in Chinese.
  const action = useAction();
  const busy = action.busy !== null;
  const act = (key: string, f: () => Promise<unknown>, o: ActionOptions = {}) => {
    setError(null);
    return action.run(key, f, { ...o, onError: setError });
  };
  const look = (key: string, base: string) => `${base} ${action.state(key).className}`.trim();
  const started = (restart?: boolean) =>
    restart
      ? `已重新啟動「${v.title}」。`
      : v.kind === "service"
        ? `已啟動「${v.title}」，開好後結果會顯示在這個驗證下面。`
        : v.kind === "command"
          ? `已開始執行「${v.title}」，結果會顯示在這個驗證下面。`
          : v.kind === "app"
            ? `已開啟「${v.title}」。`
            : "";
  const start = (allow?: "once" | "always", skipChecks?: boolean, port?: PortChoice, restart?: boolean) =>
    act(restart ? "restart" : "start", async () => {
      allowed.current = allow ?? allowed.current;
      const r = await runner.start({ allow: allowed.current, skipChecks, port, restart });
      if (r.prepare) {
        setChecks(r.prepare);
        setAsk(null);
      } else if (r.ask) {
        setAsk(r.ask);
      } else if (r.busy) {
        setAsk(null);
        setPortBusy(r.busy);
      } else {
        allowed.current = undefined;
        setPortBusy(null);
        setAsk(null);
        setChecks(null);
        setNeedAsk(null);
        setSent(false);
        // Its result shows right here; a program's own window comes up by itself.
        if (r.open || r.shown) setShown(true);
        // What opens shows right here at once; what runs is said in the corner.
        const words = started(restart);
        if (words) notify({ tone: "ok", text: words });
      }
      props.onChanged();
    });
  const recheck = (i: number, allow?: "once" | "always") =>
    act(`check-${i}`, async () => {
      const r = await client.checkRequire(v.id, i, allow);
      if (r.ask) setNeedAsk({ index: i, purpose: "check", ask: r.ask });
      else if (r.check) {
        setNeedAsk(null);
        setChecks((cs) => cs && cs.map((c) => (c.index === i ? r.check! : c)));
      }
    });
  const install = (i: number, allow?: "once" | "always") =>
    act(`install-${i}`, async () => {
      const r = await client.installRequire(v.id, i, allow);
      if (r.ask) setNeedAsk({ index: i, purpose: "install", ask: r.ask });
      else {
        setNeedAsk(null);
        props.onChanged();
      }
    });
  const stop = () => act("stop", () => runner.stop(), { ok: `已停止「${v.title}」。` }).then(props.onChanged);
  // Removed from the buttons' document; 復原 puts the same button back.
  const remove = () =>
    act(
      "remove",
      async () => {
        await client.removeButton(v.id);
        props.onChanged();
      },
      {
        ok: `已移除按鍵「${v.title}」。`,
        undo: async () => {
          await client.addButton(buttonOf(v));
          props.onChanged();
        },
      },
    );
  const source: ResultSource = {
    output: runner.output,
    file: (path) => client.resultFile(path, v.source ? undefined : v.id),
    frame: (url) => client.frameRefusal(url),
    focus: runner.focus,
    start: () => start(),
    ...(v.source ? {} : { popOut: () => openOutput(client.projectId, v.id, v.title) }),
    title: v.title,
    root: props.root,
  };
  const fail = () =>
    act("fail", async () => {
      const bad = (steps ?? []).flatMap((s, i) => (s === "bad" ? [i] : []));
      await runner.fail(note.trim(), bad);
      setFailing(false);
      setNote("");
      setSent(true);
      props.onRequested();
    });

  const stepsBad = steps?.some((s) => s === "bad");
  const trouble = useTrouble({ kind: "button", id: v.id, lit: troubleLit({ kind: "button", ran: !!run, shown, stepsBad }), onChanged: props.onChanged });
  // Pressed again after a fix: restarted when it still runs.
  useEffect(() => {
    if (props.startAt && v.source !== "live") start(undefined, undefined, undefined, live(run));
  }, [props.startAt]);
  const canFail = v.source !== "live" && (run !== undefined || v.kind === "steps" || shown);
  const canRun = v.source !== "live";
  const state = run ? STATE[run.state] : null;
  const step = checks ? nextStep(checks, v.installs) : null;
  const stepNeed = step && step.kind !== "run" ? checks!.find((c) => c.index === step.index) : undefined;
  // U3: what it shows, where, what it runs and why sit behind icons; clicked, they stay open.
  const facts = useFacts([
    { key: "where", icon: <IconInfo size={14} />, label: "要看什麼", text: v.where },
    { key: "open", icon: <IconOpen size={14} />, label: v.kind === "open" ? "打開" : "位址", text: shownOpen, code: true },
    { key: "command", icon: <IconTerminal size={14} />, label: "指令", text: shownCommand, code: true },
    { key: "console", icon: <IconWindow size={14} />, label: "互動", text: v.interactive ? "在自己的命令列視窗裡執行，要在那個視窗裡打字操作。" : undefined },
    { key: "principle", icon: <IconQuestion size={14} />, label: "原理", text: v.principle },
  ]);
  const doneNow = action.done !== null;

  return (
    <div id={`verify-${v.id}`} className={`verify-item ${run?.state ?? ""} ${props.focused ? "focused" : ""} ${doneNow ? "just-done" : ""}`}>
      <div className="verify-line">
        <span className="verify-kind" title={k.text + (v.interactive ? "（在命令列視窗互動）" : "")}>
          {k.icon}
        </span>
        <span className="verify-title" title={v.title}>
          {v.title}
        </span>
        {state && <span className={`cs-chip state ${state.tone}`}>{state.text}</span>}
        {facts.icons}
        <span className="verify-actions">
          {v.kind === "steps" ? (
            !steps && (
              <button className="vsc-button" onClick={() => setSteps(v.steps!.map(() => ""))}>
                <IconList size={13} /> {k.run}
              </button>
            )
          ) : live(run) ? (
            <>
              <button className={look("stop", "vsc-button secondary")} disabled={busy} aria-busy={action.isBusy("stop")} onClick={stop}>
                <IconStop size={13} /> {action.isBusy("stop") ? "停止中…" : "停止"}
              </button>
              {canRun && (
                <button className={look("restart", "vsc-button secondary")} disabled={busy} aria-busy={action.isBusy("restart")} onClick={() => start(undefined, undefined, undefined, true)} title="停止後再啟動一次">
                  {action.isBusy("restart") ? "重新啟動中…" : "重新啟動"}
                </button>
              )}
            </>
          ) : (
            // A program with a window of its own is first opened with the link in its result.
            canRun &&
            (v.kind !== "app" || !!run) && (
              <button className={look("start", "vsc-button")} disabled={busy} aria-busy={action.isBusy("start")} onClick={() => start()} title={shownCommand ?? shownOpen}>
                {v.kind === "open" ? <IconOpen size={13} /> : <IconPlay size={13} />}{" "}
                {action.isBusy("start") ? "處理中…" : run ? (v.kind === "service" ? "重新啟動" : v.kind === "app" ? "再開啟一次" : "再執行一次") : k.run}
              </button>
            )
          )}
          {!v.source && (
            <button className="vsc-button secondary" onClick={props.onOpenChat} title="問這個驗證：怎麼執行、要看什麼、背後的實現原理">
              <IconChat size={13} /> 問這個驗證
            </button>
          )}
          {trouble.button}
          {v.kept && !live(run) && (
            <button className={look("remove", "text-button-link")} disabled={busy} aria-busy={action.isBusy("remove")} onClick={remove} title="從按鍵文檔移除（之後可以復原）">
              {action.isBusy("remove") ? "移除中…" : "移除"}
            </button>
          )}
        </span>
      </div>
      {facts.texts}
      {live(run) && run?.note && <div className="text-button-note">{run.note}</div>}
      {trouble.panel}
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
              <button className={look(`install-${step.index}`, "vsc-button")} disabled={busy || !!needAsk} onClick={() => install(step.index)} title={stepNeed?.install}>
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
      {portBusy && (
        <PortQuestion
          busy={portBusy}
          disabled={busy}
          onAnswer={(c) => {
            if (c) start(undefined, undefined, c);
            else {
              allowed.current = undefined;
              setPortBusy(null);
            }
          }}
        />
      )}
      {run?.ended && run.state !== "stopped" && run.state !== "closed" && !run.console && <div className="hint">結束代碼 {run.exit}</div>}
      <Results item={v} shown={shown} source={source} />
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
                            <button className={look(`install-${i}`, "vsc-button")} disabled={busy || !!needAsk} aria-busy={action.isBusy(`install-${i}`)} onClick={() => install(i)}>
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
              <button className="vsc-button secondary" onClick={() => setShown(true)}>
                <IconOpen size={13} /> 先打開 {shownOpen}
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
            <button className={look("fail", "vsc-button")} disabled={busy} aria-busy={action.isBusy("fail")} onClick={fail}>
              {action.isBusy("fail") ? "送出中…" : "送出修正需求"}
            </button>
          </div>
        </div>
      )}
      {sent && <div className="hint">已變成修正需求，左邊「施工」看得到規劃進度。</div>}
      {error && <ErrorLine text={error} />}
    </div>
  );
}
