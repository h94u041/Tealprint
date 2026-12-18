import { useState, type ReactNode } from "react";
import { DocText } from "./DocRefs";
import { IconInfo } from "./Icons";

// Long text behind small icons (U3 of the 2026-11-20 plan): what a verification
// shows, the command it runs, its address, the idea behind it, a page's lead.
// Pointing at an icon says what is behind it; clicking it keeps the text open
// below until clicked again. The icons and the opened text are placed apart, so
// the icons can sit in a title line and the text under it.

export interface Fact {
  key: string;
  icon: ReactNode;
  /** What it is: 指令, 位址, 原理. */
  label: string;
  /** The text; an empty one is left out. */
  text?: string;
  /** Shown opened instead of the plain text. */
  body?: ReactNode;
  /** Opened, in the code font (a command, an address). */
  code?: boolean;
}

const TIP = 160;

function tip(f: Fact) {
  const t = (f.text ?? "").replace(/\s+/g, " ").trim();
  return `${f.label}：${t.length > TIP ? t.slice(0, TIP) + "…" : t}（點一下展開）`;
}

export function useFacts(facts: Fact[], first: string[] = []) {
  const [open, setOpen] = useState<string[]>(first);
  const shown = facts.filter((f) => f.text && f.text.trim());
  const toggle = (key: string) => setOpen((o) => (o.includes(key) ? o.filter((k) => k !== key) : [...o, key]));
  const icons =
    shown.length > 0 ? (
      <span className="facts-icons">
        {shown.map((f) => {
          const on = open.includes(f.key);
          return (
            <button key={f.key} className={`facts-icon ${on ? "on" : ""}`} title={on ? `收起${f.label}` : tip(f)} aria-label={f.label} aria-expanded={on} onClick={() => toggle(f.key)}>
              {f.icon}
            </button>
          );
        })}
      </span>
    ) : null;
  const opened = shown.filter((f) => open.includes(f.key));
  const texts =
    opened.length > 0 ? (
      <div className="facts-open">
        {opened.map((f) => (
          <div key={f.key} className="facts-line">
            <span className="facts-label">
              {f.icon} {f.label}
            </span>
            <div className={`facts-text ${f.code ? "facts-mono" : ""}`}>{f.body ?? (f.code ? <code>{f.text}</code> : <DocText text={f.text!} />)}</div>
          </div>
        ))}
      </div>
    ) : null;
  return { icons, texts };
}

/** A page's lead as an ⓘ beside its title: icon where the title is, the text under it. */
export function useLead(text: string, label = "說明") {
  return useFacts([{ key: "lead", icon: <IconInfo size={14} />, label, text }]);
}
