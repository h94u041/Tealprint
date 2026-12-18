import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { Browser } from "@wailsio/runtime";
import type { CoreClient, CoreSession, TroubleFix, TroubleKind, TroubleReport } from "../api/client";
import { errorWords } from "./buttons";
import { IconCheck, IconError, IconInfo, IconWarning } from "./Icons";
import { Shut } from "./Shut";
import { findingWords } from "./standing";
import { askText, problems, reportText, tigLine } from "./troubleview";

// Troubleshooting (spec 5.14). One button and one report wherever something can
// fail: a button, a request, a construction, tig, calling the AI. Looking
// changes nothing; a fix changes only what it says it changes, and only when
// you press it.

/** What the app lends a report: signing in, going places, asking the AI, pressing a button again. */
export interface TroubleHostValue {
  client: CoreClient | null;
  session: CoreSession | null;
  /** to: settings | verify | problems | hands; args from the fix. */
  go: (to: string, args?: Record<string, string>) => void;
  /** Sends the report to the AI as a request; resolves once it is sent. */
  ask: (text: string) => Promise<void>;
  /** Shows a button on the verification page and presses it there, the usual way (hands rules, ports). */
  press: (id: string) => void;
}

export const TroubleHost = createContext<TroubleHostValue | null>(null);

const ICON = {
  ok: <IconCheck size={13} />,
  bad: <IconError size={13} />,
  warn: <IconWarning size={13} />,
  info: <IconInfo size={13} />,
};

/** The palette's asks already answered, by place. */
const autoDone = new Map<string, number>();

function openURL(url: string) {
  Browser.OpenURL(url).catch(() => window.open(url, "_blank"));
}

/**
 * The 「排錯」 button and the report it opens, placed separately. lit: there is
 * something to look into (it can be pressed either way).
 */
