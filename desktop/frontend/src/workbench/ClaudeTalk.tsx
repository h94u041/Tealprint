import { useEffect, useState } from "react";
import type { ConversationTurn, CoreClient } from "../api/client";
import Markdown from "../Markdown";
import Clamp from "./Clamp";
import { IconChevron } from "./Icons";
import { errorWords } from "./errors";

// AI 對話紀錄 (C3): the conversation Claude Code keeps for an object — a
// block, or the project — when a subscription is used. Every turn is one line,
// what it was about and when (U5); a click opens what TealPrint sent, what it
// brought (new marks, confirmed constructions, or for the project what the
// block conversations said), the reply and the tools it used. The session can
// be continued in Claude Code itself. With `strip` the whole conversation is
// one line on the upper edge of the box below it, and opens upward on a click.

/** A turn's subject: the first line of what it said, or of what it was sent. */
function subject(t: ConversationTurn): string {
  const first = (s?: string) => (s ?? "").split("\n").map((l) => l.replace(/^[#>*\-\s]+/, "").trim()).find(Boolean) ?? "";
  return t.error ? `失敗：${first(t.error)}` : first(t.gist) || (t.reply && !t.reply.trimStart().startsWith("{") ? first(t.reply) : "") || first(t.sent) || t.label;
}

/** When, short: the time today, else the date and time. */
function when(at: string): string {
  const d = new Date(at);
  const today = new Date().toDateString() === d.toDateString();
  return today ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : d.toLocaleString([], { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** One part of a turn in full, to read and to copy. */
function Part(props: { title: string; text: string; markdown?: boolean }) {
  const [copied, setCopied] = useState(false);
  return (
    <section className="tv-part">
      <div className="tv-part-head">
        <b>{props.title}</b>
        <button
          className="link"
          onClick={() =>
            navigator.clipboard
              ?.writeText(props.text)
              .then(() => {
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              })
              .catch(() => {})
          }
        >
          {copied ? "已複製" : "複製"}
        </button>
      </div>
      {props.markdown ? (
        <div className="tv-text">
          <Markdown text={props.text} />
        </div>
      ) : (
        <pre className="tv-text">{props.text}</pre>
      )}
    </section>
  );
}

/** A turn in full (item 8): everything it sent and brought, nothing folded. */
function TurnView({ t, onClose }: { t: ConversationTurn; onClose: () => void }) {
  useEffect(() => {
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", esc);
    return () => window.removeEventListener("keydown", esc);
  }, [onClose]);
  const u = t.usage;
  return (
    <div className="agent-modal" role="dialog" aria-label="這一輪的完整內容" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="turn-view">
        <div className="tv-head">
          <b>{subject(t)}</b>
          <button className="link" onClick={onClose}>
            關閉
          </button>
        </div>
        <div className="tv-meta">
          <span>{new Date(t.at).toLocaleString()}</span>
          {t.model && <span>模型 {t.model}</span>}
          <span>
            輸入 {u.inputTokens.toLocaleString()} · 輸出 {u.outputTokens.toLocaleString()}
            {u.cacheRead ? ` · 快取讀 ${u.cacheRead.toLocaleString()}` : ""}
            {u.cacheWrite ? ` · 快取寫 ${u.cacheWrite.toLocaleString()}` : ""}
          </span>
          <span title="在 Claude Code 用 --resume 接續">對話 {t.session}</span>
        </div>
        <div className="tv-body">
          {t.error && <Part title="錯誤" text={t.error} />}
          {t.sent && <Part title="送出的內容" text={t.sent} />}
          {t.brought && <Part title="帶入的變化" text={t.brought} />}
          {t.gist && <Part title="回覆" text={t.gist} markdown />}
          {t.reply && <Part title={t.gist ? "原始回覆（結構化）" : "回覆"} text={t.reply} markdown={!t.gist} />}
          {t.tools && t.tools.length > 0 && <Part title="用了的工具" text={t.tools.join("\n")} />}
        </div>
      </div>
    </div>
  );
}

function Turn({ t }: { t: ConversationTurn }) {
  const [open, setOpen] = useState(false);
  const [full, setFull] = useState(false);
  return (
    <li className={`ct-turn ${t.error ? "failed" : ""} ${open ? "open" : ""}`}>
      <button className="ct-line" onClick={() => setOpen((v) => !v)} aria-expanded={open} title={open ? "收起" : "展開這一輪"}>
        <IconChevron size={12} open={open} />
        <span className="ct-subject">{subject(t)}</span>
        <span className="ct-time">{when(t.at)}</span>
      </button>
      {open && (
        <div className="ct-body">
          <div className="ct-meta">
            {new Date(t.at).toLocaleString()} {t.model ? `· ${t.model}` : ""} · {t.usage.inputTokens + t.usage.outputTokens} tokens
            <button className="link ct-full" onClick={() => setFull(true)}>
              看完整內容
            </button>
          </div>
          {t.brought && <Clamp className="ct-brought" pre prefix="帶入的變化：" text={t.brought} />}
          {t.sent && <Clamp className="ct-sent" pre prefix="TealPrint：" text={t.sent} />}
          {t.reply &&
            (t.gist ? (
              <>
                <Clamp className="ct-reply" text={t.gist} />
                <Clamp className="ct-sent" pre prefix="原始回覆（結構化）：" text={t.reply} />
              </>
            ) : (
              <Clamp className="ct-reply" text={t.reply} />
            ))}
          {t.tools && t.tools.length > 0 && <div className="hint">用了工具：{t.tools.join("、")}（由 TealPrint 照規則執行）</div>}
          {t.error && <div className="error-text">{t.error}</div>}
        </div>
      )}
      {full && <TurnView t={t} onClose={() => setFull(false)} />}
    </li>
  );
}

export default function ClaudeTalk(props: { client: CoreClient; object: string; version: unknown; strip?: boolean }) {
  const { client, object } = props;
  const [turns, setTurns] = useState<ConversationTurn[] | null>(null);
  const [dir, setDir] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [open, setOpen] = useState(false);

  useEffect(() => {
    client
      .conversation(object)
      .then((r) => {
        setTurns(r.turns);
        setDir(r.dir);
      })
      .catch((e) => setError(errorWords(e)));
  }, [client, object, props.version]);

  // The strip says nothing until there is something to say.
  if (props.strip && (error || !turns || turns.length === 0)) return null;
  if (error) return <div className="error-text">{error}</div>;
  if (!turns) return <div className="hint">載入中…</div>;
  if (turns.length === 0) return <div className="hint">還沒有。用 Claude 訂閱（經由 Claude Code 代勞）時，這裡會記下每一輪。</div>;

  const session = turns[turns.length - 1].session;
  const command = `cd "${dir}"; claude --resume ${session}`;
  const copy = () => {
    navigator.clipboard?.writeText(command).then(() => setCopied(true));
    setTimeout(() => setCopied(false), 1500);
  };
  const tokens = turns.reduce((n, t) => n + t.usage.inputTokens + t.usage.outputTokens, 0);
  const last = turns[turns.length - 1];

  const list = (
    <div className="claude-talk">
      <div className="ct-head">
        <span className="hint">
          {turns[0].label} · {turns.length} 輪 · {tokens.toLocaleString()} tokens（訂閱）
        </span>
        <button className="link" onClick={copy} title={command}>
          {copied ? "已複製" : "在 Claude Code 接續"}
        </button>
      </div>
      <ol className="ct-turns">
        {/* Newest first in the strip: it opens upward, next to where you type. */}
        {(props.strip ? [...turns].reverse() : turns).map((t) => (
          <Turn key={t.seq} t={t} />
        ))}
      </ol>
    </div>
  );
  if (!props.strip) return list;

  return (
    <div className={`ct-strip ${open ? "open" : ""}`}>
      {open && <div className="ct-strip-body">{list}</div>}
      <button className="ct-strip-line" onClick={() => setOpen((v) => !v)} aria-expanded={open} title={open ? "收起 Claude Code 對話" : "展開 Claude Code 對話"}>
        <IconChevron size={12} className="ct-strip-chevron" open={open} />
        <b>Claude Code</b>
        <span className="ct-subject">{subject(last)}</span>
        <span className="ct-time">
          {when(last.at)} · {turns.length} 輪
        </span>
      </button>
    </div>
  );
}
