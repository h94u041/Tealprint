import { useState, type ReactNode } from "react";
import { IconChevron, IconCollapse } from "./Icons";

// Everything opened starts with the same small mark to fold it back (spec 27):
// a box with a bar. Folded, it starts with ▸ instead.

/** The button at the start of an opened box. */
export function Shut({ onClick, title = "收起" }: { onClick: () => void; title?: string }) {
  return (
    <button
      type="button"
      className="shut"
      title={title}
      aria-label={title}
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
    >
      <IconCollapse size={12} />
    </button>
  );
}

/** The same mark inside something that is itself the button (a card's or a section's head). */
export function ShutMark() {
  return (
    <span className="shut" aria-hidden>
      <IconCollapse size={12} />
    </span>
  );
}

/** ▸ while folded, the mark while open: for a head that toggles. */
export function FoldMark({ open, size = 13 }: { open: boolean; size?: number }) {
  return open ? <ShutMark /> : <IconChevron size={size} />;
}

/** A line that opens to a box starting with the mark (in place of <details>). */
export function Expand({ summary, className, children }: { summary: ReactNode; className?: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  if (!open) {
    return (
      <button type="button" className={`expand-line ${className ?? ""}`} onClick={() => setOpen(true)} aria-expanded={false}>
        <IconChevron size={12} />
        {summary}
      </button>
    );
  }
  return (
    <div className={`expand-box ${className ?? ""}`}>
      <div className="expand-head">
        <Shut onClick={() => setOpen(false)} />
        {summary}
      </div>
      {children}
    </div>
  );
}
