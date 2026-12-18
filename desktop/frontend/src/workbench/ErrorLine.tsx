import { useState } from "react";
import { splitError } from "./errors";
import { IconError } from "./Icons";
import { useTrouble } from "./Trouble";

/**
 * An error as the user reads it (U1): the sentence; the original folded under
 * 「詳細」 with a copy; 排錯 beside it when calling the AI failed.
 */
export default function ErrorLine({ text, className }: { text: string; className?: string }) {
  const { text: said, detail, ai } = splitError(text);
  const [open, setOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const trouble = useTrouble({ kind: "ai", lit: ai, title: "查出為什麼呼叫 AI 失敗：用哪個服務、有沒有登入、連不連得到。查的時候不改任何東西。" });
  return (
    <div className={`error-line ${className ?? ""}`} role="alert">
      <div className="error-said">
        <IconError size={13} />
        <span>{said}</span>
        {detail && (
          <button className="text-button-link" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
            {open ? "收起詳細" : "詳細"}
          </button>
        )}
        {ai && trouble.button}
      </div>
      {open && detail && (
        <div className="error-detail">
          <code>{detail}</code>
          <button
            className="text-button-link"
            onClick={() =>
              navigator.clipboard.writeText(detail).then(
                () => (setCopied(true), window.setTimeout(() => setCopied(false), 1200)),
                () => {},
              )
            }
          >
            {copied ? "已複製" : "複製"}
          </button>
        </div>
      )}
      {ai && trouble.panel}
    </div>
  );
}
