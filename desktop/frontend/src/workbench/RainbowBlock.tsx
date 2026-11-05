import { useEffect, useRef, useState } from "react";

// The first block (U6): before there is a blueprint, one block with a rainbow
// strip of light. A click and TealPrint says hello, the strip speeds up, and
// it goes on to 施工前. Nothing has to be built first: the blueprint grows
// with what you do, and you never have to use it.

const GREETING = "嗨，我是 TealPrint。我們從施工前開始：先釐清你想做的事，再一起施工。";

export default function RainbowBlock({ name, onGo }: { name?: string; onGo: () => void }) {
  const [going, setGoing] = useState(false);
  const [said, setSaid] = useState(0);
  const timer = useRef(0);

  // The greeting types itself out, then it goes on.
  useEffect(() => {
    if (!going) return;
    if (said < GREETING.length) {
      timer.current = window.setTimeout(() => setSaid((n) => n + 1), 32);
    } else {
      timer.current = window.setTimeout(() => {
        onGo();
        setGoing(false);
        setSaid(0);
      }, 700);
    }
    return () => window.clearTimeout(timer.current);
  }, [going, said, onGo]);

  // The strip runs at an easy pace, and speeds up once clicked.
  const strip = useRef<HTMLSpanElement>(null);
  const speed = useRef(25); // % of the strip a second
  useEffect(() => {
    let frame = 0;
    let last = performance.now();
    let at = 0;
    const tick = (now: number) => {
      const dt = Math.min(0.1, (now - last) / 1000);
      last = now;
      if (going) speed.current = Math.min(900, speed.current * (1 + 2.2 * dt));
      at = (at + speed.current * dt) % 200;
      if (strip.current) strip.current.style.backgroundPosition = `${-at}% 0`;
      frame = requestAnimationFrame(tick);
    };
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches) frame = requestAnimationFrame(tick);
    if (!going) speed.current = 25;
    return () => cancelAnimationFrame(frame);
  }, [going]);

  const go = () => {
    if (going) return;
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return onGo();
    setGoing(true);
  };

  return (
    <div className={`rainbow-stage ${going ? "going" : ""}`}>
      <button className="rainbow-block" onClick={go} title="開始施工前" aria-label="開始施工前">
        <span className="rainbow-top" />
        <span className="rainbow-face">
          <span className="rainbow-name">{name ?? "你的專案"}</span>
          <span className="rainbow-strip" ref={strip} />
        </span>
      </button>
      <div className="rainbow-say" aria-live="polite">
        {going ? GREETING.slice(0, said) : "點一下這塊積木開始"}
        {going && said < GREETING.length && <span className="rainbow-caret" />}
      </div>
      {!going && <div className="hint">積木圖會隨施工自動長出來；不看它也不影響施工。</div>}
    </div>
  );
}
