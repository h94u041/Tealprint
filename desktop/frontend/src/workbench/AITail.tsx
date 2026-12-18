import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import type { CoreClient, LiveEntry } from "../api/client";
import { IconClose } from "./Icons";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// The tail of a queue item's interaction with the AI (spec 23): hovering the
// AI chip shows it, word by word while it runs; a click pins it (scroll,
// select, copy); another click or Esc closes it. The window belongs to the
// queue, not to a card: a pinned one stays when its planning becomes a
// proposal.

type Mode = "tidy" | "raw";
const MODE_KEY = "tealprint.tail.mode";

function savedMode(): Mode {
  try {
    return localStorage.getItem(MODE_KEY) === "raw" ? "raw" : "tidy";
  } catch {
    return "tidy";
  }
}

/** A piece of the tidy view: the pieces that continue one another, joined. */
interface Part {
  key: string;
  kind: string;
  text: string;
  at: string;
}

function tidy(entries: LiveEntry[]): Part[] {
  const out: Part[] = [];
  entries.forEach((e, i) => {
    const kind = e.kind ?? "";
    if (!kind) return; // a raw line only
    const last = out[out.length - 1];
    if (last && e.delta && last.kind === kind && last.key.startsWith(e.call + "/")) {
      last.text += e.text ?? "";
      return;
    }
    out.push({ key: `${e.call}/${i}`, kind, text: e.text ?? "", at: e.at });
  });
  return out.filter((p) => p.kind === "call" || p.text.trim() !== "");
}

function rawText(entries: LiveEntry[]): string {
  const lines: string[] = [];
  for (const e of entries) {
    if (e.kind === "call") lines.push(`── ${e.text} · ${clock(e.at)} ──`);
    else if (e.kind === "sent") lines.push(`→ ${e.text}`);
    else if (e.raw) lines.push(e.raw);
    else if (e.kind === "done" || e.kind === "error") lines.push(`← ${e.text}`);
  }
  return lines.join("\n");
}

function tidyText(parts: Part[]): string {
  return parts.map((p) => (p.kind === "call" ? `── ${p.text} ──` : `［${LABEL[p.kind] ?? p.kind}］${p.text}`)).join("\n\n");
}

const LABEL: Record<string, string> = {
  sent: "TealPrint 送出",
  thinking: "思考",
  text: "AI",
  tool: "工具",
  result: "結果",
  done: "結束",
  error: "錯誤",
};

function clock(at: string): string {
  const d = new Date(at);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleTimeString("zh-TW", { hour12: false });
}

/** A long piece shows its first lines until opened. */
function Folded({ text, lines }: { text: string; lines: number }) {
  const [open, setOpen] = useState(false);
  const all = text.split("\n");
  if (all.length <= lines + 1 || open) {
    return (
      <>
        <pre>{text}</pre>
        {open && (
          <button className="link" onClick={() => setOpen(false)}>
            收起
          </button>
        )}
      </>
    );
  }
  return (
    <>
      <pre>{all.slice(0, lines).join("\n")}</pre>
      <button className="link" onClick={() => setOpen(true)}>
        展開其餘 {all.length - lines} 行
      </button>
    </>
  );
}

interface Shown {
  id: string;
  pinned: boolean;
  running: boolean;
  left: number;
  top: number;
}

interface Host {
  shown: Shown | null;
  hover: (id: string, el: HTMLElement, running: boolean) => void;
  leave: () => void;
  stay: () => void;
  toggle: (id: string, el: HTMLElement, running: boolean) => void;
  update: (id: string, running: boolean) => void;
  close: () => void;
}

const TailHost = createContext<Host | null>(null);

const WIDTH = 560;

/** Beside the sidebar (or the chip), inside the window. */
function placeFor(el: HTMLElement): { left: number; top: number } {
  const r = el.getBoundingClientRect();
  const side = el.closest(".sidebar")?.getBoundingClientRect();
  const width = Math.min(WIDTH, window.innerWidth - 16);
  const height = Math.min(520, window.innerHeight * 0.7);
  let left = (side ? side.right : r.right) + 8;
  if (left + width > window.innerWidth - 8) left = Math.max(8, window.innerWidth - width - 8);
  const top = Math.max(8, Math.min(r.top - 40, window.innerHeight - height - 8));
  return { left, top };
}

