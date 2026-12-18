import { Fragment, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { failureText } from "./SettingsPanel";
import AITail, { TailProvider } from "./workbench/AITail";
import BuildingAI from "./workbench/Building";
import ClaudeTalk from "./workbench/ClaudeTalk";
import Fold from "./workbench/Fold";
import { DocText } from "./workbench/DocRefs";
import FlowHead from "./workbench/FlowHead";
import RemoveButton from "./workbench/RemoveButton";
import ReviewBox from "./workbench/ReviewBox";
import { useAgent, useSlashMenu } from "./workbench/AgentCommands";
import { IconClose, IconPlay, IconWarning } from "./workbench/Icons";
import TextButton, { useSuggestedButtons } from "./workbench/TextButton";
import { ConstructionCommits, HashChip } from "./workbench/Commit";
import type { TigSet } from "./api/client";
import Lights from "./workbench/SquareLights";
import { changeSetLight, sumLights, type Light, type Tone } from "./workbench/lights";
import { WaitingAI } from "./workbench/Questions";
import { Expand, FoldMark, Shut } from "./workbench/Shut";
import type { ActionEvent, ButtonSpec, CoreClient, Flow, FlowNode, Skeleton } from "./api/client";
import Reminders from "./Reminders";
import Trouble from "./workbench/Trouble";
import { troubleLit } from "./workbench/troubleview";
import { composing } from "./workbench/ime";
import ModelMenu from "./workbench/ModelMenu";
import { errorWords } from "./workbench/errors";
import ErrorLine from "./workbench/ErrorLine";
import { notify } from "./workbench/noticestore";
import { pressed } from "./workbench/useAction";

// The construction loop (spec 7): request -> proposal -> your answers and
// approval -> construction -> your confirmation. Every decision here is yours.
// The side bar keeps it short (spec 26, 27): the queue scrolls, cards of one
// feature stack, every card is one line with its lights, questions are
// answered on the main screen, and the box for a request stays at the bottom.

const STATUS: Record<string, string> = {
  waiting_answers: "等你回答問題",
  proposed: "提案，等你批准",
  approved: "已批准，準備施工",
  building: "施工中",
  built: "施工完成，等你接受",
  failed: "施工沒有成功",
  confirmed: "已確認",
  rejected: "已退回",
  undone: "已撤回",
  done: "已套用",
  superseded: "已被新提案取代",
};

const DEGREE: Record<string, { label: string; color: string }> = {
  small: { label: "小幅", color: "#4da3ff" },
  notable: { label: "明顯", color: "#ffd166" },
  major: { label: "重構／高風險", color: "#ff5c7a" },
};

const RISK: Record<string, { label: string; tone: string }> = {
  low: { label: "低", tone: "ok" },
  medium: { label: "中", tone: "warn" },
  high: { label: "高", tone: "bad" },
};

const ACTIVE = new Set(["waiting_answers", "proposed", "approved", "building", "built", "failed"]);

/** A ChangeSet waits on the user: answers, approval or a result to confirm.
 * A provisional result does not wait: later construction makes it definite. */
function waitsOnUser(c: FlowNode): boolean {
  return ["waiting_answers", "proposed", "built", "failed"].includes(c.attrs.status) && !(c.attrs.status === "built" && c.attrs.provisionalResult);
}

/** ChangeSets and questions waiting on the user. */
export function waitingOnUser(flow: Flow | null): number {
  const sets = flow?.changeSets.filter(waitsOnUser).length ?? 0;
  // A construction waiting for "may the builder run this?" is waiting on you too.
  const commands = flow?.questions.filter((q) => q.attrs.status === "open" && q.attrs.kind === "command").length ?? 0;
  return sets + loose(flow).length + commands;
}

/** Open questions that belong to no proposal, such as removing a block. The
 * working document's are answered one at a time in 開始施工前 (spec 25). */
function loose(flow: Flow | null) {
  return flow?.questions.filter((q) => q.attrs.status === "open" && !q.attrs.changeSet && q.attrs.kind !== "doc") ?? [];
}

/** The latest construction progress (0..1) of a ChangeSet's action events. */
export function latestProgress(events: ActionEvent[]): { value: number; message?: string } {
  const p = [...events].reverse().find((e) => e.type === "BuildProgress");
  return { value: Math.max(0.03, Math.min(1, Number(p?.payload.progress ?? 0))), message: p?.payload.message };
}


/** The queue, with the window of its tails with the AI (spec 23). */
export default function FlowPanel(props: FlowProps) {
  return (
    <TailProvider client={props.client}>
      <Work {...props} />
    </TailProvider>
  );
}

interface FlowProps {
  client: CoreClient;
  skeleton: Skeleton | null;
  flow: Flow | null;
  buildEvents: ActionEvent[];
  reload: () => Promise<void>;
  /** Light up blocks in the 3D view (empty: none). */
  onHighlight: (blocks: string[]) => void;
  /** Open the conversation of a construction. */
  onOpenSession: (changeSet: string) => void;
  /** Review a reminder: the memory panel. */
  onOpenMemory: () => void;
  /** Answer a proposal's questions on the main screen (empty: the questions of no proposal). */
  onAnswer: (changeSet: string) => void;
  /** The blocks a construction touches (spec 28). */
  onOpenRelated: (changeSet: string) => void;
  /** A construction's verifications (spec 28). */
  onOpenVerify: (changeSet: string) => void;
  /** W4: open a construction as its own tab. */
  onOpenTab?: (changeSet: string) => void;
  /** W4: a construction card is being dragged (null: the drag ended). */
  onDragWork?: (changeSet: string | null) => void;
  /** W4: show only this construction, opened (the construction tab). */
  only?: string;
}

/** One thing in the queue: a request being planned or failed, or a proposal. */
interface Item {
  id: string;
  feature: string;
  /** It waits on you. */
  urgent: boolean;
  running: boolean;
  lights: Light[];
  render: (inStack: boolean) => ReactNode;
}

function Work(props: FlowProps) {
  const { client, skeleton, flow, buildEvents, reload } = props;
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // Stacks you opened or closed; the others are open when something in them waits on you.
  const [stacks, setStacks] = useState<Record<string, boolean>>({});
  // The verifications each construction has (spec 28), from the graph's edges.
  const verifyCount = useMemo(() => {
    const m = new Map<string, number>();
    for (const e of skeleton?.edges ?? []) if (e.type === "verifies") m.set(e.to, (m.get(e.to) ?? 0) + 1);
    return m;
  }, [skeleton]);

  // U4: the button pressed says 處理中 at once; done, the corner says what it did.
  const act = async (fn: () => Promise<unknown>, ok?: string) => {
    setBusy(true);
    setError(null);
    try {
      await pressed(fn);
      await reload();
      if (ok) notify({ tone: "ok", text: ok });
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (!flow) {
    return (
      <div className="view-body">
        <div className="loading">載入工作…</div>
      </div>
    );
  }

  const names = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []);
  const empty = skeleton !== null && skeleton.nodes.every((n) => n.type !== "Block");
  const planning = flow.requests.filter((r) => r.attrs.status === "planning");
  // The latest request's failure, and every planning that was interrupted or
  // ran out of time (they stay until sent again or removed). Older failures
  // were retried or dropped.
  const failedRequests = flow.requests.filter(
    (r, i) => r.attrs.status === "failed" && (i === 0 || r.attrs.errorCode === "interrupted" || r.attrs.errorCode === "timeout"),
  );
  // Requests that came back as buttons: nothing to build.
  const answered = flow.requests.filter((r) => r.attrs.status === "answered");
  const active = flow.changeSets.filter((c) => ACTIVE.has(c.attrs.status));
  const old = flow.changeSets.filter((c) => !ACTIVE.has(c.attrs.status));
  // Items with an interaction with the AI; a proposal's tail starts with its request's planning.
  const tailed = new Set(flow.tails ?? []);
  const csTailed = (cs: FlowNode) => tailed.has(cs.id) || tailed.has(cs.attrs.request);

  const openOf = (cs: FlowNode) => flow.questions.filter((q) => q.attrs.changeSet === cs.id && q.attrs.status === "open").length;
  const items: Item[] = [
    ...planning.map((r) => ({
      id: r.id,
      feature: featureNames(r.attrs.scope ?? [], names),
      urgent: false,
      running: true,
      lights: [PLANNING],
      render: (inStack: boolean) => <PlanningCard key={r.id} r={r} client={client} names={names} busy={busy} inStack={inStack} onCancel={() => act(() => client.cancelRequest(r.id), "已取消這個需求。")} />,
    })),
    ...answered.map((r) => ({
      id: r.id,
      feature: featureNames(r.attrs.scope ?? [], names),
      urgent: true,
      running: false,
      lights: [],
      render: (inStack: boolean) => (
        <ReplyCard key={r.id} r={r} names={names} busy={busy} inStack={inStack} onOpenVerify={props.onOpenVerify} onDrop={() => act(() => client.dropRequest(r.id), "已移除這個回覆。")} />
      ),
    })),
    ...failedRequests.map((r) => ({
      id: r.id,
      feature: featureNames(r.attrs.scope ?? [], names),
      urgent: true,
      running: false,
      lights: [failedLight(r)],
      render: (inStack: boolean) => (
        <FailedCard
          key={r.id}
          r={r}
          names={names}
          busy={busy}
          inStack={inStack}
          ai={tailed.has(r.id) && <AITail id={r.id} running={false} />}
          onDrop={() => act(() => client.dropRequest(r.id), "已移除這個需求。")}
          onRetry={() => act(() => client.retryRequest(r.id), "已重新交給 AI 規劃。")}
        />
      ),
    })),
    ...active.map((cs) => ({
      id: cs.id,
      feature: changeSetFeature(cs.attrs, names),
      urgent: waitsOnUser(cs),
      running: cs.attrs.status === "approved" || cs.attrs.status === "building",
      lights: [changeSetLight(cs.attrs.status, openOf(cs), !!cs.attrs.provisionalResult)].filter((l): l is Light => !!l),
      render: (inStack: boolean) => (
        <ChangeSetCard
          key={cs.id}
          cs={cs}
          flow={flow}
          names={names}
          client={client}
          busy={busy}
          act={act}
          reload={reload}
          buildEvents={buildEvents}
          tailed={csTailed(cs)}
          inStack={inStack}
          onHighlight={props.onHighlight}
          onOpenSession={props.onOpenSession}
          onOpenMemory={props.onOpenMemory}
          onAnswer={props.onAnswer}
          verifications={verifyCount.get(cs.id) ?? 0}
          onOpenRelated={props.onOpenRelated}
          onOpenVerify={props.onOpenVerify}
          onOpenTab={props.onOpenTab}
          onDragWork={props.onDragWork}
        />
      ),
    })),
  ];
  if (props.only) {
    const cs = flow.changeSets.find((c) => c.id === props.only);
    return (
      <div className="view-body">
        <div className="detail flow work-only">
          {cs ? (
            <ChangeSetCard
              cs={cs}
              flow={flow}
              names={names}
              client={client}
              busy={busy}
              act={act}
              reload={reload}
              buildEvents={buildEvents}
              tailed={csTailed(cs)}
              inStack={false}
              onHighlight={props.onHighlight}
              onOpenSession={props.onOpenSession}
              onOpenMemory={props.onOpenMemory}
              onAnswer={props.onAnswer}
              verifications={verifyCount.get(cs.id) ?? 0}
              onOpenRelated={props.onOpenRelated}
              onOpenVerify={props.onOpenVerify}
              pinned
            />
          ) : (
            <p className="hint">這個施工已經刪除，或還在載入。</p>
          )}
          {error && <ErrorLine text={error} />}
        </div>
      </div>
    );
  }
  const others = loose(flow);
  // Cards of one feature stack (spec 26), in the order they first come.
  const groups: { feature: string; items: Item[] }[] = [];
  for (const it of items) {
    const g = groups.find((x) => x.feature === it.feature);
    if (g) g.items.push(it);
    else groups.push({ feature: it.feature, items: [it] });
  }

  return (
    <>
      <div className="view-body">
        <div className="detail flow">
          <FlowHead
            client={client}
            version={flow}
            running={items.filter((i) => i.running).length}
            waiting={items.filter((i) => i.urgent).length + (others.length > 0 ? 1 : 0)}
            onOpenSession={props.onOpenSession}
          />
          {groups.map((g) =>
            g.items.length === 1 ? (
              <Fragment key={g.items[0].id}>{g.items[0].render(false)}</Fragment>
            ) : (
              <Stack
                key={g.feature}
                feature={g.feature}
                items={g.items}
                open={stacks[g.feature] ?? g.items.some((i) => i.urgent)}
                onToggle={(open) => setStacks((s) => ({ ...s, [g.feature]: open }))}
              />
            ),
          )}

          {/* Questions of no proposal (removing a block, a memory): one line, answered on the main screen. */}
          {others.length > 0 && (
            <div className="card mini waiting_answers">
              <MiniHead
                icon={<IconWarning size={13} />}
                feature="需要你回答"
                goal={String(others[0].attrs.text ?? "")}
                end={<AnswerButton n={others.length} onClick={() => props.onAnswer("")} />}
              />
            </div>
          )}
          {items.length === 0 && others.length === 0 && <p className="hint">目前沒有進行中的施工。在下面說明你想做什麼。</p>}

          {old.length > 0 && (
            <Fold id="flow.old" title={`過去的提案（${old.length}）`}>
              {old.map((cs) => (
                <div key={cs.id} className="old-row">
                  <span className="old-goal" title={String(cs.attrs.goal ?? "")}>
                    {cs.attrs.goal}
                  </span>
                  {csTailed(cs) && <AITail id={cs.id} running={false} />}
                  <span className="state">{STATUS[cs.attrs.status] ?? cs.attrs.status}</span>
                  {flow.git &&
                    cs.attrs.status === "confirmed" &&
                    (cs.attrs.commit ? (
                      <span className="hint" title={cs.attrs.commit}>
                        commit {String(cs.attrs.commit).slice(0, 7)}
                      </span>
                    ) : (
                      <button className="link" disabled={busy} onClick={() => act(() => client.commit(cs.id), "已輸出成 commit。")} title="只提交這次施工改到的檔案，訊息是提案的目標">
                        輸出成 commit
                      </button>
                    ))}
                  {props.onOpenTab && (
                    <button className="link" onClick={() => props.onOpenTab!(cs.id)} title="在分頁打開">
                      打開
                    </button>
                  )}
                  <RemoveButton client={client} id={cs.id} busy={busy} act={act} small />
                </div>
              ))}
            </Fold>
          )}
        </div>
      </div>
      {/* The project's Claude Code conversation: one line on the box's upper edge (U5). */}
      <ClaudeTalk client={client} object="" version={flow} strip />
      <Compose client={client} empty={empty} busy={busy} error={error} act={act} />
    </>
  );
}

/** The box for a request, kept at the bottom of the side bar (spec 26). */
function Compose({ client, empty, busy, error, act }: { client: CoreClient; empty: boolean; busy: boolean; error: string | null; act: (fn: () => Promise<unknown>, ok?: string) => void }) {
  const [text, setText] = useState("");
  const [pictures, setPictures] = useState<{ mediaType: string; data: string }[]>([]);
  const suggested = useSuggestedButtons(client, text);
  const box = useRef<HTMLTextAreaElement>(null);
  // It grows with what is typed, up to about eight lines.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight + 2, 168)}px`;
  }, [text]);
  const paste = (e: React.ClipboardEvent) => {
    for (const it of Array.from(e.clipboardData.items)) {
      const f = it.type.startsWith("image/") ? it.getAsFile() : null;
      if (!f) continue;
      e.preventDefault();
      const reader = new FileReader();
      reader.onload = () => setPictures((list) => [...list, { mediaType: f.type, data: String(reader.result).split(",")[1] ?? "" }]);
      reader.readAsDataURL(f);
    }
  };
  // "/" and a command of the agent: it runs on the project's conversation instead (R3).
  const agent = useAgent();
  const slash = useSlashMenu(text, setText, [{ name: "model", args: "模型", description: "切換模型（規劃、施工、對話）", source: "local" }]);
  // /model is TealPrint's own: it opens the picker, with what follows as the search.
  const modelAsk = /^\/model(?:\s+(.*))?$/.exec(text.trim());
  const [pick, setPick] = useState({ n: 0, query: "" });
  const session = useMemo(() => client.session(), [client]);
  const command = modelAsk ? undefined : agent.commandOf(text);
  const send = () => {
    if (busy || !text.trim()) return;
    if (modelAsk) {
      setPick((p) => ({ n: p.n + 1, query: modelAsk[1] ?? "" }));
      setText("");
      return;
    }
    if (command) {
      agent.run(text.trim());
      setText("");
      return;
    }
    act(() =>
      client.request(text.trim(), undefined, pictures).then(() => {
        setText("");
        setPictures([]);
      }),
      "已送出需求，AI 開始規劃。",
    );
  };
  return (
    <div className="flow-compose detail flow">
      {slash.menu}
      {error && <ErrorLine text={error} />}
      {suggested.length > 0 && (
        <div className="compose-buttons">
          <div className="hint">這個按鍵已經有了，按下去由 TealPrint 執行，不用等 AI：</div>
          {suggested.map((b) => (
            <TextButton key={b.id} spec={b} />
          ))}
        </div>
      )}
      {pictures.length > 0 && (
        <div className="thumbs">
          {pictures.map((p, i) => (
            <span key={i} className="thumb">
              <img src={`data:${p.mediaType};base64,${p.data}`} alt="" />
              <button onClick={() => setPictures((list) => list.filter((_, j) => j !== i))}><IconClose size={12} /></button>
            </span>
          ))}
        </div>
      )}
      <textarea
        ref={box}
        rows={2}
        value={text}
        placeholder={empty ? "例如：做一個魔術方塊遊戲，可以隨機打亂、轉回六面同色" : "說明你想做什麼；TealPrint 先整理成提案給你看，不會直接動手"}
        onChange={(e) => setText(e.target.value)}
        onPaste={paste}
        onKeyDown={(e) => {
          if (!composing(e) && slash.onKey(e)) return;
          if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !composing(e)) {
            e.preventDefault();
            send();
          }
        }}
      />
      <div className="row">
        <ModelMenu session={session} purpose="plan" compact openWith={pick} />
        <span className="compose-hint">{command ? `由 ${agent.info?.agent} 在專案的對話上執行 /${command.name}` : "Ctrl+Enter 送出 · 打 / 用 agent 指令 · 可以貼上圖片 · 按住 F9 說話"}</span>
        <button className="primary" disabled={busy || !text.trim() || !!agent.running} onClick={send}>
          {command ? "執行指令" : "送出需求"}
        </button>
      </div>
    </div>
  );
}

