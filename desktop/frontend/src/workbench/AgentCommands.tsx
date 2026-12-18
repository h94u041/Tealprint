import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { Browser } from "@wailsio/runtime";
import type { AgentCommand, AgentInfo, AgentRun, CoreClient } from "../api/client";
import Markdown from "../Markdown";
import { composing } from "./ime";
import { errorWords } from "./errors";

// The agent's commands (R1–R4): one place that runs them on the project's
// conversation — asking first unless the command is on the project's list,
// showing that it runs, and what it brought. The command palette, the "/"
// menu of the request boxes and the Remote Control button all go through it.

const SOURCE: Record<string, string> = { builtin: "內建", project: "專案", user: "你的", skill: "skill", local: "TealPrint" };

export interface Agent {
  info: AgentInfo | null;
  /** Runs a command line ("/compact 只留決定"). */
  run: (line: string) => void;
  /** Turns Remote Control on or off. */
  remote: (on: boolean) => void;
  /** Shows (or hides) the Remote Control panel: the link, how it stands. */
  showRemote: () => void;
  /** The command a line starts with, when the agent has it. */
  commandOf: (text: string) => AgentCommand | null;
  running: string | null;
}

const none: Agent = { info: null, run: () => {}, remote: () => {}, showRemote: () => {}, commandOf: () => null, running: null };

const BRIDGE: Record<string, string> = { ready: "等手機或 claude.ai 連上", connected: "已連上", reconnecting: "重新連線中…", disconnected: "斷線了", failed: "連線失敗" };

export function openURL(url: string) {
  Browser.OpenURL(url).catch(() => window.open(url, "_blank"));
}
const AgentContext = createContext<Agent>(none);
export const useAgent = () => useContext(AgentContext);

type Ask =
  | { kind: "run"; line: string; command: string; agent: string; target: string }
  | { kind: "remote"; agent: string; target: string }

