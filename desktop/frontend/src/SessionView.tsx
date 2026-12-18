import { useEffect, useMemo, useRef, useState } from "react";
import type { ActionEvent, CoreClient, CoreSession, Flow, FlowNode, ImageIn, UsageSum } from "./api/client";
import { QuestionBox } from "./FlowPanel";
import Clamp from "./workbench/Clamp";
import { DocText } from "./workbench/DocRefs";
import { useAgent, useSlashMenu } from "./workbench/AgentCommands";
import { Expand, Shut } from "./workbench/Shut";
import { composing } from "./workbench/ime";
import { IconClose, IconFile, IconHand } from "./workbench/Icons";
import { errorWords } from "./workbench/errors";

// The conversation of one construction, like a Claude Code session: what you
// asked (pictures included), what the builder says and does, its questions,
// the changes it marked, and what TealPrint allowed or refused. While it works
// you can talk to it, change its effort or model, and stop it; "/" opens the
// command menu. Everything shown comes from the record. A long message shows
// its first line and "…" until clicked (spec 27).

const EFFORTS = ["low", "medium", "high", "xhigh", "max"];
const EFFORT_TEXT: Record<string, string> = { low: "低", medium: "中", high: "高", xhigh: "很高", max: "最高" };

const COMMANDS: { name: string; args?: string; text: string }[] = [
  { name: "/stop", text: "停止施工" },
  { name: "/effort", args: "low|medium|high|xhigh|max", text: "調整思考強度（下一回合起生效）" },
  { name: "/model", args: "模型", text: "切換模型（下一回合起生效）" },
  { name: "/usage", text: "顯示這次施工用了多少 token" },
  { name: "/help", text: "列出指令" },
];

const OP_TEXT: Record<string, string> = { add: "新增", modify: "修改", delete: "刪除", install: "安裝", uninstall: "卸載", command: "指令", baseline: "接受現況" };
const STEP_TEXT: Record<string, boolean> = { snapshot: true, tests: true, retry: true, checks: true, done: true };