/** Cards of one feature as one line with a count and their lights added; opened, each card (spec 26, 27). */
function Stack({ feature, items, open, onToggle }: { feature: string; items: Item[]; open: boolean; onToggle: (open: boolean) => void }) {
  const urgent = items.filter((i) => i.urgent).length;
  const running = items.filter((i) => i.running).length;
  return (
    <div className={`card stack ${urgent ? "urgent" : running ? "running" : ""}`}>
      <div
        className="stack-head"
        role="button"
        tabIndex={0}
        aria-expanded={open}
        title={open ? "收起" : "展開"}
        onClick={() => onToggle(!open)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onToggle(!open);
          }
        }}
      >
        <FoldMark open={open} />
        <span className="mini-feature">{feature}</span>
        <span className="stack-count">{items.length} 項</span>
        <span className="mini-end">
          <Lights list={sumLights(items.map((i) => i.lights))} />
        </span>
      </div>
      {open && <div className="stack-body">{items.map((i) => i.render(true))}</div>}
    </div>
  );
}

// How a planning ended when it was not the model's answer.
const FAILED: Record<string, string> = { interrupted: "規劃被中斷", timeout: "規劃逾時" };

const PLANNING: Light = { tone: "run", n: 1, title: "規劃中" };
const failedLight = (r: FlowNode): Light => ({ tone: "fail", n: 1, title: FAILED[r.attrs.errorCode] ?? "規劃失敗" });

