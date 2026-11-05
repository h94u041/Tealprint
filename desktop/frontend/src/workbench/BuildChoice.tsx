import { useEffect, useRef, useState } from "react";

// 施工 on a block that does not exist yet (dashed) offers two choices:
// 「現在施作」 is the approval (planned first; questions come before building),
// 「加入佇列」 plans a proposal into the work queue to wait for your approval.

const WIDTH = 280;

export default function BuildChoice(props: { small?: boolean; onChoose: (now: boolean) => void }) {
  // Where the menu opens: under the button, kept inside the window (the
  // editor pane is narrow and clips what overflows it).
  const [at, setAt] = useState<{ top: number; left: number } | null>(null);
  const box = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    if (!at) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && setAt(null);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setAt(null);
    const away = () => setAt(null);
    window.addEventListener("mousedown", close);
    window.addEventListener("keydown", esc);
    window.addEventListener("resize", away);
    window.addEventListener("scroll", away, true);
    return () => {
      window.removeEventListener("mousedown", close);
      window.removeEventListener("keydown", esc);
      window.removeEventListener("resize", away);
      window.removeEventListener("scroll", away, true);
    };
  }, [at]);

  const toggle = (e: React.MouseEvent<HTMLButtonElement>) => {
    if (at) return setAt(null);
    const r = e.currentTarget.getBoundingClientRect();
    const width = Math.min(WIDTH, window.innerWidth - 16);
    setAt({ top: r.bottom + 4, left: Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8)) });
  };
  const choose = (now: boolean) => {
    setAt(null);
    props.onChoose(now);
  };

  return (
    <span className="build-choice" ref={box}>
      <button className={props.small ? "be-build-small" : "vsc-button"} aria-haspopup="menu" aria-expanded={!!at} onClick={toggle}>
        施工 ▾
      </button>
      {at && (
        <div className="build-menu" role="menu" style={{ top: at.top, left: at.left, width: Math.min(WIDTH, window.innerWidth - 16) }}>
          <button role="menuitem" onClick={() => choose(true)}>
            <b>現在施作</b>
            <span>按了就是批准：先規劃，有問題先問你，回答完就開始施工</span>
          </button>
          <button role="menuitem" onClick={() => choose(false)}>
            <b>加入佇列</b>
            <span>規劃成提案放進左側的施工佇列，等你批准才施工</span>
          </button>
        </div>
      )}
    </span>
  );
}
