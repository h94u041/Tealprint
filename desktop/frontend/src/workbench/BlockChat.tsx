import { useEffect, useMemo, useRef, useState } from "react";
import type { ChatAbout, ChatMessage, CoreClient, Flow } from "../api/client";
import Markdown from "../Markdown";
import { DocText } from "./DocRefs";
import { composing } from "./ime";
import ModelMenu from "./ModelMenu";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// 積木對話 (E9): a conversation like any other — analyze, propose, construct —
// whose object is one block; its marks and label go with every turn. The AI
// only reads; what it proposes waits here until you send it, and then goes
// through the usual proposal and confirmation levels.

const CS_STATUS: Record<string, string> = {
  waiting_answers: "等你回答",
  proposed: "等你批准",
  approved: "已批准",
  building: "施工中",
  built: "施工完成，等你接受",
  confirmed: "已確認",
  failed: "失敗",
  rejected: "已拒絕",
  undone: "已撤回",
};

// The same conversation about a verification (驗證對話, spec 28): the
// verification, its construction and the blocks it checks go with every turn;
// 「載入實現原理」 asks how it works; a proposal starts from the verification.
const PRINCIPLE = "請說明這個驗證背後的實現原理：相關的程式碼在哪些檔案與函式、它們怎麼運作，以及驗證時要注意什麼。";

export default function BlockChat(props: {
  blockId: string;
  name: string;
  client: CoreClient;
  flow: Flow | null;
  version: number;
  /** What the conversation is about: a block (default) or a verification. */
  about?: ChatAbout;
  onOpenSession: (changeSet: string) => void;
  onOpenWork: () => void;
}) {
  const { client, blockId } = props;
  const about = props.about ?? "blocks";
  const verification = about === "verifications";
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [busy, setBusy] = useState(false);
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const log = useRef<HTMLDivElement>(null);
  const [pick, setPick] = useState({ n: 0, query: "" });
  const session = useMemo(() => client.session(), [client]);

  const load = () =>
    client
      .chat(blockId, undefined, about)
      .then((r) => {
        setMessages(r.messages);
        setBusy(r.busy);
      })
      .catch((e) => setError(errorWords(e)));

  useEffect(() => {
    load();
  }, [blockId, props.version]);
  // While the AI is answering, look again now and then.
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(load, 1200);
    return () => clearInterval(t);
  }, [busy, blockId]);
  useEffect(() => {
    log.current?.scrollTo({ top: log.current.scrollHeight });
  }, [messages.length, busy]);

  const say = async (preset?: string) => {
    const t = (preset ?? text).trim();
    if (!t) return;
    const m = /^\/model(?:\s+(.*))?$/.exec(t);
    if (m) {
      // /model opens the picker for talking (item 1), with what follows as the search.
      setPick((p) => ({ n: p.n + 1, query: m[1] ?? "" }));
      setText("");
      return;
    }
    setError(null);
    try {
      await client.chatSay(blockId, t, about);
      if (!preset) setText("");
      setBusy(true);
      await load();
    } catch (e) {
      setError(errorWords(e));
    }
  };
  const send = async (m: ChatMessage) => {
    setError(null);
    try {
      await client.chatSend(blockId, m.seq, about);
      await load();
      props.onOpenWork();
    } catch (e) {
      setError(errorWords(e));
    }
  };

  return (
    <div className="session block-chat">
      <div className="session-head">
        <div className="session-title">
          <b>
            {verification ? "驗證對話" : "積木對話"}：{props.name}
          </b>
        </div>
        <div className="session-controls">
          <span>
            {verification
              ? "這個驗證、它的施工與相關積木會帶進每一則；AI 只會讀，要修正時會提出需求，等你送出。"
              : "這個積木的施工標記會帶進每一則；AI 只會讀，要改動時會提出需求，等你送出。"}
          </span>
          {verification && (
            <button className="vsc-button secondary" disabled={busy} onClick={() => say(PRINCIPLE)} title="請 AI 讀相關的程式碼，說明這個驗證背後怎麼做到的">
              載入實現原理
            </button>
          )}
          {busy && (
            <button className="danger" onClick={() => client.chatStop(blockId, about).then(load)}>
              停止
            </button>
          )}
        </div>
      </div>
      <div className="session-log" ref={log}>
        {messages.length === 0 && (
          <div className="msg system">
            {verification ? "問問這個驗證：怎麼執行、去哪裡看、看到什麼才算對；按上面的「載入實現原理」看它背後怎麼做到的。" : "問問這個積木：它做了什麼、為什麼這樣做、要怎麼改。"}
          </div>
        )}
        {messages.map((m) => {
          switch (m.role) {
            case "user":
              return (
                <div key={m.seq} className="msg user">
                  <div className="who">你</div>
                  <div className="bubble">
                    <DocText text={m.text} />
                  </div>
                </div>
              );
            case "assistant":
              return (
                <div key={m.seq} className="msg agent">
                  <div className="who">TealPrint AI</div>
                  <div className="bubble chat-text">
                    <Markdown text={m.text} />
                  </div>
                </div>
              );
            case "proposal": {
              const cs = m.request ? props.flow?.changeSets.find((c) => c.attrs.request === m.request) : undefined;
              return (
                <div key={m.seq} className="msg chat-proposal">
                  <div className="who">{verification ? "提議的需求（以這個驗證為起點）" : m.build ? "提議直接施工（鎖定在這個積木）" : "提議的需求（鎖定在這個積木）"}</div>
                  <div className="bubble">
                    <DocText text={m.text} />
                  </div>
                  {m.request ? (
                    <div className="row">
                      <span className="hint">已送出{cs ? `：${CS_STATUS[cs.attrs.status] ?? cs.attrs.status}` : "，規劃中…"}</span>
                      {cs && (
                        <button className="link" onClick={() => props.onOpenSession(cs.id)}>
                          看施工對話
                        </button>
                      )}
                    </div>
                  ) : (
                    <div className="row">
                      <button className="vsc-button" onClick={() => send(m)}>
                        {m.build && !verification ? "施工" : "送出需求"}
                      </button>
                      <span className="hint">{m.build && !verification ? "按了就是批准；牽涉其他積木、重大或高風險時仍會問你" : "TealPrint 會先整理成提案，依提問程度決定要不要問你"}</span>
                    </div>
                  )}
                </div>
              );
            }
            case "error":
              return (
                <div key={m.seq} className="msg system error-text">
                  {m.text}
                </div>
              );
          }
          return null;
        })}
        {busy && <div className="msg system">TealPrint AI 正在看…</div>}
      </div>
      <div className="session-input">
        {error && <ErrorLine text={error} />}
        <div className="row">
          <textarea
            rows={2}
            value={text}
            placeholder={`對「${props.name}」說…（Ctrl+Enter 送出）`}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && e.ctrlKey && !composing(e)) say();
            }}
          />
          <button className="primary" disabled={busy || !text.trim()} onClick={() => say()}>
            送出
          </button>
        </div>
        <ModelMenu session={session} purpose="chat" compact openWith={pick} />
      </div>
    </div>
  );
}
