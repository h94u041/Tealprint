import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { CoreSession } from "../api/client";
import { errorWords } from "./errors";

// Hold F9 to speak into whatever box you are typing in (U2, U3): the
// recording goes to the core, a provider with an API key turns it into text,
// and the text goes in where the caret is. Without such a provider it says
// an API key is needed.

type State = { kind: "idle" } | { kind: "listening" } | { kind: "writing" } | { kind: "hint"; text: string; settings?: boolean };

/** A box you can type into: where the words go. */
function typingTarget(el: Element | null): HTMLInputElement | HTMLTextAreaElement | HTMLElement | null {
  if (el instanceof HTMLTextAreaElement && !el.readOnly && !el.disabled) return el;
  if (el instanceof HTMLInputElement && !el.readOnly && !el.disabled && /^(text|search|url|email|)$/.test(el.type)) return el;
  if (el instanceof HTMLElement && el.isContentEditable) return el;
  return null;
}

/** Puts text in at the caret the way typing would, so the page sees the change. */
function insert(target: HTMLElement, text: string) {
  target.focus();
  if (!document.execCommand("insertText", false, text) && (target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement)) {
    target.setRangeText(text, target.selectionStart ?? target.value.length, target.selectionEnd ?? target.value.length, "end");
    target.dispatchEvent(new Event("input", { bubbles: true }));
  }
}

export default function Voice({ session, onOpenSettings }: { session: CoreSession; onOpenSettings: () => void }) {
  const [state, setState] = useState<State>({ kind: "idle" });
  const recorder = useRef<MediaRecorder | null>(null);
  const target = useRef<HTMLElement | null>(null);
  // F9 is down: the recording starts only after the microphone opens.
  const held = useRef(false);
  const hintTimer = useRef(0);

  const hint = (text: string, settings?: boolean) => {
    window.clearTimeout(hintTimer.current);
    setState({ kind: "hint", text, settings });
    hintTimer.current = window.setTimeout(() => setState({ kind: "idle" }), settings ? 8000 : 4000);
  };

  useEffect(() => {
    const start = async () => {
      const box = typingTarget(document.activeElement);
      if (!box) return hint("先點一個輸入框，再按住 F9 說話");
      const ready = await session.speechReady().catch(() => ({ ready: false }));
      if (!ready.ready) return hint("語音輸入需要 API key：在設定加入 OpenAI（或其他 OpenAI 相容、能轉寫語音的服務）的 key", true);
      let stream: MediaStream;
      try {
        stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      } catch {
        return hint("拿不到麥克風：請確認這台電腦有麥克風，並允許 TealPrint 使用");
      }
      if (!held.current) {
        stream.getTracks().forEach((t) => t.stop());
        return hint("太短了：按住 F9 說完再放開");
      }
      const chunks: Blob[] = [];
      const rec = new MediaRecorder(stream);
      rec.ondataavailable = (e) => e.data.size && chunks.push(e.data);
      rec.onstop = async () => {
        stream.getTracks().forEach((t) => t.stop());
        recorder.current = null;
        const audio = new Blob(chunks, { type: rec.mimeType || "audio/webm" });
        if (audio.size < 2000) return hint("太短了：按住 F9 說完再放開");
        setState({ kind: "writing" });
        try {
          const r = await session.transcribe(audio);
          if (r.ok && r.text) {
            setState({ kind: "idle" });
            if (target.current) insert(target.current, r.text);
          } else if (r.needKey) hint("語音輸入需要 API key：在設定加入 OpenAI（或其他 OpenAI 相容、能轉寫語音的服務）的 key", true);
          else hint(r.ok ? "沒有聽到內容" : `轉成文字失敗：${r.error ?? ""}`);
        } catch (e) {
          hint(`轉成文字失敗：${errorWords(e)}`);
        }
      };
      target.current = box;
      recorder.current = rec;
      rec.start();
      setState({ kind: "listening" });
    };
    const down = (e: KeyboardEvent) => {
      if (e.key !== "F9") return;
      e.preventDefault();
      if (e.repeat || held.current || recorder.current) return;
      held.current = true;
      start();
    };
    const stop = () => {
      held.current = false;
      if (recorder.current?.state === "recording") recorder.current.stop();
    };
    const up = (e: KeyboardEvent) => {
      if (e.key !== "F9") return;
      e.preventDefault();
      stop();
    };
    // Leaving the window while holding F9 ends the recording too.
    const blur = stop;
    window.addEventListener("keydown", down, true);
    window.addEventListener("keyup", up, true);
    window.addEventListener("blur", blur);
    return () => {
      window.removeEventListener("keydown", down, true);
      window.removeEventListener("keyup", up, true);
      window.removeEventListener("blur", blur);
    };
  }, [session]);

  return (
    <>
      <span className={`status-voice ${state.kind === "listening" ? "on" : ""}`} title="在任何輸入框按住 F9 說話，放開後轉成文字（需要能轉寫語音的 API key）">
        <span className="voice-dot" /> 按住 F9 說話
      </span>
      {state.kind !== "idle" &&
        createPortal(
          <div className={`voice-toast ${state.kind}`} role="status">
            {state.kind === "listening" ? (
              <>
                <span className="voice-bars">
                  <span />
                  <span />
                  <span />
                  <span />
                </span>
                正在聽…放開 F9 結束
              </>
            ) : state.kind === "writing" ? (
              "轉成文字中…"
            ) : (
              <>
                <span>{state.text}</span>
                {state.settings && (
                  <button
                    onClick={() => {
                      setState({ kind: "idle" });
                      onOpenSettings();
                    }}
                  >
                    開啟設定
                  </button>
                )}
              </>
            )}
          </div>,
          document.body,
        )}
    </>
  );
}
