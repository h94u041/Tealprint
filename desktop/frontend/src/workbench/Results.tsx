import { useEffect, useRef, useState } from "react";
import type { RunStatus } from "../api/client";
import Markdown from "../Markdown";
import { errorWords, running } from "./buttons";
import { openWindow } from "./popup";
import { openTarget } from "./prepare";
import { firstView, mimeOf, viewKey, viewLabel, viewsOf, type View } from "./verifyview";

// The result of anything, in the page, whatever it is: a web page, a program's output,
// a file, a program with a window of its own. This only knows the views; it does not
// know what the project makes, nor who offered it to be looked at.

/** What the views need, whoever offered the thing. */
export interface ResultSource {
  /** The run with its output. */
  output(): Promise<Partial<RunStatus>>;
  file(path: string): Promise<Blob>;
  /** Why a web address will not show inside a page ("": nothing says so). */
  frame(url: string): Promise<string>;
  /** Brings its window forward; false when it has none to go to. */
  focus(): Promise<boolean>;
  /** Starts it, for what has a link instead of a button. */
  start(): void;
  /** Its output in a window of its own, when that is possible. */
  popOut?(): void;
  title: string;
  root: string;
}

const MAX_TEXT = 1 << 20;

function WebResult(props: { url: string; source: ResultSource; stamp?: string }) {
  const { url, source, stamp } = props;
  const [refusal, setRefusal] = useState<string | undefined>(undefined);
  const [reload, setReload] = useState(0);
  useEffect(() => {
    let live = true;
    setRefusal(undefined);
    source.frame(url).then(
      (why) => live && setRefusal(why),
      () => live && setRefusal(""),
    );
    return () => {
      live = false;
    };
  }, [url]);
  // A page of TealPrint's own origin would reach into TealPrint: it is never drawn inside it.
  const own = new URL(url, location.href).origin === location.origin;
  return (
    <div className="result-web">
      <div className="result-bar">
        <code title={url}>{url}</code>
        <button className="text-button-link" onClick={() => setReload((n) => n + 1)} title="重新載入這一頁">
          重新整理
        </button>
        <button className="text-button-link" onClick={() => openWindow(url)} title="在瀏覽器的新視窗打開">
          在瀏覽器打開
        </button>
      </div>
      {own ? (
        <div className="result-note">這個位址就是 TealPrint 自己，不能放在這裡，請在瀏覽器打開。</div>
      ) : refusal === undefined ? (
        <div className="result-note">載入中…</div>
      ) : refusal ? (
        <div className="result-note">{refusal}，不能放在這裡，請按上面的「在瀏覽器打開」。</div>
      ) : (
        // No top navigation: what it shows cannot take TealPrint away. It keeps its own
        // origin, so its own scripts and forms work, and that origin is not TealPrint's.
        <iframe key={`${reload}:${stamp}`} className="result-frame" src={url} title={source.title} sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-modals allow-downloads" />
      )}
    </div>
  );
}

function FileResult(props: { path: string; media: Extract<View, { kind: "file" }>["media"]; source: ResultSource; stamp?: string }) {
  const { path, media, source } = props;
  const [text, setText] = useState<string | null>(null);
  const [url, setUrl] = useState<string | null>(null);
  const [cut, setCut] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  useEffect(() => {
    if (media === "other") return;
    let live = true;
    let made: string | null = null;
    setError(null);
    setText(null);
    setUrl(null);
    source
      .file(path)
      .then(async (blob) => {
        if (media === "image" || media === "pdf") {
          made = URL.createObjectURL(new Blob([blob], { type: mimeOf(path) }));
          if (live) setUrl(made);
          return;
        }
        const whole = await blob.text();
        if (!live) return;
        setCut(whole.length > MAX_TEXT);
        setText(whole.slice(0, MAX_TEXT));
      })
      .catch((e) => live && setError(errorWords(e)));
    return () => {
      live = false;
      if (made) URL.revokeObjectURL(made);
    };
  }, [path, media, reload, props.stamp]);
  const outside = () => openWindow(openTarget(path, source.root));
  return (
    <div className="result-file">
      <div className="result-bar">
        <code title={path}>{path}</code>
        {media !== "other" && (
          <button className="text-button-link" onClick={() => setReload((n) => n + 1)} title="重新讀這個檔案">
            重新整理
          </button>
        )}
        <button className="text-button-link" onClick={outside} title="用這種檔案預設的程式打開">
          用預設程式打開
        </button>
      </div>
      {error && <div className="result-note bad">{error}</div>}
      {media === "other" && <div className="result-note">TealPrint 不能直接顯示這種檔案，請用預設程式打開。</div>}
      {cut && <div className="result-note">檔案太長，只顯示前面一部分。</div>}
      {media === "markdown" && text !== null && (
        <div className="result-doc">
          <Markdown text={text} />
        </div>
      )}
      {media === "text" && text !== null && <pre className="result-text">{text}</pre>}
      {media === "image" && url && <img className="result-image" src={url} alt={path} />}
      {media === "pdf" && url && <iframe className="result-frame" src={url} title={path} />}
      {media === "html" && text !== null && (
        <>
          {/* No allow-same-origin: this page is the project's and runs without TealPrint's origin, so it cannot read anything of TealPrint's. */}
          <iframe className="result-frame" srcDoc={text} title={path} sandbox="allow-scripts" />
          <div className="result-note">這裡只有這個檔案本身；它引用的其他檔案要在預設程式裡才看得到。</div>
        </>
      )}
    </div>
  );
}

