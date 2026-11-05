import { memo, useEffect, useMemo, useRef, useState } from "react";
import type { CodeAnchor, CoreClient, FileContent } from "../api/client";
import { innermost, langOf, regions, tokenize, type Region, type Token } from "./code";
import { IconFile, IconMark } from "./Icons";
import { Shut } from "./Shut";
import { composing } from "./ime";

// A file on the main screen (spec 28): read it, with line numbers and light
// colouring. Point at the code and the function or block you are in shows a
// line along its left edge, with 「標記」 where it starts; a marked function or
// block is where a request starts — 「對這段施工變更」 or 「從這裡提出需求」 —
// not its limit: the work may go beyond it.

const MAX_LINES = 5000;

const INTENT: Record<CodeAnchor["intent"], { label: string; hint: string; placeholder: string }> = {
  change: { label: "對這段施工變更…", hint: "要改這段程式碼", placeholder: "這段要怎麼改？例如：轉動時加上動畫" },
  request: { label: "從這裡提出需求…", hint: "以這段為起點做新的事", placeholder: "要做什麼新的事？例如：加上計時器" },
};

// Each line draws again only when its own state changes (hovering moves over thousands of lines).
const Line = memo(function Line(props: { n: number; tokens: Token[]; state: "" | "in" | "head" | "marked" | "marked-head"; onMark?: () => void }) {
  return (
    <div className={`code-line ${props.state}`} data-line={props.n}>
      <span className="code-no">{props.n}</span>
      <span className="code-mark">
        {props.onMark && (
          <button className="code-mark-btn" title="標記這個函式或區塊：從這裡提出施工" onClick={props.onMark}>
            <IconMark size={12} /> 標記
          </button>
        )}
      </span>
      <span className="code-text">
        {props.tokens.map((t, i) =>
          t.k ? (
            <span key={i} className={`tok-${t.k}`}>
              {t.s}
            </span>
          ) : (
            t.s
          ),
        )}
        {props.tokens.length === 0 && " "}
      </span>
    </div>
  );
});

export default function FileView(props: {
  client: CoreClient;
  path: string;
  names: Map<string, string>;
  version: number;
  onOpenBlock: (id: string) => void;
  /** A request was sent from a marked function or block. */
  onSent: () => void;
}) {
  const { client, path } = props;
  const [file, setFile] = useState<FileContent | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [hover, setHover] = useState<Region | null>(null);
  const [marked, setMarked] = useState<Region | null>(null);
  const [intent, setIntent] = useState<CodeAnchor["intent"] | null>(null);
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [sent, setSent] = useState(false);
  const input = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const ac = new AbortController();
    client
      .fileContent(path, ac.signal)
      .then((f) => {
        setFile(f);
        setError(null);
      })
      .catch((e) => !ac.signal.aborted && setError(String(e)));
    return () => ac.abort();
  }, [client, path, props.version]);

  const lang = langOf(path);
  const lines = useMemo(() => (file && !file.binary ? file.text.replace(/\n$/, "").split("\n") : []), [file]);
  const shown = useMemo(() => (lines.length > MAX_LINES ? lines.slice(0, MAX_LINES) : lines), [lines]);
  const tokens = useMemo(() => tokenize(shown, lang), [shown, lang]);
  const rs = useMemo(() => regions(shown, lang), [shown, lang]);
  useEffect(() => {
    if (intent) input.current?.focus();
  }, [intent]);

  const pick = (r: Region) => {
    setMarked(r);
    setIntent(null);
    setSent(false);
  };
  const cancel = () => {
    setMarked(null);
    setIntent(null);
    setText("");
  };
  const send = async () => {
    if (!marked || !intent || !text.trim()) return;
    setSending(true);
    setError(null);
    try {
      await client.requestFrom(text.trim(), { intent, path, start: marked.start, end: marked.end, label: marked.label });
      cancel();
      setSent(true);
      props.onSent();
    } catch (e) {
      setError(String(e));
    } finally {
      setSending(false);
    }
  };

  const stateOf = (n: number) => {
    if (marked && n >= marked.start && n <= marked.end) return n === marked.start ? "marked-head" : "marked";
    if (hover && n >= hover.start && n <= hover.end) return n === hover.start ? "head" : "in";
    return "";
  };
  const owner = file?.block ? props.names.get(file.block) : undefined;

  return (
    <div className="file-view">
      <div className="file-head">
        <IconFile size={14} />
        <span className="file-path" title={path}>
          {path}
        </span>
        {file?.block ? (
          <button className="link file-owner" title="打開這個積木" onClick={() => props.onOpenBlock(file.block!)}>
            屬於：{owner ?? "積木"}
          </button>
        ) : (
          file && <span className="file-owner none">沒有歸屬的積木</span>
        )}
        {!marked && file && !file.binary && rs.length > 0 && <span className="file-hint">滑到程式碼上，按「標記」從一個函式或區塊提出施工</span>}
      </div>
      {marked && (
        <div className="mark-bar">
          <Shut onClick={cancel} title="取消標記" />
          <IconMark size={14} />
          <span className="mark-what" title={marked.label}>
            {marked.label}
            <span className="mark-lines">
              第 {marked.start}–{marked.end} 行
            </span>
          </span>
          <span className="mark-actions">
            {(Object.keys(INTENT) as CodeAnchor["intent"][]).map((k) => (
              <button key={k} className={`vsc-button ${intent === k ? "" : "secondary"}`} title={INTENT[k].hint} onClick={() => setIntent(k)}>
                {INTENT[k].label}
              </button>
            ))}
          </span>
          {intent && (
            <div className="mark-input">
              <textarea
                ref={input}
                rows={2}
                value={text}
                placeholder={INTENT[intent].placeholder}
                onChange={(e) => setText(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !composing(e)) send();
                  if (e.key === "Escape") setIntent(null);
                }}
              />
              <div className="row">
                <span className="hint">這段是施工的起點，不是範圍的限制：需要時會擴大到其他程式碼與積木。送出後照一般流程提案、批准。</span>
                <button className="vsc-button" disabled={sending || !text.trim()} onClick={send}>
                  {sending ? "送出中…" : "送出需求"}
                </button>
              </div>
            </div>
          )}
        </div>
      )}
      {sent && !marked && <div className="file-sent">已送出需求，左邊「施工」看得到規劃進度。</div>}
      {error && <div className="error-line">{error}</div>}
      {!file && !error && <div className="editor-message">載入檔案…</div>}
      {file?.binary && <div className="editor-message">這是二進位檔案（圖片、壓縮檔等），不顯示內容。</div>}
      {file && !file.binary && (
        <div
          className="code"
          onMouseMove={(e) => {
            const row = (e.target as HTMLElement).closest?.(".code-line") as HTMLElement | null;
            const n = row ? Number(row.dataset.line) : 0;
            const r = n ? innermost(rs, n) : null;
            if (r !== hover) setHover(r);
          }}
          onMouseLeave={() => setHover(null)}
        >
          {tokens.map((t, i) => {
            const n = i + 1;
            const head = hover && hover.start === n && (!marked || marked.start !== n);
            return <Line key={n} n={n} tokens={t} state={stateOf(n)} onMark={head ? () => pick(hover!) : undefined} />;
          })}
          {(lines.length > MAX_LINES || file.truncated) && <div className="hint code-more">檔案很長，只顯示前面一部分。</div>}
        </div>
      )}
    </div>
  );
}
