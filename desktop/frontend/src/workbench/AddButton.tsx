import { useState } from "react";
import type { ButtonSpec, CoreClient } from "../api/client";
import { errorWords } from "./buttons";
import ErrorLine from "./ErrorLine";
import { notify } from "./noticestore";

// Adding a button by hand: no AI involved. It is kept like any other and nothing runs
// until it is pressed.

const KINDS: { kind: ButtonSpec["kind"]; text: string; command: string; open: string }[] = [
  { kind: "service", text: "服務（一直跑）", command: "npm run dev", open: "http://localhost:8080" },
  { kind: "command", text: "指令（跑完結束）", command: "npm test", open: "" },
  { kind: "app", text: "程式（有自己的視窗）", command: "", open: "" },
  { kind: "open", text: "打開（網址或專案裡的檔案）", command: "", open: "http://localhost:8080" },
];

export default function AddButton(props: { client: CoreClient; onAdded: () => void; onClose: () => void }) {
  const [kind, setKind] = useState<ButtonSpec["kind"]>("service");
  const [title, setTitle] = useState("");
  const [command, setCommand] = useState("");
  const [open, setOpen] = useState("");
  const [dir, setDir] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const shape = KINDS.find((k) => k.kind === kind)!;
  const needsCommand = kind !== "open";
  const ready = needsCommand ? command.trim() !== "" : open.trim() !== "";
  const add = async () => {
    setBusy(true);
    setError(null);
    try {
      const made = await props.client.addButton({
        kind,
        title: title.trim(),
        ...(needsCommand ? { command: command.trim() } : {}),
        ...(kind !== "command" && kind !== "app" && open.trim() ? { open: open.trim() } : {}),
        ...(needsCommand && dir.trim() ? { dir: dir.trim() } : {}),
      });
      // U4: say what was done, and offer to take it back.
      notify({
        tone: "ok",
        text: `已新增按鍵「${made.title || title.trim() || command.trim()}」，在「留下的按鍵」裡。`,
        undo: async () => {
          await props.client.removeButton(made.id);
          props.onAdded();
        },
      });
      props.onAdded();
      props.onClose();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="verify-add">
      <label>
        種類
        <select value={kind} onChange={(e) => setKind(e.target.value as ButtonSpec["kind"])}>
          {KINDS.map((k) => (
            <option key={k.kind} value={k.kind}>
              {k.text}
            </option>
          ))}
        </select>
      </label>
      <label>
        名稱
        <input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="按鍵上的字；不寫就用指令" aria-label="名稱" />
      </label>
      {needsCommand && (
        <label>
          指令
          <input value={command} onChange={(e) => setCommand(e.target.value)} placeholder={shape.command} aria-label="指令" spellCheck={false} />
        </label>
      )}
      {(kind === "service" || kind === "open") && (
        <label>
          {kind === "open" ? "打開" : "位址"}
          <input value={open} onChange={(e) => setOpen(e.target.value)} placeholder={shape.open} aria-label="位址" spellCheck={false} />
        </label>
      )}
      {needsCommand && (
        <label>
          資料夾
          <input value={dir} onChange={(e) => setDir(e.target.value)} placeholder="不在專案根目錄執行時才要寫，例如 web" aria-label="資料夾" spellCheck={false} />
        </label>
      )}
      {error && <ErrorLine text={error} />}
      <div className="row">
        <button className={`vsc-button ${busy ? "is-busy" : ""}`} disabled={busy || !ready} aria-busy={busy} onClick={add}>
          {busy ? "處理中…" : "留下這個按鍵"}
        </button>
        <button className="vsc-button secondary" onClick={props.onClose}>
          取消
        </button>
      </div>
    </div>
  );
}
