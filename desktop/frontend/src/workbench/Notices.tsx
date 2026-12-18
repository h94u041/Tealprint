import { useState, useSyncExternalStore } from "react";
import { errorWords, splitError } from "./errors";
import { IconCheck, IconClose, IconError, IconInfo } from "./Icons";
import { dismiss, notices, notify, subscribe, type Notice } from "./noticestore";

// The corner where notices show (VS Code's notifications, bottom right above
// the status bar). U4: every action says what it did.

const ICON = { ok: <IconCheck size={14} />, error: <IconError size={14} />, info: <IconInfo size={14} /> };

function One({ n }: { n: Notice }) {
  const [undoing, setUndoing] = useState(false);
  const [open, setOpen] = useState(false);
  const { text, detail } = n.tone === "error" ? splitError(n.text) : { text: n.text, detail: undefined };
  return (
    <div className={`notice ${n.tone}`} role={n.tone === "error" ? "alert" : "status"}>
      <span className="notice-icon">{ICON[n.tone]}</span>
      <div className="notice-body">
        <div className="notice-text">{text}</div>
        {open && detail && <code className="notice-detail">{detail}</code>}
      </div>
      <span className="notice-actions">
        {detail && (
          <button className="text-button-link" onClick={() => setOpen((o) => !o)}>
            {open ? "收起" : "詳細"}
          </button>
        )}
        {n.undo && (
          <button
            className="text-button-link"
            disabled={undoing}
            onClick={async () => {
              setUndoing(true);
              try {
                await n.undo!();
                dismiss(n.id);
                notify({ tone: "ok", text: "已復原。" });
              } catch (e) {
                dismiss(n.id);
                notify({ tone: "error", text: errorWords(e) });
              }
            }}
          >
            {undoing ? "復原中…" : "復原"}
          </button>
        )}
        <button className="notice-close" title="關閉" aria-label="關閉" onClick={() => dismiss(n.id)}>
          <IconClose size={13} />
        </button>
      </span>
    </div>
  );
}

export default function Notices() {
  const list = useSyncExternalStore(subscribe, notices);
  if (list.length === 0) return null;
  return (
    <div className="notices" aria-live="polite">
      {list.map((n) => (
        <One key={n.id} n={n} />
      ))}
    </div>
  );
}