export default function SessionView(props: {
  client: CoreClient;
  session: CoreSession;
  cs: FlowNode;
  flow: Flow;
  names: Map<string, string>;
  version: number;
  onClose: () => void;
  onOpenBlock: (id: string) => void;
  /** 相關積木 (spec 28): this construction's blocks on the main screen. */
  onOpenRelated: () => void;
  onHighlight: (blocks: string[]) => void;
  onChanged: () => Promise<void>;
}) {
  const { client, cs, flow } = props;
  const a = cs.attrs;
  const building = a.status === "approved" || a.status === "building";
  const [events, setEvents] = useState<ActionEvent[]>([]);
  const [usage, setUsage] = useState<UsageSum | null>(null);
  const [models, setModels] = useState<{ id: string; label: string }[]>([]);
  const [text, setText] = useState("");
  const [images, setImages] = useState<ImageIn[]>([]);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const [showUsage, setShowUsage] = useState(false);
  const [showHelp, setShowHelp] = useState(false);
  const bottom = useRef<HTMLDivElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const agent = useAgent();
  const slash = useSlashMenu(
    text,
    setText,
    COMMANDS.map((c) => ({ name: c.name.slice(1), args: c.args, description: c.text, source: "local" })),
  );

  useEffect(() => {
    client.actions(cs.id).then(setEvents).catch(() => {});
    client.usage(cs.id).then(setUsage).catch(() => {});
  }, [client, cs.id, props.version]);

  // The models of the service that builds (for switching).
  useEffect(() => {
    props.session
      .llmSettings()
      .then((s) => {
        const provider = s.routes.build?.provider || s.default;
        setModels(s.presets.filter((p) => p.service === provider).map((p) => ({ id: p.model, label: p.label })));
      })
      .catch(() => {});
  }, [props.session]);

  // A block body: newer WebView2 returns a Promise from scrollIntoView, and an
  // effect must not return anything but a clean-up function.
  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "end" });
  }, [events.length]);

  const request = flow.requests.find((r) => r.id === a.request);
  const questions = flow.questions.filter((q) => q.attrs.changeSet === cs.id);
  const open = questions.filter((q) => q.attrs.status === "open");

  // Pair each tool call with its result.
  const rows = useMemo(() => {
    const out: { e: ActionEvent; result?: ActionEvent }[] = [];
    const waiting: { [tool: string]: { e: ActionEvent; result?: ActionEvent }[] } = {};
    for (const e of events) {
      const kind = e.payload.kind;
      if (e.type === "ToolActionRecorded" && kind === "tool") {
        const row = { e };
        out.push(row);
        (waiting[e.payload.tool] ??= []).push(row);
      } else if (e.type === "ToolActionRecorded" && (kind === "result" || kind === "error") && waiting[e.payload.tool]?.length) {
        waiting[e.payload.tool].shift()!.result = e;
      } else if (e.type !== "LLMUsage") {
        out.push({ e });
      }
    }
    return out;
  }, [events]);

  const run = async (fn: () => Promise<unknown>, done?: string) => {
    setBusy(true);
    setNote(null);
    try {
      await fn();
      if (done) setNote(done);
      await props.onChanged();
    } catch (e) {
      setNote(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const command = (line: string) => {
    const [name, arg = ""] = line.trim().split(/\s+/, 2);
    switch (name) {
      case "/stop":
        return run(() => client.stop(cs.id), "已停止施工");
      case "/effort":
        if (!EFFORTS.includes(arg)) return setNote(`/effort 要接 ${EFFORTS.join("、")}`);
        return run(() => client.tune(cs.id, arg, ""), `思考強度改成「${EFFORT_TEXT[arg]}」`);
      case "/model":
        if (!arg) return setNote("/model 要接模型名稱，例如 " + (models[0]?.id ?? "claude-opus-5-5"));
        return run(() => client.tune(cs.id, "", arg), `模型改成 ${arg}`);
      case "/usage":
        return setShowUsage((v) => !v);
      case "/help":
        return setShowHelp((v) => !v);
    }
    // The agent's own commands run on the project's conversation (R3).
    if (agent.commandOf(line)) return agent.run(line.trim());
    setNote(`不認得的指令 ${name}，輸入 /help 看指令`);
  };

  const send = () => {
    if (busy) return; // the box stays open for typing; sending waits
    const t = text.trim();
    if (t.startsWith("/")) {
      command(t);
      setText("");
      return;
    }
    if (!t && images.length === 0) return;
    const pics = images;
    setText("");
    setImages([]);
    if (building) return run(() => client.say(cs.id, t, pics));
    // Not running: it becomes a new request for the same features.
    const scope: string[] = a.scope ?? (a.items ?? []).map((it: any) => it.block);
    return run(() => client.request(t || "（見圖片）", scope, pics), "已送出新的需求，提案出來後在「工作」分頁批准");
  };

  const addFiles = (files: FileList | File[]) => {
    for (const f of Array.from(files)) {
      if (!f.type.startsWith("image/")) continue;
      const reader = new FileReader();
      reader.onload = () => {
        const data = String(reader.result).split(",")[1] ?? "";
        setImages((list) => [...list, { mediaType: f.type, data }]);
      };
      reader.readAsDataURL(f);
    }
  };


  return (
    <div className="session">
      <div className="session-head">
        <div className="session-title">
          <b>{a.goal}</b>
          <span className={`chip status-${a.status}`}>{statusText(a.status)}</span>
        </div>
        <div className="session-controls">
          <label title="思考強度：越高越仔細，也越花錢；下一回合起生效">
            思考
            <select value={a.effort || "high"} disabled={busy} onChange={(e) => run(() => client.tune(cs.id, e.target.value, ""))}>
              {EFFORTS.map((x) => (
                <option key={x} value={x}>
                  {EFFORT_TEXT[x]}
                </option>
              ))}
            </select>
          </label>
          <label title="這次施工用的模型；下一回合起生效">
            模型
            <select value={a.model || ""} disabled={busy} onChange={(e) => e.target.value && run(() => client.tune(cs.id, "", e.target.value))}>
              <option value="">預設</option>
              {models.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.label}
                </option>
              ))}
            </select>
          </label>
          {usage && (
            <button className="usage-chip" onClick={() => setShowUsage((v) => !v)} title="這次施工用了多少 token（含規劃）">
              {tokens(usage.total)} tokens
            </button>
          )}
          <button onClick={props.onOpenRelated} title="在主畫面只看這次施工的積木，和跟它們相連的積木">
            相關積木
          </button>
          {building && (
            <button className="danger" disabled={busy} onClick={() => run(() => client.stop(cs.id), "已停止施工")}>
              停止
            </button>
          )}
          <button className="close" onClick={props.onClose} title="關閉對話">
            <IconClose size={14} />
          </button>
        </div>
        {showUsage && usage && <UsageDetail usage={usage} />}
      </div>

      <div className="session-log">
        {request && (
          <div className="msg user">
            <div className="who">你</div>
            <div className="bubble">
              <Clamp text={String(request.attrs.text ?? "")} />
              <Pictures client={client} list={request.attrs.images} />
            </div>
          </div>
        )}
        {a.notice && <div className="msg system notice">{a.notice}</div>}
        <div className="msg system">
          提案：{a.goal}（{(a.items ?? []).length} 個積木要改{(a.newSentences ?? []).length ? `、${a.newBlocks.length} 個新功能` : ""}）
          {(a.scope ?? []).length > 0 && `，鎖定在「${a.scope.map((id: string) => props.names.get(id) ?? id).join("」「")}」`}
        </div>

        {rows.map(({ e, result }) => (
          <Row key={e.seq} e={e} result={result} client={client} names={props.names} onOpenBlock={props.onOpenBlock} onHighlight={props.onHighlight} />
        ))}

        {questions.filter((q) => q.attrs.status === "answered").length > 0 && (
          <div className="msg system">
            <Expand summary={`已回答的問題（${questions.filter((q) => q.attrs.status === "answered").length}）`}>
              {questions
                .filter((q) => q.attrs.status === "answered")
                .map((q) => (
                  <div key={q.id} className="answered-q">
                    <DocText text={String(q.attrs.text ?? "")} /> → <b>{q.attrs.answer}</b>
                  </div>
                ))}
            </Expand>
          </div>
        )}
        {(a.status === "built" || a.status === "failed" || a.status === "confirmed") && (
          <div className={`msg system result ${a.status}`}>
            {statusText(a.status)}
            {a.result?.summary ? (
              <>
                ：<DocText text={a.result.summary} />
              </>
            ) : (
              ""
            )}
          </div>
        )}
        <div ref={bottom} />
      </div>

      {open.length > 0 && (
        <div className="session-questions">
          {open.map((q) => (
            <QuestionBox key={q.id} q={q} busy={busy} onAnswer={(ans) => run(() => client.answer(q.id, ans))} />
          ))}
        </div>
      )}

      <div className="session-input" onDragOver={(e) => e.preventDefault()} onDrop={(e) => (e.preventDefault(), addFiles(e.dataTransfer.files))}>
        {note && <div className="hint">{note}</div>}
        {showHelp && (
          <ul className="help">
            {COMMANDS.map((c) => (
              <li key={c.name}>
                <code>
                  {c.name}
                  {c.args ? ` ${c.args}` : ""}
                </code>{" "}
                {c.text}
              </li>
            ))}
          </ul>
        )}
        {images.length > 0 && (
          <div className="thumbs">
            {images.map((img, i) => (
              <span key={i} className="thumb">
                <img src={`data:${img.mediaType};base64,${img.data}`} alt="" />
                <button onClick={() => setImages((list) => list.filter((_, j) => j !== i))}><IconClose size={12} /></button>
              </span>
            ))}
          </div>
        )}
        <div className="row">
          <textarea
            rows={2}
            value={text}
            placeholder={building ? "跟施工者說話（可以貼上圖片），/ 開指令選單" : "施工已結束：在這裡寫的會成為新的需求（同樣的功能範圍）"}
            onChange={(e) => setText(e.target.value)}
            onPaste={(e) => {
              const files = Array.from(e.clipboardData.items)
                .filter((it) => it.type.startsWith("image/"))
                .map((it) => it.getAsFile())
                .filter((f): f is File => !!f);
              if (files.length) {
                e.preventDefault();
                addFiles(files);
              }
            }}
            onKeyDown={(e) => {
              if (!composing(e) && slash.onKey(e)) return;
              if (e.key === "Enter" && !e.shiftKey && !composing(e)) {
                e.preventDefault();
                send();
              }
            }}
          />
          {slash.menu}
          <div className="col">
            <button onClick={() => fileInput.current?.click()} title="附上圖片">
              <IconFile size={14} />
            </button>
            <button className="primary" disabled={busy || (!text.trim() && images.length === 0)} onClick={send}>
              送出
            </button>
          </div>
          <input ref={fileInput} type="file" accept="image/png,image/jpeg,image/gif,image/webp" multiple hidden onChange={(e) => e.target.files && addFiles(e.target.files)} />
        </div>
      </div>
    </div>
  );
}