export function AgentProvider(props: { client: CoreClient | null; version: unknown; onRan: () => void; onReady?: (a: Agent) => void; children: ReactNode }) {
  const { client } = props;
  const [info, setInfo] = useState<AgentInfo | null>(null);
  const [ask, setAsk] = useState<Ask | null>(null);
  const [always, setAlways] = useState(false);
  const [running, setRunning] = useState<string | null>(null);
  const [result, setResult] = useState<(AgentRun & { line: string }) | null>(null);
  const [panel, setPanel] = useState(false);
  const [starting, setStarting] = useState(false);
  const [copied, setCopied] = useState(false);

  const load = () =>
    client
      ?.agentInfo()
      .then(setInfo)
      .catch(() => setInfo(null));
  const live = !!(info?.remote.on || info?.remote.starting || starting);
  useEffect(() => {
    load();
    // While Remote Control is on, what it asks and how it stands change
    // quickly; otherwise look now and then.
    const t = setInterval(load, live ? 2000 : 15000);
    return () => clearInterval(t);
  }, [client, props.version, live]);

  const doRun = async (line: string, confirm: boolean, alwaysToo: boolean) => {
    if (!client) return;
    setRunning(line);
    setResult(null);
    try {
      const r = await client.runAgent(line, confirm, alwaysToo);
      if (r.needsConfirm) {
        setAlways(false);
        setAsk({ kind: "run", line, command: r.command ?? "", agent: r.agent ?? "", target: r.target ?? "" });
      } else {
        setResult({ ...r, line });
        props.onRan();
      }
    } catch (e) {
      setResult({ line, error: errorWords(e) });
    } finally {
      setRunning(null);
      if (alwaysToo) load();
    }
  };

  const doRemote = async (on: boolean, confirm: boolean, alwaysToo: boolean) => {
    if (!client) return;
    if (on && (confirm || info?.direct.includes("remote-control"))) {
      setStarting(true);
      setPanel(true);
    }
    try {
      const r = await client.remoteControl(on, confirm, alwaysToo);
      if (r.needsConfirm) {
        setPanel(false);
        setAlways(false);
        setAsk({ kind: "remote", agent: r.agent ?? "", target: r.target ?? "" });
      } else if (!on) {
        setPanel(false);
      }
    } catch (e) {
      setPanel(false);
      setResult({ line: "Remote Control", error: errorWords(e) });
    } finally {
      setStarting(false);
    }
    load();
  };

  const answer = (id: string, allow: boolean) =>
    client
      ?.answerRemote(id, allow)
      .catch((e) => setResult({ line: "Remote Control", error: errorWords(e) }))
      .finally(load);

  const commandOf = (text: string) => {
    const m = /^\/(\S+)/.exec(text.trim());
    return (m && info?.commands.find((c) => c.name === m[1])) || null;
  };

  const value: Agent = {
    info,
    running,
    commandOf,
    run: (line) => doRun(line, false, false),
    remote: (on) => doRemote(on, false, false),
    showRemote: () => setPanel((v) => !v),
  };
  const rs = info?.remote;
  const asks = rs?.on ? (rs.asks ?? []) : [];
  // The command palette lives above this provider: it gets the agent this way.
  useEffect(() => props.onReady?.(value), [info, running]);

  return (
    <AgentContext.Provider value={value}>
      {props.children}
      {ask && (
        <div className="agent-modal" role="dialog" aria-label="確認 agent 指令">
          <div className="agent-card">
            <div className="agent-title">{ask.kind === "run" ? `執行 /${ask.command}？` : "開啟 Remote Control？"}</div>
            {ask.kind === "run" ? (
              <>
                <code className="agent-line">{ask.line}</code>
                <div className="hint">
                  由 {ask.agent} 在「{ask.target}」上執行，結果會成為這個對話的一輪。
                </div>
              </>
            ) : (
              <div className="hint">
                {ask.agent} 會在背景以 Remote Control 接續「{ask.target}」，不開視窗。之後可以在 claude.ai/code 或 Claude 手機 App 找到這個名字接手；它要動檔案或執行指令時，會在這裡（和手機上）先問你。再按一次狀態列的 Remote Control 可以看連結或關閉。
              </div>
            )}
            <label className="agent-always">
              <input type="checkbox" checked={always} onChange={(e) => setAlways(e.target.checked)} /> 以後這個指令直接執行，不再問（可以在「專案 › 施工者的手」改回）
            </label>
            <div className="row">
              <button onClick={() => setAsk(null)}>取消</button>
              <button
                className="primary"
                onClick={() => {
                  const a = ask;
                  setAsk(null);
                  if (a.kind === "run") doRun(a.line, true, always);
                  else doRemote(true, true, always);
                }}
              >
                {ask.kind === "run" ? "執行" : "開啟"}
              </button>
            </div>
          </div>
        </div>
      )}
      {(panel || asks.length > 0) && (
        <div className="remote-panel" role="region" aria-label="Remote Control">
          {panel && (
            <div className="remote-card">
              <div className="remote-card-head">
                <span className={`remote-dot ${rs?.on ? "lit" : ""}`} />
                <b>Remote Control</b>
                <span className="hint">
                  {starting || rs?.starting ? "啟動中…（第一次可能要十幾秒）" : rs?.on ? (BRIDGE[rs.bridge ?? ""] ?? rs.bridge ?? "開著") : rs?.ended || "關著"}
                </span>
                <button className="link" onClick={() => setPanel(false)} aria-label="收起">
                  收起
                </button>
              </div>
              {rs?.on && rs.url && (
                <>
                  <div className="hint">
                    在手機的 Claude App（程式碼 / Code）或 claude.ai/code 找「{rs.name}」，或打開這個連結：
                  </div>
                  <code className="agent-line remote-url">{rs.url}</code>
                  <div className="row">
                    <button
                      onClick={() =>
                        navigator.clipboard
                          ?.writeText(rs.url!)
                          .then(() => {
                            setCopied(true);
                            setTimeout(() => setCopied(false), 1500);
                          })
                          .catch(() => {})
                      }
                    >
                      {copied ? "已複製" : "複製連結"}
                    </button>
                    <button onClick={() => openURL(rs.url!)}>在瀏覽器開啟</button>
                    <button className="danger" onClick={() => doRemote(false, false, false)}>
                      關閉 Remote Control
                    </button>
                  </div>
                </>
              )}
              {!rs?.on && !starting && !rs?.starting && (
                <div className="row">
                  <button className="primary" onClick={() => doRemote(true, false, false)}>
                    開啟 Remote Control
                  </button>
                </div>
              )}
            </div>
          )}
          {asks.map((a) => (
            <div className="remote-card remote-ask" key={a.id}>
              <div className="agent-title">
                Remote Control 想使用 {a.tool}
              </div>
              {a.description && <div className="hint">{a.description}</div>}
              {a.detail && <code className="agent-line">{a.detail}</code>}
              <div className="hint">從手機或 claude.ai 送來的要求；也可以在手機上回答。</div>
              <div className="row">
                <button onClick={() => answer(a.id, false)}>拒絕</button>
                <button className="primary" onClick={() => answer(a.id, true)}>
                  允許
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
      {(running || result) && (
        <div className={`agent-result ${result?.error ? "failed" : ""}`}>
          <div className="agent-result-head">
            <code>{running ?? result?.line}</code>
            {running ? <span className="hint">執行中…</span> : <button className="link" onClick={() => setResult(null)}>關閉</button>}
          </div>
          {result?.warning && <div className="warn-box">{result.warning}</div>}
          {result?.error && <div className="error-text">{result.error}</div>}
          {result?.text && (
            <div className="agent-result-body">
              <Markdown text={result.text} />
            </div>
          )}
        </div>
      )}
    </AgentContext.Provider>
  );
}

/**
 * The "/" menu of a request box: while the box holds a "/" and a name, the
 * agent's commands that match, to pick with the arrows and Enter (or Tab).
 * Returns the menu and a key handler that reports true when it took the key.
 * Local are the box's own commands (source "local"), listed first.
 */
export function useSlashMenu(text: string, setText: (t: string) => void, local: AgentCommand[] = []) {
  const { info } = useAgent();
  const [at, setAt] = useState(0);
  const [shut, setShut] = useState(false);
  const m = /^\/(\S*)$/.exec(text);
  const all = [...local, ...(info?.commands ?? []).filter((c) => !local.some((l) => l.name === c.name))];
  const list = m && !shut ? all.filter((c) => c.name.toLowerCase().includes(m[1].toLowerCase())).slice(0, 10) : [];
  useEffect(() => {
    setAt(0);
    if (!text.startsWith("/")) setShut(false);
  }, [text]);
  const pick = (c: AgentCommand) => setText(`/${c.name} `);
  const onKey = (e: React.KeyboardEvent) => {
    if (composing(e)) return false;
    if (list.length === 0) return false;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setAt((i) => (i + (e.key === "ArrowDown" ? 1 : list.length - 1)) % list.length);
      return true;
    }
    if (e.key === "Enter" || e.key === "Tab") {
      e.preventDefault();
      pick(list[at]);
      return true;
    }
    if (e.key === "Escape") {
      setShut(true);
      return true;
    }
    return false;
  };
  const menu =
    list.length > 0 ? (
      <ul className="slash-menu" role="listbox">
        {list.map((c, i) => (
          <li key={c.name} role="option" aria-selected={i === at} className={i === at ? "on" : ""} onMouseDown={(e) => (e.preventDefault(), pick(c))}>
            <span className="slash-name">/{c.name}</span>
            {c.args && <span className="slash-args">{c.args}</span>}
            <span className="slash-desc">{c.description}</span>
            <span className="slash-source">{SOURCE[c.source] ?? c.source}</span>
          </li>
        ))}
        {info?.agent && <li className="slash-foot">{info.agent} 的指令在專案的對話上執行</li>}
      </ul>
    ) : null;
  return { menu, onKey };
}

/** The status bar's Remote Control button (R3). */
// Always shown, so it can be found: without Claude Code (or a core that
// cannot tell) it says why it cannot start.
export function RemoteButton(props: { className?: string }) {
  const { info, remote, showRemote } = useAgent();
  const st = info?.remote ?? { on: false };
  const why = !info ? "連不到核心的 agent 指令：請重開 TealPrint（核心可能還是舊版）" : !info.canRemote ? "需要 Claude Code：這台電腦找不到 claude.exe（可用環境變數 TEALPRINT_CLAUDE 指定）" : "";
  const waiting = st.on ? (st.asks?.length ?? 0) : 0;
  return (
    <button
      className={`remote-button ${st.on ? "on" : ""} ${why ? "off" : ""} ${props.className ?? ""}`}
      disabled={!info}
      onClick={() => (st.on || st.starting ? showRemote() : remote(true))}
      title={
        why ||
        (st.on
          ? `Remote Control 開著：在 claude.ai/code 或手機 App 找「${st.name}」接手。點一下看連結或關閉。`
          : `開啟 Remote Control：用手機或 claude.ai 接續專案的對話${st.ended ? `（上次${st.ended}）` : ""}`)
      }
    >
      <span className={`remote-dot ${st.on ? "lit" : ""}`} /> Remote Control{st.starting ? " 啟動中" : st.on ? " 開著" : ""}
      {waiting > 0 && <span className="remote-badge">{waiting}</span>}
    </button>
  );
}