/** What to press at the end of a card's line when it has questions: they are answered on the main screen. */
function AnswerButton({ n, onClick }: { n: number; onClick: () => void }) {
  return (
    <button
      className="mini-answer"
      title="在主畫面一題一題回答"
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
    >
      回答 {n} 題
    </button>
  );
}

/** The blocks something is about, by name (a long list is shortened). */
function featureNames(ids: string[], names: Map<string, string>, fallback: string[] = []): string {
  const list = ids.length ? ids.map((id) => names.get(id) ?? id) : fallback;
  if (!list.length) return "整個專案";
  return list.length > 2 ? `${list.slice(0, 2).join("、")} 等 ${list.length} 個` : list.join("、");
}

/** A proposal's feature: the blocks it is locked to, else the ones it changes or adds. */
export function changeSetFeature(a: Record<string, any>, names: Map<string, string>): string {
  if ((a.scope ?? []).length) return featureNames(a.scope, names);
  const changed = [...new Set<string>((a.items ?? []).map((it: any) => it.name || names.get(it.block) || it.block))];
  return featureNames([], names, changed.length ? changed : (a.newSentences ?? []).map((s: any) => s.text));
}

/** A request's words, without the block name the feature already shows. */
function requestWords(text: string): string {
  const m = /^施工「[^」]*」：(.*)$/s.exec(text);
  return m ? `施工：${m[1]}` : text;
}