/** Holds the tail window of the queue. */
export function TailProvider({ client, children }: { client: CoreClient; children: ReactNode }) {
  const [shown, setShown] = useState<Shown | null>(null);
  const closing = useRef<number | undefined>(undefined);
  const opening = useRef<number | undefined>(undefined);
  useEffect(
    () => () => {
      window.clearTimeout(closing.current);
      window.clearTimeout(opening.current);
    },
    [],
  );
  const hover = useCallback((id: string, el: HTMLElement, running: boolean) => {
    window.clearTimeout(closing.current);
    window.clearTimeout(opening.current);
    opening.current = window.setTimeout(() => setShown((s) => (s?.pinned ? s : { id, pinned: false, running, ...placeFor(el) })), 120);
  }, []);
  const leave = useCallback(() => {
    window.clearTimeout(opening.current);
    closing.current = window.setTimeout(() => setShown((s) => (s?.pinned ? s : null)), 350);
  }, []);
  const stay = useCallback(() => window.clearTimeout(closing.current), []);
  const toggle = useCallback((id: string, el: HTMLElement, running: boolean) => {
    window.clearTimeout(opening.current);
    setShown((s) => (s?.pinned && s.id === id ? null : { id, pinned: true, running, ...placeFor(el) }));
  }, []);
  const update = useCallback((id: string, running: boolean) => setShown((s) => (s && s.id === id && s.running !== running ? { ...s, running } : s)), []);
  const close = useCallback(() => setShown(null), []);
  const host = useMemo(() => ({ shown, hover, leave, stay, toggle, update, close }), [shown, hover, leave, stay, toggle, update, close]);
  return (
    <TailHost.Provider value={host}>
      {children}
      {shown && createPortal(<TailWindow key={shown.id} client={client} shown={shown} host={host} />, document.body)}
    </TailHost.Provider>
  );
}

/** The AI chip of a queue card. */
export default function AITail({ id, running }: { id: string; running: boolean }) {
  const host = useContext(TailHost);
  const chip = useRef<HTMLButtonElement>(null);
  const update = host?.update;
  useEffect(() => {
    update?.(id, running);
    return () => update?.(id, false); // its card is gone: the planning or construction ended
  }, [update, id, running]);
  if (!host) return null;
  const pinned = host.shown?.pinned === true && host.shown.id === id;
  return (
    <button
      ref={chip}
      className={`ai-chip ${running ? "running" : ""} ${pinned ? "pinned" : ""}`}
      title={pinned ? "再點一下或按 Esc 關閉" : "滑過看與 AI 的互動；點一下釘住"}
      aria-expanded={host.shown?.id === id}
      onMouseEnter={() => chip.current && host.hover(id, chip.current, running)}
      onMouseLeave={host.leave}
      onClick={(e) => {
        e.stopPropagation(); // not the card's fold
        if (chip.current) host.toggle(id, chip.current, running);
      }}
      onKeyDown={(e) => e.stopPropagation()}
    >
      <span className="ai-dot" />
      AI
    </button>
  );
}

