// Moving what floats on the screen: a block's label, a preview card, a node of the
// document map. A press that does not travel is a click, so these still open what
// they show. Where things were put is a per-viewer convenience: the app works
// without it, and what is stored is not trusted to be well formed.

export const DRAG_THRESHOLD = 4;

/** Asks every graph to put its labels back on their blocks. */
export const RESET_LABELS = "tealprint:reset-labels";

export const travelled = (dx: number, dy: number) => Math.hypot(dx, dy) >= DRAG_THRESHOLD;

/** Keeps a box on the screen: its top on it, and enough of its width to grab again. */
export function clampBox(x: number, y: number, w: number, h: number, vw: number, vh: number, keep = 40) {
  return {
    x: Math.min(Math.max(x, keep - w), vw - keep),
    y: Math.min(Math.max(y, 0), Math.max(0, vh - Math.min(h, keep))),
  };
}

export type Offset = [number, number];

/** What was stored, keeping only what is really an offset. */
export function parseOffsets(raw: string | null): Record<string, Offset> {
  const out: Record<string, Offset> = {};
  if (!raw) return out;
  let v: unknown;
  try {
    v = JSON.parse(raw);
  } catch {
    return out;
  }
  if (!v || typeof v !== "object" || Array.isArray(v)) return out;
  for (const [k, o] of Object.entries(v)) {
    if (Array.isArray(o) && o.length === 2 && o.every((n) => typeof n === "number" && Number.isFinite(n))) out[k] = [o[0], o[1]];
  }
  return out;
}

const NAME = "tealprint.offsets.";

export function loadOffsets(key: string | null | undefined): Record<string, Offset> {
  if (!key) return {};
  try {
    return parseOffsets(localStorage.getItem(NAME + key));
  } catch {
    return {};
  }
}

export function saveOffsets(key: string | null | undefined, offsets: Record<string, Offset>) {
  if (!key) return;
  try {
    localStorage.setItem(NAME + key, JSON.stringify(offsets));
  } catch {
    // not saved: fine
  }
}

/** Follows a press until it is let go; only when it travelled is it a drag, otherwise a click. */
export function followDrag(
  down: { clientX: number; clientY: number },
  on: { start?: () => void; move: (dx: number, dy: number) => void; end?: (dx: number, dy: number) => void; click?: () => void },
) {
  const { clientX: x0, clientY: y0 } = down;
  let dragging = false;
  const move = (e: PointerEvent) => {
    const dx = e.clientX - x0;
    const dy = e.clientY - y0;
    if (!dragging) {
      if (!travelled(dx, dy)) return;
      dragging = true;
      document.body.classList.add("float-dragging");
      on.start?.();
    }
    on.move(dx, dy);
  };
  const stop = (e: PointerEvent) => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", stop);
    window.removeEventListener("pointercancel", stop);
    document.body.classList.remove("float-dragging");
    if (dragging) on.end?.(e.clientX - x0, e.clientY - y0);
    else if (e.type === "pointerup") on.click?.();
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", stop);
  window.addEventListener("pointercancel", stop);
}
