import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import Markdown from "../Markdown";
import { DocText } from "./DocRefs";
import { firstLine } from "./md";
import { Shut } from "./Shut";

// A message as its first line and "…" until clicked (spec 27); opened, all
// of it, starting with the mark to fold it back.

export default function Clamp(props: {
  text: string;
  /** Draw it opened as Markdown (what the builder says). */
  markdown?: boolean;
  /** Keep its lines as they are, in the code font. */
  pre?: boolean;
  /** Before the first line, also when opened: "TealPrint：". */
  prefix?: ReactNode;
  className?: string;
}) {
  const { text } = props;
  const [open, setOpen] = useState(false);
  const [long, setLong] = useState(false);
  const ref = useRef<HTMLSpanElement>(null);
  const first = useMemo(() => (props.markdown ? firstLine(text) : plainFirst(text)), [text, props.markdown]);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || open) return;
    const check = () => setLong(el.scrollWidth > el.clientWidth + 1);
    check();
    const ro = new ResizeObserver(check);
    ro.observe(el);
    return () => ro.disconnect();
  }, [first.line, open]);

  if (open) {
    return (
      <div className={`clamp open ${props.className ?? ""}`}>
        <Shut onClick={() => setOpen(false)} />
        <div className="clamp-body">
          {props.prefix && <span className="clamp-prefix">{props.prefix}</span>}
          {props.markdown ? (
            <Markdown text={text} />
          ) : props.pre ? (
            <pre className="clamp-pre">
              <DocText text={text} />
            </pre>
          ) : (
            <span className="clamp-text">
              <DocText text={text} />
            </span>
          )}
        </div>
      </div>
    );
  }
  const can = first.more || long;
  return (
    <div
      className={`clamp ${can ? "more" : ""} ${props.className ?? ""}`}
      role={can ? "button" : undefined}
      tabIndex={can ? 0 : undefined}
      title={can ? "點一下看全部" : undefined}
      onClick={can ? () => setOpen(true) : undefined}
      onKeyDown={(e) => {
        if (can && (e.key === "Enter" || e.key === " ")) {
          e.preventDefault();
          setOpen(true);
        }
      }}
    >
      <span ref={ref} className="clamp-line">
        {props.prefix && <span className="clamp-prefix">{props.prefix}</span>}
        <DocText text={first.line} />
        {first.more ? "…" : ""}
      </span>
    </div>
  );
}

/** The first line of plain text (what you said, what TealPrint sent). */
function plainFirst(text: string): { line: string; more: boolean } {
  const lines = text.split(/\r?\n/).filter((l) => l.trim());
  return { line: (lines[0] ?? "").trim(), more: lines.length > 1 };
}