function TailWindow({ client, shown, host }: { client: CoreClient; shown: Shown; host: Host }) {
  const { id, pinned, running } = shown;
  const [mode, setMode] = useState<Mode>(savedMode);
  const [entries, setEntries] = useState<LiveEntry[] | null>(null);
  const [live, setLive] = useState(false);
  const [dropped, setDropped] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const body = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const fast = useRef(running);
  fast.current = running;

  // The whole tail once, then what is new: often while it runs.
  useEffect(() => {
    let stop = false;
    let cursor = "";
    let timer: number | undefined;
    const pull = async (first: boolean) => {
      try {
        const t = await client.live(id, cursor);
        if (stop) return;
        cursor = t.cursor;
        setError(null);
        setLive(t.live);
        if (first) {
          setEntries(t.entries);
          setDropped(t.dropped);
        } else if (t.entries.length) {
          setEntries((list) => [...(list ?? []), ...t.entries]);
          if (t.dropped) setDropped((d) => d + t.dropped);
        }
        timer = window.setTimeout(() => pull(false), t.live || fast.current ? 400 : 2000);
      } catch (e) {
        if (stop) return;
        setError(errorWords(e));
        timer = window.setTimeout(() => pull(first), 2000);
      }
    };
    pull(true);
    return () => {
      stop = true;
      window.clearTimeout(timer);
    };
  }, [client, id]);

  // Pinned: Esc closes it.
  useEffect(() => {
    if (!pinned) return;
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") host.close();
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [pinned, host]);

  // The newest line stays in view, unless you scrolled up to read.
  useLayoutEffect(() => {
    const el = body.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [entries, mode]);

  const parts = useMemo(() => (entries ? tidy(entries) : []), [entries]);
  const switchMode = (m: Mode) => {
    setMode(m);
    try {
      localStorage.setItem(MODE_KEY, m);
    } catch {
      /* a convenience only */
    }
  };
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(mode === "raw" ? rawText(entries ?? []) : tidyText(parts));
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch (e) {
      setError(errorWords(e));
    }
  };
  const going = live || running;

  return (
    <div
      className={`ai-tail ${pinned ? "pin" : "hover"}`}
      style={{ left: shown.left, top: shown.top }}
      role="dialog"
      aria-label="與 AI 的互動"
      onMouseEnter={host.stay}
      onMouseLeave={host.leave}
    >
      <div className="ai-tail-head">
        <b>與 AI 的互動</b>
        <span className={`ai-tail-state ${going ? "running" : ""}`}>{going ? "進行中" : "已結束"}</span>
        <span className="ai-tail-tools">
          <span className="seg">
            <button className={mode === "tidy" ? "on" : ""} onClick={() => switchMode("tidy")} title="整理過的內容：送出、思考、回覆、工具">
              整理
            </button>
            <button className={mode === "raw" ? "on" : ""} onClick={() => switchMode("raw")} title="服務送回來的原始資料，一行一筆">
              原始
            </button>
          </span>
          {pinned ? (
            <>
              <button className="link" onClick={copy} disabled={!entries?.length}>
                {copied ? "已複製" : "複製"}
              </button>
              <button className="link" onClick={host.close} title="關閉（Esc）">
                <IconClose size={14} />
              </button>
            </>
          ) : (
            <span className="hint">點 AI 釘住</span>
          )}
        </span>
      </div>
      <div
        className={`ai-tail-body ${mode}`}
        ref={body}
        onScroll={(e) => {
          const el = e.currentTarget;
          stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
        }}
      >
        {error && <ErrorLine text={error} />}
        {dropped > 0 && <div className="hint">較早的 {dropped} 段太長，沒有顯示。</div>}
        {entries === null && <div className="hint">載入中…</div>}
        {entries !== null && entries.length === 0 && <div className="hint">還沒有與 AI 的互動。</div>}
        {entries !== null && mode === "raw" && <pre className="ai-raw">{rawText(entries)}</pre>}
        {entries !== null &&
          mode === "tidy" &&
          parts.map((p) =>
            p.kind === "call" ? (
              <div key={p.key} className="ai-call">
                {p.text}
                <span>{clock(p.at)}</span>
              </div>
            ) : (
              <div key={p.key} className={`ai-part ${p.kind}`}>
                <span className="ai-label">{LABEL[p.kind] ?? p.kind}</span>
                {p.kind === "sent" || p.kind === "result" ? <Folded text={p.text} lines={p.kind === "sent" ? 6 : 4} /> : <pre>{p.text}</pre>}
              </div>
            ),
          )}
        {going && entries !== null && <span className="ai-caret" />}
      </div>
    </div>
  );
}