/** When a request started planning (its UUIDv7 time before planningSince was kept). */
function planningSince(r: FlowNode): number {
  const t = Date.parse(r.attrs.planningSince ?? "");
  return Number.isNaN(t) ? parseInt(r.id.replace(/-/g, "").slice(0, 12), 16) : t;
}

/**
 * A work card as one line (spec 27): its mark, the feature, the construction
 * (cut with "…"), its tail with the AI and, at the end, its lights or what to
 * press. In a stack the feature is the stack's, so the construction is the
 * line. Opened, the line starts with the mark to fold it back.
 */
function MiniHead(props: { icon: ReactNode; feature: string; goal: string; end: ReactNode; ai?: ReactNode; open?: boolean; onToggle?: () => void; inStack?: boolean }) {
  const { onToggle } = props;
  return (
    <div
      className={`mini-head ${onToggle ? "toggle" : ""} ${props.inStack ? "in-stack" : ""}`}
      role={onToggle ? "button" : undefined}
      tabIndex={onToggle ? 0 : undefined}
      aria-expanded={onToggle ? !!props.open : undefined}
      title={onToggle ? (props.open ? "收起" : "展開") : undefined}
      onClick={onToggle}
      onKeyDown={(e) => {
        if (onToggle && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          onToggle();
        }
      }}
    >
      <span className="mini-icon">{props.icon}</span>
      {!props.inStack && <span className="mini-feature">{props.feature}</span>}
      <span className="mini-goal" title={props.goal}>
        <DocText text={props.goal} />
      </span>
      {props.ai}
      <span className="mini-end">{props.end}</span>
    </div>
  );
}

/** A request being planned: one line, and one line of progress that opens to what the AI is doing (spec 25, 27), adding to it, and canceling it. */
function PlanningCard({ r, client, names, busy, inStack, onCancel }: { r: FlowNode; client: CoreClient; names: Map<string, string>; busy: boolean; inStack: boolean; onCancel: () => void }) {
  return (
    <div className="card mini planning">
      <MiniHead
        icon={<span className="spinner" />}
        feature={featureNames(r.attrs.scope ?? [], names)}
        goal={requestWords(String(r.attrs.text ?? ""))}
        ai={<AITail id={r.id} running />}
        inStack={inStack}
        end={<Lights list={[PLANNING]} />}
      />
      <WaitingAI
        compact
        thin
        client={client}
        subject={r.id}
        kind="plan"
        after={planningSince(r)}
        onSupplement={(t) => client.supplementRequest(r.id, t)}
        supplementHint="規劃完會帶著補充再規劃一次"
        extra={
          <button disabled={busy} onClick={onCancel} title="停止規劃；規劃出來的提案不會用">
            取消規劃
          </button>
        }
      />
    </div>
  );
}

/** A request that needed nothing built: what the planner said and the buttons, for you to press. TealPrint runs them. */
function ReplyCard(props: { r: FlowNode; names: Map<string, string>; busy: boolean; inStack: boolean; onDrop: () => void; onOpenVerify: (id: string) => void }) {
  const { r, busy } = props;
  const [open, setOpen] = useState(true);
  const actions: ButtonSpec[] = r.attrs.actions ?? [];
  return (
    <div className="card mini reply">
      <MiniHead
        icon={open ? <FoldMark open /> : <IconPlay size={13} />}
        feature={featureNames(r.attrs.scope ?? [], props.names)}
        goal={requestWords(String(r.attrs.text ?? ""))}
        ai={null}
        inStack={props.inStack}
        open={open}
        onToggle={() => setOpen((v) => !v)}
        end={null}
      />
      {open && (
        <>
          <div className="reply-text">{String(r.attrs.reply ?? "")}</div>
          {actions.map((a, i) => (
            <TextButton key={i} spec={a} />
          ))}
          <div className="row">
            <button className="text-button-link" onClick={() => props.onOpenVerify(r.id)} title="結果都在驗證頁看">
              到驗證頁查看
            </button>
            <button disabled={busy} onClick={props.onDrop} title="從工作清單和驗證頁移除；按過的按鍵還留在驗證頁">
              移除
            </button>
          </div>
        </>
      )}
    </div>
  );
}

/** A request whose planning failed: one line with a red light; opened, why and what to do. */
function FailedCard(props: { r: FlowNode; names: Map<string, string>; busy: boolean; inStack: boolean; ai: ReactNode; onDrop: () => void; onRetry: () => void }) {
  const { r, busy } = props;
  const [open, setOpen] = useState(false);
  return (
    <div className="card mini failed">
      <MiniHead
        icon={open ? <FoldMark open /> : <IconWarning size={13} />}
        feature={featureNames(r.attrs.scope ?? [], props.names)}
        goal={requestWords(String(r.attrs.text ?? ""))}
        ai={props.ai}
        inStack={props.inStack}
        open={open}
        onToggle={() => setOpen((v) => !v)}
        end={<Lights list={[failedLight(r)]} />}
      />
      {open && (
        <>
          <div className="warn-box">{failureText(r.attrs.errorCode, String(r.attrs.error ?? ""))}</div>
          <Trouble kind="request" id={r.id} lit={troubleLit({ kind: "request", status: "failed" })} retry={async () => props.onRetry()}>
            <button disabled={busy} onClick={props.onDrop} title="從工作清單移除這個需求">
              移除
            </button>
            <button disabled={busy} onClick={props.onRetry} title="照原本的內容再規劃一次">
              重新送出
            </button>
          </Trouble>
        </>
      )}
    </div>
  );
}

/** The planner's questions go one at a time (spec 25); the others are asked as they are. */
export const STEPPED = new Set(["decision", "gap"]);