export function useTrouble(o: {
  kind: TroubleKind;
  id?: string;
  lit: boolean;
  /** Instead of asking the core about kind and id. */
  load?: () => Promise<TroubleReport>;
  /** What 「再試一次」 does (a request). */
  retry?: () => Promise<unknown>;
  /** Something changed because of a fix. */
  onChanged?: () => void;
  title?: string;
  /** Changed: check right away (opened from the command palette). */
  autoAt?: number;
}): { button: ReactNode; panel: ReactNode; check: () => void } {
  const host = useContext(TroubleHost);
  const [open, setOpen] = useState(false);
  const [report, setReport] = useState<TroubleReport | null>(null);
  const [busy, setBusy] = useState<string | null>(null); // "check" or a fix's id
  const [error, setError] = useState<string | null>(null);
  const [said, setSaid] = useState<string | null>(null);

  const load = () => {
    if (o.load) return o.load();
    // With a project open, its report: the same checks and how its last call went.
    if (o.kind === "ai" && !host?.client && host?.session) return host.session.diagnoseAI();
    if (!host?.client) return Promise.reject(new Error("還沒有打開專案"));
    return host.client.diagnose(o.kind, o.id ?? "");
  };
  const check = async () => {
    setOpen(true);
    setBusy("check");
    setError(null);
    setSaid(null);
    try {
      const r = await load();
      // tig speaks English: its findings are said the way the problems panel says them.
      const said = (l: string) => tigLine(l, (message) => findingWords({ message }));
      setReport(r.kind === "tig" ? { ...r, findings: r.findings.map((f) => ({ ...f, lines: f.lines?.map(said) })) } : r);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(null);
    }
  };
  useEffect(() => {
    // Once per ask, even when the place is opened again later.
    const key = `${o.kind}:${o.id ?? ""}`;
    if (o.autoAt && autoDone.get(key) !== o.autoAt) {
      autoDone.set(key, o.autoAt);
      check();
    }
  }, [o.autoAt]);

  const press = async (fx: TroubleFix) => {
    if (!report) return;
    setBusy(fx.id);
    setError(null);
    setSaid(null);
    try {
      switch (fx.kind) {
        case "edit": {
          const r = await host!.client!.diagnoseFix(report.kind, report.subject, fx.id);
          setSaid(`已改好：${fx.says}。正在用新的寫法重新執行。`);
          o.onChanged?.();
          if (r.id) host?.press(r.id);
          setReport(null);
          setOpen(false);
          break;
        }
        case "stop":
        case "holder": {
          await host!.client!.diagnoseFix(report.kind, report.subject, fx.id);
          o.onChanged?.();
          if (report.kind === "button") {
            setSaid(`已停止。正在重新執行「${report.title}」。`);
            host?.press(report.subject);
          } else setSaid("已停止。");
          setReport(null);
          break;
        }
        case "login": {
          const r = await host!.session!.startLogin(fx.args?.name ?? "");
          if (r.url) openURL(r.url);
          setSaid(`${r.message || "已開始登入。"} 在瀏覽器或跳出的視窗完成登入後，按「再查一次」。`);
          break;
        }
        case "ask":
          await host!.ask(askText(report));
          setSaid("已把這份報告交給 AI：它會先看程式、提出怎麼修，你核准才會改。");
          break;
        case "go":
          host?.go(fx.args?.to ?? "", fx.args);
          break;
        case "retry":
          if (!o.retry) throw new Error("這裡不能再試一次");
          await o.retry();
          o.onChanged?.();
          setSaid("已再送一次。");
          setReport(null);
          setOpen(false);
          break;
        case "copy":
          await navigator.clipboard.writeText(fx.args?.text ?? "");
          setSaid(`已複製：${fx.args?.text ?? ""}`);
          break;
      }
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(null);
    }
  };

  const copy = async () => {
    if (!report) return;
    try {
      await navigator.clipboard.writeText(reportText(report));
      setSaid("已複製這份報告。");
    } catch (e) {
      setError(errorWords(e));
    }
  };

  const button = (
    <button
      className={`vsc-button secondary trouble-button ${o.lit ? "lit" : ""}`}
      disabled={busy === "check"}
      onClick={check}
      title={o.title ?? "查出為什麼不能正常運作：看過什麼、看到什麼、可以怎麼修。查的時候不改任何東西。"}
      aria-pressed={open}
    >
      {busy === "check" ? "排錯中…" : "排錯"}
    </button>
  );

  const panel = open ? (
    <div className="trouble expand-box" role="region" aria-label="排錯報告">
      <div className="expand-head">
        <Shut onClick={() => (setOpen(false), setReport(null), setSaid(null))} />
        <span className="trouble-name" title={report?.title}>
          排錯{report ? `：${report.title}` : ""}
        </span>
        {report && (
          <span className="trouble-tools">
            <button className="text-button-link" disabled={!!busy} onClick={check}>
              再查一次
            </button>
            <button className="text-button-link" onClick={copy} title="複製成文字，貼給別人或 AI">
              複製報告
            </button>
          </span>
        )}
      </div>
      {busy === "check" && !report && <div className="hint">檢查中：看執行的情形、指令的寫法、輸出、埠與位址…</div>}
      {report && (
        <>
          {/* The worst finding comes first and says why; this only counts. */}
          <div className={`trouble-summary ${report.worst}`}>
            {report.worst === "ok" || report.worst === "info" ? "沒有查到問題。" : `查到 ${problems(report).length} 個要處理的地方，最可能的原因排在最前面。`}
          </div>
          <ul className="trouble-list">
            {report.findings.map((f, i) => (
              <li key={`${f.check}-${i}`} className={`trouble-finding ${f.status}`}>
                <span className="trouble-mark" aria-label={f.status}>
                  {ICON[f.status]}
                </span>
                <div className="trouble-body">
                  <div>
                    <span className="trouble-title">{f.title}</span>
                    {f.seen && <span className="trouble-seen">：{f.seen}</span>}
                  </div>
                  {f.cause && <div className="trouble-cause">{f.cause}</div>}
                  {f.lines && f.lines.length > 0 && (
                    <pre className="trouble-lines">
                      {f.lines.join("\n")}
                    </pre>
                  )}
                  {f.fixes && f.fixes.length > 0 && (
                    <div className="trouble-fixes">
                      {f.fixes.map((fx) => (
                        <div key={fx.id} className="trouble-fix">
                          <button className={`vsc-button ${fx.kind === "edit" || fx.kind === "login" ? "" : "secondary"} small`} disabled={!!busy} onClick={() => press(fx)}>
                            {busy === fx.id ? "處理中…" : fx.label}
                          </button>
                          <span className="hint">{fx.says}</span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
      {said && <div className="trouble-said">{said}</div>}
      {error && <div className="error-line">{error}</div>}
    </div>
  ) : said ? (
    <div className="trouble-said">{said}</div>
  ) : null;

  return { button, panel, check };
}

/** The button with its report under it, for places with room for both together. */
export default function Trouble(props: Parameters<typeof useTrouble>[0] & { className?: string; children?: ReactNode }) {
  const t = useTrouble(props);
  return (
    <div className={`trouble-wrap ${props.className ?? ""}`}>
      <div className="row">
        {props.children}
        {t.button}
      </div>
      {t.panel}
    </div>
  );
}
