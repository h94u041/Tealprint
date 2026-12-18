import { useEffect, useRef, useState } from "react";
import type { CoreClient, Flow, FlowNode } from "../api/client";
import { IconCheck, IconHand } from "./Icons";
import { composing } from "./ime";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// Permissions as Claude Code has them (item 2): a mode the builder works in,
// switched from the status bar at any time — during construction too — and a
// request that pops up when the builder wants to do something the rules ask
// about, answered right there.

export const MODES: { key: string; label: string; text: string }[] = [
  { key: "", label: "預設", text: "照施工者權限的規則：讀取、建置、測試不問，其他的先問你" },
  { key: "acceptEdits", label: "接受編輯", text: "改檔案、建資料夾、搬移複製不問；裝套件、連網路仍會問" },
  { key: "plan", label: "唯讀規劃", text: "只能讀：不改檔案、不執行會改變東西的指令；先看清楚再動手" },
  { key: "bypass", label: "全部允許", text: "什麼都不問；但碰密鑰、Git 歷史、系統、專案以外的路徑仍一律拒絕" },
];

/** The status bar's permission mode: one click opens the four modes. */
export function PermissionModeButton(props: { client: CoreClient; mode: string; level: string; onChanged: (mode: string) => void; onRules: () => void }) {
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState<DOMRect | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const box = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    window.addEventListener("mousedown", close);
    return () => window.removeEventListener("mousedown", close);
  }, [open]);
  const cur = MODES.find((m) => m.key === props.mode) ?? MODES[0];
  const choose = async (key: string) => {
    setBusy(true);
    setError(null);
    try {
      await props.client.updateProject({ permissionMode: key });
      props.onChanged(key);
      setOpen(false);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <span className="perm-mode" ref={box}>
      <button className={`${open ? "on" : ""} ${props.mode === "bypass" ? "warn" : ""}`} onClick={(e) => (setAt(e.currentTarget.getBoundingClientRect()), setOpen((v) => !v))} title={`權限模式：${cur.text}\n施工中也可以切換，下一步起生效`}>
        <IconHand size={13} /> 權限：{cur.label}
        {props.mode === "" ? `（${props.level}）` : ""}
      </button>
      {open && (
        <div className="perm-pop" role="menu" style={at ? { left: Math.max(8, Math.min(at.left, window.innerWidth - 390)), bottom: window.innerHeight - at.top + 4 } : undefined}>
          <div className="model-pop-title">權限模式（施工中也可以換，下一步起生效）</div>
          {MODES.map((m) => (
            <button key={m.key} role="menuitemradio" aria-checked={m.key === props.mode} className={`perm-item ${m.key === props.mode ? "on" : ""}`} disabled={busy} onClick={() => choose(m.key)}>
              <span className="model-check">{m.key === props.mode && <IconCheck size={13} />}</span>
              <span>
                <b>{m.label}</b>
                <span className="hint">{m.text}</span>
              </span>
            </button>
          ))}
          {error && <ErrorLine text={error} />}
          <button className="model-item more" onClick={() => (setOpen(false), props.onRules())}>
            <span className="model-check" />
            <span>施工者權限的細部規則（嚴格、標準、信任；允許過的指令）…</span>
          </button>
        </div>
      )}
    </span>
  );
}

/**
 * 彈窗請求授權: the builder wants to run something the rules ask about. The
 * request pops up over the work, with the command and why it is asked; 稍後
 * leaves it in the 施工 list (the builder keeps waiting).
 */
export function PermissionPrompt(props: { client: CoreClient; flow: Flow | null; onMode: (mode: string) => void }) {
  const [later, setLater] = useState<Set<string>>(new Set());
  const [busy, setBusy] = useState(false);
  const [own, setOwn] = useState("");
  const [error, setError] = useState<string | null>(null);
  const q: FlowNode | undefined = props.flow?.questions.find((x) => x.attrs.status === "open" && x.attrs.kind === "command" && !later.has(x.id));
  useEffect(() => {
    setOwn("");
    setError(null);
  }, [q?.id]);
  if (!q) return null;
  const a = q.attrs;
  const why = String(a.text ?? "").replace(/^.*（(.*)）。要允許嗎？$/, "$1");
  const answer = async (text: string) => {
    setBusy(true);
    setError(null);
    try {
      await props.client.answer(q.id, text);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  // Allowing everything from now on: the mode changes, and this one is allowed.
  const bypass = async () => {
    setBusy(true);
    try {
      await props.client.updateProject({ permissionMode: "bypass" });
      props.onMode("bypass");
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
    await answer((a.options ?? [])[0] ?? "允許這一次");
  };
  const more = (props.flow?.questions.filter((x) => x.attrs.status === "open" && x.attrs.kind === "command").length ?? 1) - 1;
  return (
    <div className="perm-prompt" role="alertdialog" aria-label="施工者請求授權">
      <div className="perm-head">
        <IconHand size={14} />
        <b>施工者想執行指令</b>
        {more > 0 && <span className="hint">還有 {more} 個在等</span>}
        <button className="link" onClick={() => setLater((s) => new Set(s).add(q.id))} title="先不回答：留在「施工」清單裡，施工者繼續等">
          稍後
        </button>
      </div>
      <code className="perm-command">{a.command}</code>
      <div className="hint">為什麼要問：{why}</div>
      <div className="perm-answers">
        {(a.options ?? []).map((o: string, i: number) => (
          <button key={o} className={i === 0 ? "vsc-button small" : "vsc-button secondary small"} disabled={busy} onClick={() => answer(o)}>
            {o}
          </button>
        ))}
        <button className="vsc-button secondary small" disabled={busy} onClick={bypass} title="權限模式換成「全部允許」：之後都不問（密鑰、Git、系統、專案以外仍拒絕）">
          允許，並切到「全部允許」模式
        </button>
      </div>
      <div className="perm-own">
        <input value={own} placeholder="或告訴施工者怎麼做（例如：改用 npm ci）" onChange={(e) => setOwn(e.target.value)} onKeyDown={(e) => !composing(e) && e.key === "Enter" && own.trim() && answer(own.trim())} />
        <button className="vsc-button secondary small" disabled={busy || !own.trim()} onClick={() => answer(own.trim())}>
          回覆
        </button>
      </div>
      {error && <ErrorLine text={error} />}
    </div>
  );
}