function ChangeSetCard(props: {
  cs: FlowNode;
  flow: Flow;
  names: Map<string, string>;
  client: CoreClient;
  busy: boolean;
  act: (fn: () => Promise<unknown>, ok?: string) => void;
  reload: () => Promise<void>;
  buildEvents: ActionEvent[];
  /** It has an interaction with the AI to read. */
  tailed: boolean;
  inStack: boolean;
  onHighlight: (blocks: string[]) => void;
  onOpenSession: (changeSet: string) => void;
  onOpenMemory: () => void;
  onAnswer: (changeSet: string) => void;
  /** How many verifications the builder left for it (spec 28). */
  verifications: number;
  onOpenRelated: (changeSet: string) => void;
  onOpenVerify: (changeSet: string) => void;
  onOpenTab?: (changeSet: string) => void;
  onDragWork?: (changeSet: string | null) => void;
  /** The construction tab (W4): always open, nothing to fold. */
  pinned?: boolean;
}) {
  const { cs, flow, names, client, busy, act } = props;
  const [confirmUndo, setConfirmUndo] = useState(false);
  const [unfolded, setExpanded] = useState(false);
  const expanded = unfolded || !!props.pinned;
  // W4: drag the card onto the editor to open it as a tab.
  const drag = props.onDragWork && {
    draggable: true,
    onDragStart: (e: React.DragEvent) => {
      e.dataTransfer.setData("text/plain", String(cs.attrs.goal ?? ""));
      e.dataTransfer.effectAllowed = "move";
      props.onDragWork!(cs.id);
    },
    onDragEnd: () => props.onDragWork!(null),
    title: "拖到編輯區，在分頁打開",
  };
  const a = cs.attrs;
  const open = flow.questions.filter((q) => q.attrs.changeSet === cs.id && q.attrs.status === "open");
  const building = a.status === "approved" || a.status === "building";
  // 候選池: it finished and is not in the project yet.
  const candidate = a.candidate === true && a.merged !== true;
  const hasResult = !!a.tigAfter;
  const base: Base | undefined = a.base?.kind ? a.base : undefined;
  const parent = base?.kind === "candidate" ? flow.changeSets.find((c) => c.id === base.on) : undefined;
  const parentGone = candidate && parent?.attrs.status === "undone";
  const waitingOnParent = candidate && !!parent && !parentGone && parent.attrs.merged !== true;
  // 「現在施作」: the last answer plans it again and builds it.
  const now = flow.requests.find((r) => r.id === a.request)?.attrs.build === true;
  // Answered, not yet planned again.
  const replanReady = a.status === "waiting_answers" && open.length === 0 && !now;
  const light = changeSetLight(a.status, open.length, !!a.provisionalResult);
  const state = a.status === "waiting_answers" && open.length > 0 ? `等你回答 ${open.length} 題` : (STATUS[a.status] ?? a.status);
  // The end of the line: what to press when it waits on that, else its light.
  const end =
    open.length > 0 ? (
      <AnswerButton n={open.length} onClick={() => props.onAnswer(cs.id)} />
    ) : replanReady ? (
      <button
        className="mini-answer"
        disabled={busy}
        title="問題都回答了：依回答重新提案"
        onClick={(e) => {
          e.stopPropagation();
          act(() => client.replan(cs.id), "已請 AI 依回答重新提案。");
        }}
      >
        重新提案
      </button>
    ) : (
      <Lights list={light ? [light] : []} />
    );
  const head = (
    <MiniHead
      icon={<FoldMark open={expanded} />}
      feature={changeSetFeature(a, names)}
      goal={String(a.goal ?? "")}
      end={end}
      ai={(props.tailed || building) && <AITail id={cs.id} running={building} />}
      open={expanded}
      onToggle={props.pinned ? undefined : () => setExpanded((v) => !v)}
      inStack={props.inStack && !expanded}
    />
  );
  const progress = building && (
    <BuildingAI
      events={props.buildEvents}
      onSay={(t) => client.say(cs.id, t, [])}
      extra={
        <button className="danger" disabled={busy} onClick={() => act(() => client.stop(cs.id), a.status === "approved" ? "已取消排隊。" : "已停止施工；之後可以撤回。")} title={a.status === "approved" ? "還在排隊、沒有開始：直接取消" : "施工者的模型呼叫與指令立刻中止；之後可以撤回"}>
          {a.status === "approved" ? "取消排隊" : "停止施工"}
        </button>
      }
    />
  );

  // Folded: one line, and a construction's one line of progress (spec 27).
  if (!expanded) {
    return (
      <div className={`card mini ${a.status}`} {...drag}>
        {head}
        {progress}
      </div>
    );
  }

  return (
    <div className={`card cs-open ${a.status} ${props.pinned ? "pinned" : ""}`} {...drag}>
      {head}
      <ProposalBody
        cs={cs}
        names={names}
        client={client}
        now={now}
        anchor={flow.requests.find((r) => r.id === a.request)?.attrs.anchor}
        state={state}
        tone={light?.tone}
        onHighlight={props.onHighlight}
        onOpenMemory={props.onOpenMemory}
        pool={flow.changeSets.filter((c) => c.id !== cs.id && inPool(c))}
        act={act}
        busy={busy}
      />
      {((a.actions ?? []) as ButtonSpec[]).map((b, i) => (
        <TextButton key={i} spec={b} />
      ))}
      {a.status === "built" && a.provisionalResult && <div className="notice-box">暫定結果：{a.provisionalResult}</div>}
      {candidate && (a.status === "built" || hasResult) && (
        <div className="notice-box">
          {a.status === "failed" ? "這次施工沒有成功，留下的結果在候選池，專案沒有變；要用它做到的部分才按「還是接受」。" : "這次施工還在候選池，專案還沒有變；接受之後才會合併進專案。"}
          {parentGone ? `它接的「${base?.goal}」已經撤回了，不能進專案。` : waitingOnParent ? `它接在「${base?.goal}」上，要先接受那一個。` : ""}
        </div>
      )}
      {hasResult && (a.status === "built" || a.status === "failed" || a.status === "confirmed") && (
        <ReviewBox client={client} changeSet={cs.id} review={a.review} checks={a.checks} />
      )}

      {/* Its questions are answered on the main screen, one at a time (spec 27). */}
      {open.length > 0 && (
        <div className="cs-ask">
          <span>{open.some((q) => STEPPED.has(q.attrs.kind)) ? `規劃時有 ${open.length} 件事要你決定` : `施工者有 ${open.length} 件事問你`}</span>
          <button className="primary" onClick={() => props.onAnswer(cs.id)} title="在主畫面一題一題回答">
            回答 {open.length} 題
          </button>
        </div>
      )}
      {progress}
      {(a.status === "built" || a.status === "failed") && (
        <BuildResult result={a.result ?? {}} names={names} onFix={(text, block) => act(() => client.request(text, block ? [block] : undefined), "已變成修正需求，AI 開始規劃。")} />
      )}
      {(a.status === "failed" || a.status === "building") && (
        <Trouble kind="build" id={cs.id} lit={troubleLit({ kind: "build", status: a.status })} onChanged={() => void props.reload()} />
      )}

      <div className="row">
        <button className="link talk" onClick={() => props.onOpenSession(cs.id)} title="施工的完整對話：施工者說了什麼、做了什麼；施工中可以插話、調整、停止">
          對話
        </button>
        <button className="link talk" onClick={() => props.onOpenRelated(cs.id)} title="在主畫面只看這次施工的積木，和跟它們相連的積木">
          相關積木
        </button>
        {props.onOpenTab && (
          <button className="link talk" onClick={() => props.onOpenTab!(cs.id)} title="把這個施工攤開在分頁裡：提案、問題、結果與施工對話；積木圖轉到它的積木">
            在分頁打開
          </button>
        )}
        {(props.verifications > 0 || ((a.status === "built" || a.status === "confirmed") && (a.verifyHow ?? []).length > 0)) && (
          <button className="link talk verify" onClick={() => props.onOpenVerify(cs.id)} title="一鍵執行施工者留下的驗證">
            驗證{props.verifications > 0 ? ` ${props.verifications}` : ""}
          </button>
        )}
        {replanReady && (
          <button disabled={busy} onClick={() => act(() => client.replan(cs.id), "已請 AI 依回答重新提案。")}>
            依回答重新提案
          </button>
        )}
        {(a.status === "waiting_answers" || a.status === "proposed") && (
          <button disabled={busy} onClick={() => act(() => client.reject(cs.id), "已退回這個提案。")}>
            退回
          </button>
        )}
        {a.status === "proposed" && (
          <button className="primary" disabled={busy} onClick={() => act(() => client.approve(cs.id), (a.items ?? []).length > 0 ? "已批准，開始施工。" : "已批准。")}>
            {(a.items ?? []).length > 0 ? "批准並施工" : "批准"}
          </button>
        )}
        {building && (
          <button className="danger" disabled={busy} onClick={() => act(() => client.stop(cs.id), a.status === "approved" ? "已取消排隊。" : "已停止施工；之後可以撤回。")} title={a.status === "approved" ? "還在排隊、沒有開始：直接取消" : "施工者的模型呼叫與指令立刻中止；之後可以撤回"}>
            {a.status === "approved" ? "取消排隊" : "停止施工"}
          </button>
        )}
        {(a.status === "built" || a.status === "failed") &&
          (confirmUndo ? (
            <>
              <button onClick={() => setConfirmUndo(false)}>取消</button>
              <button className="danger" disabled={busy} onClick={() => act(() => client.undo(cs.id), candidate ? "已丟棄這次施工。" : "已把這次施工改到的檔案還原。")}>
                {candidate ? "確定丟棄" : "確定還原檔案"}
              </button>
            </>
          ) : (
            <button disabled={busy} onClick={() => setConfirmUndo(true)} title={candidate ? "這次施工還沒有進專案，丟掉就沒了" : "把這次施工改到的檔案還原成施工前的樣子"}>
              {candidate ? "丟棄這次施工" : "撤回這次施工"}
            </button>
          ))}
        {!building && <RemoveButton client={client} id={cs.id} busy={busy} act={act} />}
        {(a.status === "built" || (a.status === "failed" && candidate && hasResult)) && (
          <button
            className="primary"
            disabled={busy || waitingOnParent || parentGone}
            onClick={() => act(() => client.confirm(cs.id), candidate || a.status === "failed" ? "已接受，這次施工合併進專案了。" : "已確認這次施工的結果。")}
            title={waitingOnParent ? `要先接受「${base?.goal}」` : parentGone ? `「${base?.goal}」已經撤回了` : a.status === "failed" ? "沒有成功，還是要它做到的部分：合併進專案" : candidate ? "合併進專案，它的改動和文句關聯從此算數" : "已經在專案裡了，確認它沒問題"}
          >
            {a.status === "failed" ? "還是接受" : candidate ? "接受，合併進專案" : "確認結果"}
          </button>
        )}
      </div>
    </div>
  );
}

