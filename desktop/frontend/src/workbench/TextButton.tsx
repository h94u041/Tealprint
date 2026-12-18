import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import type { ButtonItem, ButtonSpec, CoreClient, HandAsk, PortBusy, PortChoice, RunStatus } from "../api/client";
import { buttonVerb, errorWords, matchButtons, running, runWords } from "./buttons";
import { IconList, IconOpen, IconPlay, IconTerminal, IconWindow } from "./Icons";
import { openWindow } from "./popup";
import { AskBox, PortQuestion } from "./RunAsk";
import { useGo } from "./tigview";
import ErrorLine from "./ErrorLine";

// A button in what someone wrote: its words, the exact command, and how it is doing.
// Nothing runs until you press it, and what runs is what it shows; TealPrint runs it
// and looks after it, no agent. Pressing it leads to the verification page, where its
// result is, whatever that is.

/** What a button needs from the workbench; null outside it (a window of its own). */
export const ButtonHost = createContext<{ client: CoreClient; root: string; changed: () => void } | null>(null);

const ICON: Record<ButtonSpec["kind"], ReactNode> = {
  service: <IconPlay size={13} />,
  command: <IconTerminal size={13} />,
  app: <IconWindow size={13} />,
  open: <IconOpen size={13} />,
  steps: <IconList size={13} />,
};

/** The kept buttons what you are typing asks for: they can be pressed right away. */
export function useSuggestedButtons(client: CoreClient, text: string): ButtonItem[] {
  const [items, setItems] = useState<ButtonItem[]>([]);
  const typing = text.trim().length >= 2;
  useEffect(() => {
    if (!typing) return;
    let live = true;
    client.buttons().then(
      (l) => live && setItems(l.items),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [client, typing]);
  return typing ? matchButtons(text, items) : [];
}

type Pending = { allow?: "once" | "always"; port?: PortChoice; restart?: boolean };

export default function TextButton(props: {
  spec: ButtonSpec;
  /** What to show outside the workbench. */
  fallback?: ReactNode;
  onChanged?: () => void;
}) {
  const host = useContext(ButtonHost);
  if (!host) return <>{props.fallback ?? null}</>;
  const changed = () => {
    host.changed();
    props.onChanged?.();
  };
  return <Inner {...props} onChanged={changed} client={host.client} />;
}

function Inner(props: { spec: ButtonSpec; onChanged: () => void; client: CoreClient }) {
  const { spec, client } = props;
  const go = useGo();
  const [id, setId] = useState("");
  const [run, setRun] = useState<RunStatus | undefined>();
  const [ask, setAsk] = useState<HandAsk | null>(null);
  const [port, setPort] = useState<PortBusy | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef<Pending>({});
  const key = JSON.stringify(spec);
  const active = running(run);

  const refresh = useCallback(async () => {
    try {
      const out = await client.buttonStatus(spec);
      setId(out.id);
      setRun(out.run);
    } catch {
      // the next look tries again
    }
  }, [client, key]);

  useEffect(() => {
    refresh();
    const t = setInterval(refresh, active ? 1500 : 6000);
    return () => clearInterval(t);
  }, [refresh, active]);

  // Where it runs and what runs: another port is only this run's, so once it stops
  // the button shows again what pressing it will run.
  const address = (active && run?.open) || spec.open || "";
  const command = (active && run?.command) || spec.command;

  const press = async (more: Pending = {}) => {
    pending.current = { ...pending.current, ...more };
    setBusy(true);
    setError(null);
    try {
      const r = await client.pressButton(spec, pending.current);
      if (r.ask) {
        setAsk(r.ask);
        setPort(null);
      } else if (r.busy) {
        setPort(r.busy);
        setAsk(null);
      } else {
        pending.current = {};
        setAsk(null);
        setPort(null);
        if (r.id) setId(r.id);
        await refresh();
        props.onChanged();
        // Its result is on the verification page, whatever it is.
        if (r.id) go?.({ kind: "verify", id: r.id, pressed: true });
      }
    } catch (e) {
      pending.current = {};
      setAsk(null);
      setPort(null);
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const stop = async () => {
    setBusy(true);
    setError(null);
    try {
      await client.stopButton(id);
      await refresh();
      props.onChanged();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const ended = !!run && !active;
  const failed = run?.state === "failed" || (spec.kind === "service" && run?.state === "passed");
  const moved = active && !!run?.open && !!spec.open && run.open !== spec.open;
  const pressWord = `${buttonVerb(spec.kind, ended)}「${spec.title}」`;

  return (
    <div className={`text-button ${run?.state ?? ""}`}>
      <div className="text-button-line">
        {active ? (
          <span className="text-button-title">
            {ICON[spec.kind]} {spec.title}
          </span>
        ) : (
          <button className="text-button-press" disabled={busy} onClick={() => press()} title={command ? `按一下由 TealPrint 執行：${command}` : "按一下到驗證頁看"}>
            {ICON[spec.kind]} {pressWord}
          </button>
        )}
        {run && <span className={`text-button-state ${failed ? "bad" : active ? "on" : ""}`}>{runWords(spec.kind, run)}</span>}
        {active && (
          <button className="text-button-link" disabled={busy} onClick={stop} title="停止它和它啟動的程式">
            停止
          </button>
        )}
        {active && (
          <button className="text-button-link" disabled={busy} onClick={() => press({ restart: true })} title="停止後再啟動一次">
            重新啟動
          </button>
        )}
        {id && run && (
          <button className="text-button-link" onClick={() => go?.({ kind: "verify", id })} title="到驗證頁看它的結果">
            看結果
          </button>
        )}
        {address && spec.kind === "service" && (active || !run) && (
          <button className="text-button-link" disabled={!active} onClick={() => openWindow(address)} title={active ? `在瀏覽器打開 ${address}` : "啟動之後才打得開"}>
            {address}
          </button>
        )}
      </div>
      {command && (
        <div className="text-button-command">
          <code>{command}</code>
          {spec.dir && <span className="hint">（在 {spec.dir}）</span>}
        </div>
      )}
      {spec.kind === "open" && spec.open && (
        <div className="text-button-command">
          <code>{spec.open}</code>
        </div>
      )}
      {spec.where && <div className="text-button-where">{spec.where}</div>}
      {run?.note && active && <div className="text-button-note">{run.note}</div>}
      {moved && !run?.note && <div className="text-button-note">這次跑在 {run?.open}</div>}
      {run?.error && <div className="text-button-note bad">{run.error}</div>}
      {failed && run?.last && <div className="text-button-where">最後一行：{run.last}</div>}
      {ask && (
        <AskBox
          ask={ask}
          what="這個指令"
          onAnswer={(a) => {
            if (a) press({ allow: a });
            else {
              pending.current = {};
              setAsk(null);
            }
          }}
        />
      )}
      {port && (
        <PortQuestion
          busy={port}
          disabled={busy}
          onAnswer={(c) => {
            if (c) press({ port: c });
            else {
              pending.current = {};
              setPort(null);
            }
          }}
        />
      )}
      {error && <ErrorLine text={error} />}
    </div>
  );
}