function statusText(s: string) {
  return (
    {
      waiting_answers: "等你回答",
      proposed: "等你批准",
      approved: "準備施工",
      building: "施工中",
      built: "施工完成，等你接受",
      failed: "施工沒有成功",
      confirmed: "已確認",
      rejected: "已退回",
      undone: "已撤回",
      done: "已套用",
      superseded: "已被新提案取代",
    }[s] ?? s
  );
}

function tokens(n: number) {
  return n >= 1_000_000 ? `${(n / 1_000_000).toFixed(1)}M` : n >= 1000 ? `${(n / 1000).toFixed(1)}k` : String(n);
}

function UsageDetail({ usage }: { usage: UsageSum }) {
  const t = usage.tokens;
  return (
    <div className="usage-detail">
      <div>
        模型呼叫 {usage.calls} 次：輸入 {tokens(t.inputTokens)}、輸出 {tokens(t.outputTokens)}、快取讀取 {tokens(t.cacheRead ?? 0)}、快取寫入 {tokens(t.cacheWrite ?? 0)}
      </div>
      <div>共 {tokens(usage.total)} tokens</div>
      {Object.entries(usage.byModelTokens).map(([m, n]) => (
        <div key={m} className="hint">
          {m || "（未知模型）"}：{tokens(n)} tokens
        </div>
      ))}
    </div>
  );
}

