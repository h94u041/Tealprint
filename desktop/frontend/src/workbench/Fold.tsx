import { useEffect, useState, type ReactNode } from "react";
import { FoldMark } from "./Shut";

// A section shown as one line until clicked (spec 24, 26): the project
// panel's settings, the work panel's past proposals and conversation.
// Opened, its head starts with the mark to fold it back (spec 27).

const FOLD_EVENT = "tealprint:fold";
const foldKey = (id: string) => `tealprint.fold.${id}`;

/** Opens one folded section (e.g. from the main screen). */
export function openFold(id: string) {
  try {
    localStorage.setItem(foldKey(id), "1");
  } catch {}
  window.dispatchEvent(new CustomEvent(FOLD_EVENT, { detail: id }));
}

/** A section shown as one line until clicked; remembered per section. */
export default function Fold({ id, title, children }: { id: string; title: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(foldKey(id)) === "1";
    } catch {
      return false;
    }
  });
  useEffect(() => {
    const on = (e: Event) => (e as CustomEvent).detail === id && setOpen(true);
    window.addEventListener(FOLD_EVENT, on);
    return () => window.removeEventListener(FOLD_EVENT, on);
  }, [id]);
  const toggle = () =>
    setOpen((v) => {
      try {
        localStorage.setItem(foldKey(id), v ? "0" : "1");
      } catch {}
      return !v;
    });
  return (
    <section className={`fold ${open ? "open" : ""}`}>
      <button className="fold-head" onClick={toggle} aria-expanded={open} title={open ? "收起" : "展開"}>
        <FoldMark open={open} size={14} />
        {title}
      </button>
      {open && <div className="fold-body">{children}</div>}
    </section>
  );
}
