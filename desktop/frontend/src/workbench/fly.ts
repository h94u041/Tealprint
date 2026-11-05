// A page that closes flies into the button that opens it again (U4), so you
// see where to find it. Without the button (or with reduced motion) it just
// closes.

export function flyInto(el: HTMLElement | null, anchorId: string): Promise<void> {
  const target = document.getElementById(anchorId);
  if (!el || !target || !el.animate || matchMedia("(prefers-reduced-motion: reduce)").matches) return Promise.resolve();
  const from = el.getBoundingClientRect();
  const to = target.getBoundingClientRect();
  const dx = to.left + to.width / 2 - (from.left + from.width / 2);
  const dy = to.top + to.height / 2 - (from.top + from.height / 2);
  const scale = Math.max(0.02, Math.min(to.width / from.width, to.height / from.height));
  const run = el.animate(
    [
      { transform: "none", opacity: 1, borderRadius: "0px" },
      { transform: `translate(${dx * 0.2}px, ${dy * 0.2}px) scale(0.8)`, opacity: 0.95, borderRadius: "12px", offset: 0.35 },
      { transform: `translate(${dx}px, ${dy}px) scale(${scale})`, opacity: 0.2, borderRadius: "40px" },
    ],
    { duration: 520, easing: "cubic-bezier(0.5, 0, 0.75, 0.6)", fill: "forwards" },
  );
  return run.finished.then(
    () => undefined,
    () => undefined,
  );
}