function Row(props: {
  e: ActionEvent;
  result?: ActionEvent;
  client: CoreClient;
  names: Map<string, string>;
  onOpenBlock: (id: string) => void;
  onHighlight: (blocks: string[]) => void;
}) {
  const { e, result } = props;
  const p = e.payload;
  const [open, setOpen] = useState(false);
  switch (e.type) {
    case "UserSaid":
      return (
        <div className="msg user">
          <div className="who">你</div>
          <div className="bubble">
            <Clamp text={String(p.text ?? "")} />
            <Pictures client={props.client} list={p.images} />
          </div>
        </div>
      );
    case "SessionTuned":
      return (
        <div className="msg system">
          {p.effort ? `思考強度改成「${EFFORT_TEXT[p.effort] ?? p.effort}」` : ""}
          {p.effort && p.model ? "、" : ""}
          {p.model ? `模型改成 ${p.model}` : ""}
        </div>
      );
    case "BuildProgress":
      return STEP_TEXT[p.step] ? <div className="msg system">{p.message}</div> : null;
    case "HandGate":
      if (p.decision === "allow" && p.by !== "user") return null;
      return (
        <div className={`msg system gate ${p.decision}`}>
          <IconHand size={13} /> {p.by === "user" ? `你回答「${p.answer}」：` : p.decision === "deny" ? "TealPrint 拒絕：" : "要你決定："}
          <code>{p.command}</code> <span className="hint">{p.reason}</span>
        </div>
      );
    case "ChangeMarked":
      return (
        <div className="msg mark" onMouseEnter={() => props.onHighlight(p.blocks ?? [])} onMouseLeave={() => props.onHighlight([])}>
          <span className={`op ${p.op}`}>{OP_TEXT[p.op] ?? p.op}</span> {p.label || p.path || p.command}
          {(p.blocks ?? []).map((b: string) => (
            <button key={b} className="chip block" onClick={() => props.onOpenBlock(b)}>
              {props.names.get(b) ?? b}
            </button>
          ))}
        </div>
      );
    case "ToolActionRecorded":
      if (p.kind === "text") {
        return (
          <div className="msg agent">
            <div className="who">施工者</div>
            <div className="bubble">
              <Clamp markdown text={String(p.detail || p.summary || "")} />
            </div>
          </div>
        );
      }
      if (p.kind === "tool") {
        const r = result?.payload;
        return (
          <div className={`msg tool ${result?.payload.kind === "error" ? "error" : ""}`}>
            <button className="tool-head" onClick={() => setOpen((v) => !v)}>
              <span className="tool-name">{p.tool}</span> <span className="tool-arg">{p.summary}</span>
              {r && <span className="tool-result">{r.kind === "error" ? "失敗：" : ""}{r.summary}</span>}
            </button>
            {r && <Pictures client={props.client} list={r.images} />}
            {open && r?.detail && (
              <div className="tool-open">
                <Shut onClick={() => setOpen(false)} />
                <pre className="tool-detail">{r.detail}</pre>
              </div>
            )}
          </div>
        );
      }
      if (p.kind === "error" || p.kind === "result") {
        return <div className="msg tool">{p.summary}</div>;
      }
      return null;
  }
  return null;
}

// Pictures kept as objects, fetched with the session's token.
function Pictures({ client, list }: { client: CoreClient; list?: { object: string; mediaType: string }[] }) {
  const [urls, setUrls] = useState<string[]>([]);
  useEffect(() => {
    let alive = true;
    const made: string[] = [];
    Promise.all((list ?? []).map((i) => client.objectURL(i.object).catch(() => "")))
      .then((u) => {
        made.push(...u.filter(Boolean));
        if (alive) setUrls(u.filter(Boolean));
      })
      .catch(() => {});
    return () => {
      alive = false;
      made.forEach((u) => URL.revokeObjectURL(u));
    };
  }, [client, JSON.stringify(list ?? [])]);
  if (!urls.length) return null;
  return (
    <div className="pictures">
      {urls.map((u) => (
        <img key={u} src={u} alt="" />
      ))}
    </div>
  );
}
