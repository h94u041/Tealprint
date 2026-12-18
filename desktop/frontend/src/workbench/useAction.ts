import { useCallback, useEffect, useRef, useState } from "react";
import { errorWords } from "./errors";
import { notify } from "./noticestore";

// One way for every action to answer (U4 of the 2026-11-20 plan): pressed, it
// says 處理中 at once and cannot be pressed again; done, it shows a check for
// a moment and the corner says what it did (with 復原 when it can be taken
// back); failed, the corner says why in Chinese.

const DONE_FOR = 1400;

/**
 * For a place whose buttons all go through one shared function: the button just
 * pressed shows 處理中 at once and a check when it is done, without naming it.
 */
export async function pressed<T>(f: () => Promise<T>): Promise<T> {
  const b = typeof document !== "undefined" && document.activeElement instanceof HTMLButtonElement ? document.activeElement : null;
  b?.classList.add("is-busy");
  try {
    const r = await f();
    b?.classList.remove("is-busy");
    if (b?.isConnected) {
      b.classList.add("is-done");
      setTimeout(() => b.classList.remove("is-done"), DONE_FOR);
    }
    return r;
  } catch (e) {
    b?.classList.remove("is-busy");
    throw e;
  }
}

export interface ActionOptions {
  /** What it did, said in the corner; none: nothing is said when it works. */
  ok?: string;
  /** Takes it back, offered with ok. */
  undo?: () => Promise<unknown>;
  /** The place pressed shows the failure itself (else the corner says it). */
  onError?: (words: string) => void;
}

export function useAction() {
  const [busy, setBusy] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  /** Runs f as the action named key; resolves true when it worked. */
  const run = useCallback(async (key: string, f: () => Promise<unknown>, o: ActionOptions = {}): Promise<boolean> => {
    setBusy(key);
    setDone(null);
    try {
      await f();
      setDone(key);
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => setDone((d) => (d === key ? null : d)), DONE_FOR);
      if (o.ok) notify({ tone: "ok", text: o.ok, undo: o.undo });
      return true;
    } catch (e) {
      // Said where it was pressed when that place shows errors; else in the corner.
      const words = errorWords(e);
      if (o.onError) o.onError(words);
      else notify({ tone: "error", text: words });
      return false;
    } finally {
      setBusy((b) => (b === key ? null : b));
    }
  }, []);

  /** A button's state for the action named key: class and whether it can be pressed. */
  const state = (key: string) => ({
    disabled: busy === key,
    className: busy === key ? "is-busy" : done === key ? "is-done" : "",
    "aria-busy": busy === key,
  });

  return { run, busy, done, state, isBusy: (key: string) => busy === key, isDone: (key: string) => done === key };
}