function OutputResult(props: { source: ResultSource; run?: RunStatus }) {
  const { source, run } = props;
  const [text, setText] = useState("");
  const box = useRef<HTMLPreElement>(null);
  const live = running(run);
  useEffect(() => {
    let on = true;
    const look = () =>
      source.output().then(
        (st) => {
          if (!on) return;
          setText(st.output ?? "");
          const el = box.current;
          // Stay at the end while it writes, unless you scrolled up to read.
          if (el && el.scrollHeight - el.scrollTop - el.clientHeight < 40) requestAnimationFrame(() => (el.scrollTop = el.scrollHeight));
        },
        () => {},
      );
    look();
    if (!live) return;
    const t = setInterval(look, 1000);
    return () => {
      on = false;
      clearInterval(t);
    };
  }, [live, run?.started, run?.state]);
  return (
    <div className="result-output">
      {source.popOut && (
        <div className="result-bar">
          <button className="text-button-link" onClick={source.popOut} title="在獨立視窗看完整輸出">
            在獨立視窗看
          </button>
        </div>
      )}
      {run?.error && <div className="result-note bad">{run.error}</div>}
      <pre ref={box} className="result-text">
        {text || (live ? "（還沒有輸出）" : "（沒有輸出）")}
      </pre>
    </div>
  );
}

function WindowResult(props: { source: ResultSource; run?: RunStatus }) {
  const { source, run } = props;
  const [note, setNote] = useState<string | null>(null);
  const live = running(run);
  const go = async () => {
    setNote(null);
    try {
      if (!(await source.focus())) setNote("找不到它的視窗：可能還在啟動，或沒有開視窗。");
    } catch (e) {
      setNote(errorWords(e));
    }
  };
  return (
    <div className="result-window">
      <div className="result-note">它有自己的視窗，不會顯示在這一頁。</div>
      {live ? (
        <button className="text-button-link big" onClick={go}>
          切到「{source.title}」的視窗
        </button>
      ) : (
        <button className="text-button-link big" onClick={source.start}>
          {run ? "再開啟一次" : "開啟"}「{source.title}」
        </button>
      )}
      {note && <div className="result-note">{note}</div>}
    </div>
  );
}

export default function Results(props: {
  item: { kind: "command" | "service" | "app" | "open" | "steps"; open?: string; interactive?: boolean; run?: RunStatus };
  /** It was pressed: what loads from an address may load. */
  shown?: boolean;
  source: ResultSource;
}) {
  const { item, source, shown } = props;
  const views = viewsOf(item, shown);
  const run = item.run;
  const [picked, setPicked] = useState<string | null>(null);
  // Every run starts from what it was meant to show.
  useEffect(() => setPicked(null), [run?.started]);
  // What was picked may be gone: a service that stopped has no page any more.
  const view = views.find((v) => viewKey(v) === picked) ?? firstView(views, run);
  if (!view) return null;
  return (
    <div className="results">
      {views.length > 1 && (
        <div className="result-tabs" role="tablist">
          {views.map((v) => (
            <button key={viewKey(v)} role="tab" aria-selected={viewKey(v) === viewKey(view)} className={viewKey(v) === viewKey(view) ? "on" : ""} onClick={() => setPicked(viewKey(v))}>
              {viewLabel(v)}
            </button>
          ))}
        </div>
      )}
      {item.kind === "service" && run?.state === "running" && (run.open || item.open) && <div className="result-note">還在等 {run.open || item.open} 回應，起來之後會顯示在這裡。</div>}
      {view.kind === "web" && <WebResult url={view.url} source={source} stamp={run?.started} />}
      {view.kind === "file" && <FileResult path={view.path} media={view.media} source={source} stamp={run?.ended} />}
      {view.kind === "output" && <OutputResult source={source} run={run} />}
      {view.kind === "window" && <WindowResult source={source} run={run} />}
      {view.kind === "console" && <div className="result-note">{running(run) ? "在另開的命令列視窗裡執行，到那個視窗操作。" : "在命令列視窗裡執行過，輸出在那個視窗。"}</div>}
    </div>
  );
}
