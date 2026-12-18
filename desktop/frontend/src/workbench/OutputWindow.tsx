import { useEffect, useRef, useState } from "react";
import { Connection as getConnection } from "../../bindings/tealprint/desktop/core";
import { CoreClient, type RunStatus } from "../api/client";
import { IconCheck, IconStop, IconTerminal } from "./Icons";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// A verification's output in a window of its own (spec 29): what it is,
// how it is doing, and everything it printed, as it comes. Running it again
// and 「不通過」 stay on the verification page; here you only look, or stop it.

const STATE: Record<RunStatus["state"], { text: string; tone: string }> = {
  running: { text: "執行中", tone: "run" },
  ready: { text: "已啟動", tone: "run" },
  passed: { text: "通過", tone: "check" },
  failed: { text: "沒有通過", tone: "fail" },
  stopped: { text: "已停止", tone: "" },
  closed: { text: "已關閉", tone: "" },
};

const live = (r?: Partial<RunStatus>) => r?.state === "running" || r?.state === "ready";

function theme() {
  try {
    const t = JSON.parse(localStorage.getItem("tealprint.theme") ?? '"dark"');
    document.documentElement.dataset.theme = t === "light" ? "light" : "dark";
  } catch {
    document.documentElement.dataset.theme = "dark";
  }
}

export default function OutputWindow(props: { project: string; id: string; title: string }) {
  const [client, setClient] = useState<CoreClient | null>(null);
  const [run, setRun] = useState<Partial<RunStatus> | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const pre = useRef<HTMLPreElement>(null);
  // Following the end, unless you scrolled up to read.
  const follow = useRef(true);

  useEffect(() => {
    document.title = `驗證：${props.title}`;
    theme();
    // The main window changes the theme: follow it.
    const onStorage = (e: StorageEvent) => e.key === "tealprint.theme" && theme();
    window.addEventListener("storage", onStorage);
    getConnection()
      .then((conn) => setClient(new CoreClient(conn, props.project)))
      .catch((e) => setError(errorWords(e)));
    return () => window.removeEventListener("storage", onStorage);
  }, []);

  const running = live(run ?? undefined);
  useEffect(() => {
    if (!client) return;
    let stop = false;
    let timer: ReturnType<typeof setTimeout>;
    const look = () =>
      client
        .verificationRun(props.id)
        .then((r) => {
          if (stop) return;
          setRun(r);
          setError(null);
          // Keep looking while it runs, and now and then after (it may run again).
          timer = setTimeout(look, live(r) ? 700 : 2500);
        })
        .catch((e) => {
          if (stop) return;
          setError(errorWords(e));
          timer = setTimeout(look, 3000);
        });
    look();
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [client]);

  useEffect(() => {
    if (follow.current) pre.current?.scrollTo({ top: pre.current.scrollHeight });
  }, [run?.output]);

  const state = run?.state ? STATE[run.state] : null;
  const ended = run?.ended && run.state !== "stopped";

  return (
    <div className="workbench output-window">
      <div className="output-head">
        <IconTerminal size={16} />
        <b className="output-title" title={props.title}>
          {props.title}
        </b>
        {state && <span className={`cs-chip state ${state.tone}`}>{state.text}</span>}
        {ended && <span className="hint">結束代碼 {run!.exit}</span>}
        <span className="output-actions">
          <button
            className="vsc-button secondary"
            disabled={!run?.output}
            onClick={() =>
              navigator.clipboard
                ?.writeText(run?.output ?? "")
                .then(() => {
                  setCopied(true);
                  setTimeout(() => setCopied(false), 1500);
                })
                .catch(() => {})
            }
          >
            {copied ? <IconCheck size={13} /> : null} {copied ? "已複製" : "複製輸出"}
          </button>
          {running && client && (
            <button className="vsc-button secondary" onClick={() => client.stopVerification(props.id).catch((e) => setError(errorWords(e)))}>
              <IconStop size={13} /> 停止
            </button>
          )}
        </span>
      </div>
      {run?.error && <div className="output-note error-line">{run.error}</div>}
      {run?.console && <div className="output-note hint">這個驗證在另開的命令列視窗裡執行，輸出在那個視窗。</div>}
      {error && <ErrorLine text={error} className="output-note" />}
      <pre
        className="output-text"
        ref={pre}
        onScroll={(e) => {
          const el = e.currentTarget;
          follow.current = el.scrollTop + el.clientHeight >= el.scrollHeight - 24;
        }}
      >
        {run === null ? "載入…" : run.state ? run.output || (running ? "執行中，還沒有輸出…" : "（沒有輸出）") : "這個驗證還沒有執行。回到 TealPrint 的「驗證」按一下就會開始。"}
      </pre>
      <div className="output-foot hint">再執行一次、不通過時變成修正需求，在 TealPrint 的「驗證」分頁。</div>
    </div>
  );
}
