import { useEffect, useRef, useState } from "react";
import { IconChevron } from "./Icons";

// The one menu at the top left (U1): what you can do, in a few groups, the
// most used first. It replaces the row of 專案／檢視／施工／說明 buttons; every
// other command stays in the command palette (Ctrl+Shift+P).

export type MenuItem = { label: string; keys?: string; run: () => void };
export type MenuGroup = { title: string; items: MenuItem[] };

/** Where the 施工前 page flies back to when it closes (U4). */
export const MENU_ANCHOR = "action-menu";

export default function ActionMenu({ groups, pulse }: { groups: MenuGroup[]; pulse?: number }) {
  const [open, setOpen] = useState(false);
  const [glow, setGlow] = useState(false);
  const box = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    window.addEventListener("mousedown", close);
    window.addEventListener("keydown", esc);
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("keydown", esc);
    };
  }, [open]);

  // Something just landed here: light up a moment, so you see where it went.
  useEffect(() => {
    if (!pulse) return;
    setGlow(true);
    const t = setTimeout(() => setGlow(false), 1200);
    return () => clearTimeout(t);
  }, [pulse]);

  return (
    <span className="action-menu" ref={box}>
      <button id={MENU_ANCHOR} className={`${open ? "on" : ""} ${glow ? "glow" : ""}`} onClick={() => setOpen((v) => !v)} title="施工、檢視、專案與說明">
        <span>施工</span>
        <IconChevron size={12} className="action-menu-chevron" open={open} />
      </button>
      {open && (
        <div className="action-menu-list" role="menu">
          {groups.map((g) => (
            <div key={g.title} className="action-menu-group">
              <div className="action-menu-title">{g.title}</div>
              {g.items.map((it) => (
                <button
                  key={it.label}
                  role="menuitem"
                  onClick={() => {
                    setOpen(false);
                    it.run();
                  }}
                >
                  <span>{it.label}</span>
                  {it.keys && <kbd>{it.keys}</kbd>}
                </button>
              ))}
            </div>
          ))}
        </div>
      )}
    </span>
  );
}
