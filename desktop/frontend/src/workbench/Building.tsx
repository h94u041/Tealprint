import { useEffect, useRef, useState, type ReactNode } from "react";
import type { ActionEvent } from "../api/client";
import { buildEstimate } from "./progress";
import { WaitBox } from "./Questions";

// A construction under way (spec 26, 27): the same lights and floating line
// as the wait for the AI, from the construction's progress and the builder's
// actions. In the side bar it is one line; opened, a box to talk to the
// builder and the button to stop it.

export default function BuildingAI({ events, onSay, extra }: { events: ActionEvent[]; onSay: (text: string) => Promise<unknown>; extra?: ReactNode }) {
  const [now, setNow] = useState(() => Date.now());
  const best = useRef<{ first: number; percent: number }>({ first: 0, percent: 0 });
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 150);
    return () => window.clearInterval(t);
  }, []);

  const s = buildEstimate(events, now);
  // It only moves forward within one construction.
  const first = events[0]?.seq ?? 0;
  if (first !== best.current.first) best.current = { first, percent: 0 };
  best.current.percent = Math.max(best.current.percent, s.percent);
  const meta = [`${s.seconds} 秒`, s.actions > 0 && `${s.actions} 個動作`, s.marks > 0 && `已標記 ${s.marks} 個改動`].filter(Boolean).join(" · ");

  return (
    <WaitBox
      compact
      thin
      percent={best.current.percent}
      now={now}
      verb={s.message || "準備施工"}
      meta={meta}
      line={s.line}
      lineKind="最後的動作"
      lightsTitle="估算：依施工的步驟、施工者的動作與經過的時間，不是確切的進度"
      onAdd={onSay}
      addText="插話"
      placeholder="對施工者說…"
      addedText="已傳給施工者"
      addedHint="施工者下一步會看到"
      extra={extra}
    />
  );
}
