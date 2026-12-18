import { useCallback, useEffect, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";
import { clampBox, followDrag } from "./drag";
import { IconClose } from "./Icons";

// A window that shows up when you point at something. Moved away from where it
// appeared, it stays until you close it, so you can keep several open and compare
// them; otherwise it goes when the pointer leaves.

export interface Card<T> {
  id: number;
  item: T;
  at: DOMRect;
  pinned: boolean;
}

export function useCards<T>() {
  const [cards, setCards] = useState<Card<T>[]>([]);
  const timer = useRef(0);
  const seq = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  /** Shown after a moment; hidden a moment later, so the pointer can move onto the window. */
  const hover = useCallback((item: T | null, at?: DOMRect) => {
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(
      () =>
        setCards((all) => {
          const kept = all.filter((c) => c.pinned);
          return item && at ? [...kept, { id: ++seq.current, item, at, pinned: false }] : kept;
        }),
      item ? 300 : 200,
    );
  }, []);
  const keep = useCallback(() => window.clearTimeout(timer.current), []);
  const pin = useCallback((id: number) => setCards((all) => all.map((c) => (c.id === id ? { ...c, pinned: true } : c))), []);
  const close = useCallback((id: number) => setCards((all) => all.filter((c) => c.id !== id)), []);
  /** Whatever is only hovering goes: you went where it led. */
  const dismiss = useCallback(() => {
    window.clearTimeout(timer.current);
    setCards((all) => all.filter((c) => c.pinned));
  }, []);
  return { cards, hover, keep, pin, close, dismiss };
}

export function FloatCard(props: {
  className: string;
  at: DOMRect;
  width: number;
  pinned: boolean;
  onPin: () => void;
  onClose: () => void;
  onOpen: () => void;
  onEnter: () => void;
  onLeave: () => void;
  children: ReactNode;
}) {
  const [pos, setPos] = useState<{ x: number; y: number } | null>(null);
  const self = useRef<HTMLDivElement>(null);
  const { at, width } = props;
  const left = Math.max(8, Math.min(at.left, window.innerWidth - width - 8));
  const below = at.bottom + 6 + 200 < window.innerHeight;
  const style: CSSProperties = pos ? { left: pos.x, top: pos.y, width } : below ? { left, top: at.bottom + 6, width } : { left, bottom: window.innerHeight - at.top + 6, width };

  const down = (e: ReactPointerEvent) => {
    if (e.button !== 0 || !self.current) return;
    if ((e.target as HTMLElement).closest("button,a,input,[role=button]")) return;
    const box = self.current.getBoundingClientRect();
    followDrag(e, {
      start: props.onPin,
      move: (dx, dy) => setPos(clampBox(box.left + dx, box.top + dy, box.width, box.height, window.innerWidth, window.innerHeight)),
      click: props.onOpen,
    });
  };
  return (
    <div ref={self} className={`${props.className} float-card ${props.pinned ? "pinned" : ""}`} style={style} onPointerDown={down} onMouseEnter={props.onEnter} onMouseLeave={props.onLeave}>
      {props.pinned && (
        <button className="float-card-close" title="關閉這個視窗" onClick={props.onClose}>
          <IconClose size={12} />
        </button>
      )}
      {props.children}
    </div>
  );
}