/**
 * What an opened proposal says (spec 26): chips for the risk and what to keep
 * in mind (with counts, opened in place), why it is held, the box of what it
 * will complete, and its done-when behind a small upright tab on the edge.
 */
function ProposalBody(props: {
  cs: FlowNode;
  names: Map<string, string>;
  client: CoreClient;
  now: boolean;
  /** Where its request starts (spec 28): code you marked, or a verification. */
  anchor?: { intent: string; path?: string; start?: number; end?: number; label?: string; title?: string };
  /** Its state in words: the first chip, in its light's colour. */
  state: string;
  tone?: Tone;
  onHighlight: (blocks: string[]) => void;
  onOpenMemory: () => void;
  /** What it can stand on besides the project. */
  pool: FlowNode[];
  act: (f: () => Promise<unknown>, ok?: string) => void;
  busy: boolean;
}) {
  const { cs, names } = props;
  const a = cs.attrs;
  const [chip, setChip] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [reminders, setReminders] = useState(0);
  const items: any[] = a.items ?? [];
  const newSentences: { text: string; under?: string }[] = a.newSentences ?? [];
  const set: TigSet | undefined = a.set;
  const doneWhen: string[] = a.doneWhen ?? [];
  const verifyHow: string[] = a.verifyHow ?? [];
  const scope: string[] = a.scope ?? [];
  const warnings: string[] = a.warnings ?? [];
  const notes: string[] = [a.notice, a.policyChange].filter(Boolean);
  const remindable = (a.status === "proposed" || a.status === "waiting") && items.length > 0;
  const risk = RISK[a.risk];
  const nameOf = (id: string) => names.get(id) ?? id;

  const counted = [
    { key: "scope", label: "起點", n: scope.length, title: "這次從這些積木開始；施工者拿到的是它們對照到的集合" },
    { key: "remind", label: "提醒", n: (remindable ? reminders : 0) + notes.length, title: "記憶裡的未來方向、TealPrint 的通知" },
    { key: "warn", label: "警告", n: warnings.length, tone: "warn", title: "規劃時發現要注意的地方" },
  ].filter((c) => c.n > 0);
  const toggle = (key: string) => setChip((c) => (c === key ? null : key));
  const shut = <Shut onClick={() => setChip(null)} />;

  return (
    <div className={`cs-body ${doneWhen.length ? "has-done" : ""}`}>
      <div className="cs-chips">
        <span className={`cs-chip state ${props.tone ?? ""}`} title="這個提案現在的狀態（和一行卡片上的燈同顏色）">
          {props.state}
        </span>
        {a.risk && (
          <span className={`cs-chip ${risk?.tone ?? ""}`} title="這次施工的風險">
            風險 {risk?.label ?? a.risk}
          </span>
        )}
        {a.major && <span className="cs-chip bad">重大變更</span>}
        {cs.provisional && (a.status === "proposed" || a.status === "waiting_answers") && (
          <span className="cs-chip" title="AI 提出，還沒有確認">
            暫定
          </span>
        )}
        {props.now && (
          <span className="cs-chip" title="按了「現在施作」：回答完就施工">
            現在施作
          </span>
        )}
        {props.anchor && (
          <span
            className="cs-chip anchor"
            title={
              props.anchor.intent === "verification"
                ? "從沒有通過的驗證開始；範圍可以擴大"
                : `從你標記的${props.anchor.label ? `「${props.anchor.label}」` : "程式碼"}開始${props.anchor.intent === "change" ? "施工變更" : "提出需求"}；範圍可以擴大`
            }
          >
            起點 {props.anchor.intent === "verification" ? `驗證「${props.anchor.title ?? ""}」` : `${props.anchor.path}:${props.anchor.start}–${props.anchor.end}`}
          </span>
        )}
        {counted.map((c) => (
          <button key={c.key} className={`cs-chip count ${c.tone ?? ""} ${chip === c.key ? "on" : ""}`} onClick={() => toggle(c.key)} title={c.title} aria-expanded={chip === c.key}>
            {c.label} <b>{c.n}</b>
          </button>
        ))}
      </div>
      {chip === "scope" && (
        <div className="cs-chip-detail" onMouseEnter={() => props.onHighlight(scope)} onMouseLeave={() => props.onHighlight([])}>
          {shut}
          <div>鎖定在「{scope.map(nameOf).join("」「")}」</div>
        </div>
      )}
      {chip === "warn" && (
        <div className="cs-chip-detail">
          {shut}
          <div>
            {warnings.map((w, i) => (
              <div key={i} className="warn-box">
                {w}
              </div>
            ))}
          </div>
        </div>
      )}
      {/* The reminders stay mounted (they count themselves); shown with the chip. */}
      {(remindable || notes.length > 0) && (
        <div className={chip === "remind" ? "cs-chip-detail" : "cs-chip-hidden"}>
          {chip === "remind" && shut}
          <div>
            {chip === "remind" &&
              notes.map((n, i) => (
                <div key={i} className="notice-box">
                  {n}
                </div>
              ))}
            {remindable && (
              <Reminders
                client={props.client}
                blocks={[...new Set<string>(items.map((it) => it.block))]}
                names={names}
                version={cs.revision}
                onReview={props.onOpenMemory}
                hidden={chip !== "remind"}
                onCount={setReminders}
              />
            )}
          </div>
        </div>
      )}
      {a.held && <div className="warn-box">{a.held}</div>}
      {/* 並行施工: every place is taken; it starts when one is free. */}
      {a.status === "approved" && typeof a.waitingSlot === "number" && a.waitingSlot > 0 && (
        <div className="chain-wait">
          <b>等空的施工位置</b>：同時施工 {a.waitingSlot} 個已滿，有一個結束就開始（要更多可以在上方「同時」調整）
        </div>
      )}
      {/* 施工鍊 (item 4): what it waits for; the ones needing nothing go first. */}
      {a.status === "approved" && Array.isArray(a.waitingFor) && a.waitingFor.length > 0 && (
        <div className="chain-wait">
          <b>等前置完成才開始</b>（不需要前置的施工會先做）
          <ul>
            {a.waitingFor.map((w: { id: string; goal: string; why: string; failed?: boolean }) => (
              <li key={w.id} className={w.failed ? "failed" : ""}>
                「{w.goal}」<span className="hint">：{w.why}</span>
                {w.failed && <span className="chain-failed">它沒有成功：重做或撤回後才會接著做</span>}
              </li>
            ))}
          </ul>
        </div>
      )}

      {(items.length > 0 || newSentences.length > 0) && (
        <div className="cs-deliver">
          <div className="cs-deliver-title">這次會完成</div>
          <ul>
            {newSentences.map((s, i) => (
              <li key={"n" + i} className="new">
                <span className="dot planned" />
                <span className="cs-what">
                  <b>{s.text}</b>
                  {s.under && <span className="cs-summary">寫進文檔的「{s.under}」</span>}
                </span>
                <span className="cs-degree">新文句</span>
              </li>
            ))}
            {items.map((it, i) => (
              <li key={"i" + i} onMouseEnter={() => props.onHighlight([it.block])} onMouseLeave={() => props.onHighlight([])}>
                <span className="dot" style={{ borderColor: DEGREE[it.degree]?.color }} />
                <span className="cs-what">
                  <b>{it.name || nameOf(it.block)}</b>
                  {it.summary && (
                    <span className="cs-summary">
                      <DocText text={it.summary} />
                    </span>
                  )}
                </span>
                <span className="cs-degree" style={{ color: DEGREE[it.degree]?.color }}>
                  {DEGREE[it.degree]?.label}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {a.base?.kind && <BaseChoice cs={cs} client={props.client} pool={props.pool} act={props.act} busy={props.busy} />}
      {set && <SetSummary set={set} />}
      {doneWhen.length > 0 && (
        <button className={`done-tab ${done ? "on" : ""}`} onClick={() => setDone((v) => !v)} aria-expanded={done} title={done ? "收起完成條件" : "看完成條件與驗證方式：怎樣算施工完成、之後怎麼親自檢查"}>
          完成條件 <b>{doneWhen.length}</b>
        </button>
      )}
      {done && (
        <div className="cs-done">
          <div className="cs-done-title">
            <Shut onClick={() => setDone(false)} title="收起完成條件" />
            完成條件
          </div>
          <ul>
            {doneWhen.map((d, i) => (
              <li key={i}>{d}</li>
            ))}
          </ul>
          {(a.checks ?? []).length > 0 && (
            <>
              <div className="cs-done-title sub">獨立驗證要跑的檢查（TealPrint 自己跑，不是施工者跑）</div>
              <ul>
                {(a.checks as string[]).map((d) => (
                  <li key={d}>
                    <code>{d}</code>
                  </li>
                ))}
              </ul>
            </>
          )}
          {verifyHow.length > 0 && (
            <>
              <div className="cs-done-title sub">驗證方式（施工完成後在「驗證」分頁一鍵執行）</div>
              <ul>
                {verifyHow.map((d, i) => (
                  <li key={i}>{d}</li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </div>
  );
}

export function QuestionBox({ q, busy, onAnswer }: { q: FlowNode; busy: boolean; onAnswer: (a: string) => void }) {
  const [custom, setCustom] = useState("");
  const a = q.attrs;
  const kind =
    a.kind === "gap" ? "積木圖缺少的東西" : a.kind === "promote" ? "記憶" : a.kind === "removal" ? "移除積木" : a.kind === "command" ? "施工者的手：要不要允許這個指令" : a.kind === "ask" ? "施工者問你（施工暫停等你回答）" : "需要你決定";
  return (
    <div className={`question ${a.status}`}>
      <div className="hint">
        {kind}
        {q.actor === "claude-code" || q.actor === "tealprint-agent" ? "（施工者提出）" : ""}
      </div>
      {a.kind === "command" ? (
        <div>
          施工者想執行：<code className="command">{a.command}</code>
          <div className="hint">{String(a.text ?? "").replace(/^.*（(.*)）。要允許嗎？$/, "$1")}</div>
        </div>
      ) : (
        <div>
          <DocText text={String(a.text ?? "")} />
        </div>
      )}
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

interface TermFinding {
  term: string;
  path: string;
  block?: string;
  excerpt: string;
  problem: string;
  suggestion: string;
}

/** What the builder is handed (spec 32): the sentences, hashids and files of this
 * construction, not the whole project. */
/** What a construction stands on (候選池): the planner proposes, you can change it while it is a proposal. */
interface Base {
  kind: "accepted" | "candidate" | "alternative";
  on?: string;
  goal?: string;
  why?: string;
}

/** On its way, or finished and not accepted: something else can stand on it. */
function inPool(c: FlowNode): boolean {
  const a = c.attrs;
  return a.status === "approved" || a.status === "building" || (a.status === "built" && a.candidate === true && a.merged !== true);
}

function baseWords(b: Base): string {
  if (b.kind === "candidate") return `接在「${b.goal}」上：它的改動這次看得到，它被撤回時這次也不能進專案`;
  if (b.kind === "alternative") return `和「${b.goal}」二選一：從同樣的地方開始，接受一個，另一個就丟棄`;
  return "接在目前的專案上，和其他施工無關";
}

function BaseChoice(props: { cs: FlowNode; client: CoreClient; pool: FlowNode[]; act: (f: () => Promise<unknown>, ok?: string) => void; busy: boolean }) {
  const a = props.cs.attrs;
  const base: Base = a.base;
  const proposal = a.status === "proposed" || a.status === "waiting_answers";
  if (!proposal) {
    // Once it is finished, the notice on the card says what is left to do.
    if (base.kind === "accepted" || (a.status !== "approved" && a.status !== "building")) return null;
    return <div className="cs-base">{baseWords(base)}</div>;
  }
  // What it stands on now stays a choice even if it left the pool.
  const others = props.pool.some((c) => c.id === base.on) || !base.on ? props.pool : [...props.pool, { id: base.on, attrs: { goal: base.goal } } as unknown as FlowNode];
  if (others.length === 0) return <div className="cs-base">{baseWords(base)}</div>;
  const value = base.kind === "accepted" ? "accepted" : `${base.kind}:${base.on}`;
  return (
    <label className="cs-base">
      <span>接在哪裡</span>
      <select
        className="vsc-input"
        value={value}
        disabled={props.busy}
        title={base.why ? `${baseWords(base)}（${base.why}）` : baseWords(base)}
        onChange={(e) => {
          const [kind, on] = e.target.value.split(":");
          props.act(() => props.client.setBase(props.cs.id, { kind, on }));
        }}
      >
        <option value="accepted">目前的專案（和其他施工無關）</option>
        {others.map((c) => (
          <option key={"c" + c.id} value={`candidate:${c.id}`}>
            接在「{String(c.attrs.goal ?? "")}」上
          </option>
        ))}
        {others.map((c) => (
          <option key={"a" + c.id} value={`alternative:${c.id}`}>
            和「{String(c.attrs.goal ?? "")}」二選一
          </option>
        ))}
      </select>
    </label>
  );
}

function SetSummary({ set }: { set: TigSet }) {
  const sentences = set.sentences ?? [];
  const commits = set.commits ?? [];
  const files = set.files ?? [];
  return (
    <Expand className="cs-set" summary={"施工集合：" + sentences.length + " 句文句 · " + commits.length + " 個 hashid · " + files.length + " 個檔案"}>
      <div className="hint">施工者只拿到這一組。超出它也可以做，但會記下來，列在結果裡並併入集合。</div>
      {sentences.map((s) => (
        <div key={s.path + "#" + s.line + "#" + s.text} className="cs-set-sentence">
          {s.text}
          {s.ids?.map((id) => (
            <HashChip key={id} id={id} />
          ))}
        </div>
      ))}
      {files.length > 0 && <div className="files">{files.join("、")}</div>}
      {set.baseline && <div className="hint">有文句對到基準 hashid：整個專案原有的程式都算，沒有一一列出。</div>}
    </Expand>
  );
}

/**
 * A construction's result (spec 26): one line of summary, then what needs
 * your attention right below it; the other details folded.
 */
function BuildResult({ result, names, onFix }: { result: Record<string, any>; names: Map<string, string>; onFix: (text: string, block?: string) => void }) {
  const terms: TermFinding[] = result.terms ?? [];
  const outside: string[] = result.outside ?? [];
  const tests = result.tests ?? {};
  const files: string[] = result.changedFiles ?? [];
  const testFailed = tests.ran && !tests.passed;

  const problems: ReactNode[] = [];
  if (result.tigError) problems.push(<div className="warn-box">文句沒有全部綁好：{result.tigError}</div>);
  if (result.error) problems.push(<div className="warn-box">{result.error}</div>);
  if (result.retryHeld) problems.push(<div className="notice-box">{result.retryHeld}</div>);
  if (testFailed)
    problems.push(
      <div className="warn-box">
        測試沒有通過（{tests.classification === "environment" ? "環境問題" : "實作錯誤"}）
        {tests.tail && (
          <Expand summary="測試輸出">
            <pre className="tail">{tests.tail}</pre>
          </Expand>
        )}
      </div>,
    );
  if (outside.length) problems.push(<div className="notice-box">超出施工集合（已記錄，併入集合）：{outside.join("、")}</div>);
  if (terms.length)
    problems.push(
      <div className="terms">
        <div>名詞不一致（暫定，由 AI 判斷，只看這次改到的內容）：</div>
        <ul>
          {terms.map((t, i) => (
            <li key={i}>
              <b>{t.term}</b> · {t.path}
              {t.block && names.get(t.block) ? `（${names.get(t.block)}）` : ""}：{t.problem}
              {t.excerpt && <code className="excerpt">{t.excerpt}</code>}
              <div className="hint">建議：{t.suggestion}</div>
              <button className="link" onClick={() => onFix(`名詞「${t.term}」在 ${t.path} 的用法和名詞表不一致：${t.problem}。建議：${t.suggestion}`, t.block)}>
                交給 AI 修正
              </button>
            </li>
          ))}
        </ul>
      </div>,
    );

  const summary = [
    `改了 ${files.length} 個檔案`,
    !tests.ran ? "沒有測試指令" : tests.passed ? "測試通過" : "測試沒通過",
    result.attempts > 1 && `施工 ${result.attempts} 次`,
    problems.length ? `要注意 ${problems.length} 項` : "沒有要注意的",
  ]
    .filter(Boolean)
    .join(" · ");
  const more = files.length > 0 || !!result.summary;

  return (
    <div className="result">
      <div className={`result-line ${problems.length || testFailed ? "warn" : "ok"}`}>{summary}</div>
      {problems.map((p, i) => (
        <Fragment key={i}>{p}</Fragment>
      ))}
      <ConstructionCommits commits={result.commits} docs={result.docsMarked} />
      {more && (
        <Expand className="result-more" summary="細節">
          {files.length > 0 && <div className="files">{files.join("、")}</div>}
          {result.summary && (
            <div className="hint">
              施工者的說明：<DocText text={result.summary} />
            </div>
          )}
        </Expand>
      )}
    </div>
  );
}
