import { useEffect, useState } from "react";
import { Restart } from "../bindings/tealprint/desktop/core";
import type { CoreSession, Version, Versions } from "./api/client";
import { errorWords } from "./workbench/errors";

// TealPrint's builds of itself (spec 14): the running app builds the next
// version from its own source; you choose when to switch, and a version that
// does not start falls back to the installed app by itself.

const STATUS: Record<Version["status"], string> = { building: "建置中", ready: "可以使用", failed: "失敗" };

export default function VersionsPanel({ session }: { session: CoreSession }) {
  const [data, setData] = useState<Versions | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [showLog, setShowLog] = useState<string | null>(null);

  const building = data?.state.versions.some((v) => v.status === "building") ?? false;

  useEffect(() => {
    const load = () => session.versions().then(setData).catch((e) => setError(errorWords(e)));
    load();
    if (!building) return;
    const timer = window.setInterval(load, 2000);
    return () => window.clearInterval(timer);
  }, [session, building]);

  const act = async (fn: () => Promise<Versions | void>) => {
    setBusy(true);
    setError(null);
    try {
      const next = await fn();
      if (next) setData(next);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (!data) return error ? <div className="error">{error}</div> : null;
  const current = data.state.current ?? "";
  const versions = [...data.state.versions].reverse();

  return (
    <div className="versions">
      <h3>TealPrint 的版本</h3>
      <p className="hint">
        正在執行：<b>{data.running === "dev" ? "安裝版（手動建置）" : data.running}</b>。下一版從這個專案的原始碼建置，放在另一個資料夾，不會動到正在用的版本；切換後如果新版沒有正常啟動，下次開啟會自動回到安裝版。
      </p>
      {error && <div className="warn-box">{error}</div>}
      <div className="row">
        <button className="primary" disabled={busy || building} onClick={() => act(() => session.buildVersion())}>
          {building ? "建置中…" : "建置下一版"}
        </button>
        {current !== "" && (
          <button disabled={busy} onClick={() => act(async () => { await session.useVersion(""); await Restart(); })}>
            回到安裝版並重新啟動
          </button>
        )}
      </div>
      {versions.length > 0 && (
        <ul className="version-list">
          {versions.map((v) => (
            <li key={v.id} className={v.status}>
              <b>{v.id}</b>
              {v.commit && <span className="hint"> · {v.commit}{v.dirty ? "（含未 commit 的修改）" : ""}</span>}
              <span className="state">{v.id === current ? "使用中" : STATUS[v.status]}</span>
              {v.status === "building" && <div className="hint"><span className="spinner" /> {v.step}</div>}
              {v.status === "failed" && (
                <div className="warn-box">
                  {v.error}
                  {v.log && (
                    <button className="link" onClick={() => setShowLog(showLog === v.id ? null : v.id)}>
                      {showLog === v.id ? "收起" : "看輸出"}
                    </button>
                  )}
                  {showLog === v.id && <pre className="tail">{v.log}</pre>}
                </div>
              )}
              {v.status === "ready" && v.id !== current && (
                <div className="row">
                  <button disabled={busy} onClick={() => act(async () => { await session.useVersion(v.id); await Restart(); })}>
                    切換到這版並重新啟動
                  </button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
