// Typing with an input method (注音, 倉頡, 拼音…): while a word is being
// composed, Enter, the arrows and Tab belong to the input method — picking a
// candidate, committing — not to the box. WebView2 does not always say
// isComposing on the key that commits; keyCode 229 says it then.

/** Whether the key belongs to the input method composing a word. */
export function composing(e: { nativeEvent: KeyboardEvent } | KeyboardEvent): boolean {
  const k = "nativeEvent" in e ? e.nativeEvent : e;
  return k.isComposing || k.keyCode === 229;
}

/**
 * Lights up the word being composed in any text box, only while it is being
 * composed (item 7): a mirror of the box finds where the word is, and a glow
 * sits over it. Installed once for the whole app.
 */
export function installComposeGlow() {
  let box: HTMLTextAreaElement | HTMLInputElement | null = null;
  let start = 0;
  let length = 0;
  let layer: HTMLDivElement | null = null;
  let frame = 0;

  const clear = () => {
    box = null;
    cancelAnimationFrame(frame);
    layer?.remove();
    layer = null;
  };

  const draw = () => {
    if (!box || length === 0) {
      layer?.replaceChildren();
      return;
    }
    const rects = wordRects(box, start, length);
    if (!layer) {
      layer = document.createElement("div");
      layer.className = "ime-glow-layer";
      document.body.appendChild(layer);
    }
    layer.replaceChildren(
      ...rects.map((r) => {
        const d = document.createElement("div");
        d.className = "ime-glow";
        Object.assign(d.style, { left: `${r.left}px`, top: `${r.top}px`, width: `${r.width}px`, height: `${r.height}px` });
        return d;
      }),
    );
  };
  const later = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(draw);
  };

  const isBox = (t: EventTarget | null): t is HTMLTextAreaElement | HTMLInputElement =>
    t instanceof HTMLTextAreaElement || (t instanceof HTMLInputElement && /^(text|search|url|email|)$/.test(t.type));

  document.addEventListener("compositionstart", (e) => {
    if (!isBox(e.target)) return;
    box = e.target;
    start = Math.min(box.selectionStart ?? 0, box.selectionEnd ?? 0);
    length = 0;
  });
  document.addEventListener("compositionupdate", (e) => {
    if (e.target !== box) return;
    length = e.data.length;
    later(); // the box shows the new word after this event
  });
  document.addEventListener("input", (e) => e.target === box && later(), true);
  document.addEventListener("compositionend", clear);
  document.addEventListener("focusout", (e) => e.target === box && clear());
  document.addEventListener("scroll", () => box && later(), true);
  window.addEventListener("resize", () => box && later());
}

/** Where the text [start, start+length) of a box is on screen. */
function wordRects(box: HTMLTextAreaElement | HTMLInputElement, start: number, length: number): DOMRect[] {
  const style = getComputedStyle(box);
  const mirror = document.createElement("div");
  const copy = ["boxSizing", "width", "fontFamily", "fontSize", "fontWeight", "fontStyle", "letterSpacing", "lineHeight", "textTransform", "wordSpacing", "textIndent",
    "paddingTop", "paddingRight", "paddingBottom", "paddingLeft", "borderTopWidth", "borderRightWidth", "borderBottomWidth", "borderLeftWidth", "tabSize"] as const;
  for (const k of copy) mirror.style[k] = style[k];
  const multiline = box instanceof HTMLTextAreaElement;
  Object.assign(mirror.style, {
    position: "fixed", visibility: "hidden", left: "0", top: "0", overflow: "hidden", borderStyle: "solid",
    whiteSpace: multiline ? "pre-wrap" : "pre", overflowWrap: multiline ? "break-word" : "normal", height: "auto",
  });
  const value = box.value;
  mirror.append(document.createTextNode(value.slice(0, start)));
  const word = document.createElement("span");
  word.textContent = value.slice(start, start + length) || "​";
  mirror.append(word, document.createTextNode(value.slice(start + length) || "​"));
  document.body.appendChild(mirror);
  const at = box.getBoundingClientRect();
  const base = mirror.getBoundingClientRect();
  const out: DOMRect[] = [];
  for (const r of word.getClientRects()) {
    const left = at.left + (r.left - base.left) - box.scrollLeft;
    const top = at.top + (r.top - base.top) - box.scrollTop;
    // Only what shows inside the box.
    if (top + r.height < at.top || top > at.bottom || left > at.right || left + r.width < at.left) continue;
    out.push(new DOMRect(left, top, r.width, r.height));
  }
  mirror.remove();
  return out;
}
