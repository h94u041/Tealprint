import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import type { CoreClient } from "../api/client";
import { BlockText } from "./BlockRefs";
import { index, link, type DocHit, type DocIndex } from "./docref";

// Quotes of documents in what anyone says (docref.ts): hovered, the place in
// the document shows in a window; clicked, the document opens there.

interface Refs {
  ix: DocIndex;
  open: (hit: DocHit) => void;
  show: (hit: DocHit | null, at?: DOMRect) => void;
}

const Ctx = createContext<Refs | null>(null);

export function DocRefProvider(props: { client: CoreClient | null; version: number; onOpen: (hit: DocHit) => void; children: ReactNode }) {
  const { client, version } = props;
  const [ix, setIx] = useState<DocIndex>([]);
  const [card, setCard] = useState<{ hit: DocHit; at: DOMRect } | null>(null);
  const timer = useRef<number>(0);
  const onOpen = useRef(props.onOpen);
  onOpen.current = props.onOpen;

  useEffect(() => {
    if (!client) return setIx([]);
    let alive = true;
    client
      .docs()
      .then((d) => alive && setIx(index(d.documents.filter((x) => x.content))))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, version]);

  const refs = useMemo<Refs>(
    () => ({
      ix,
      open: (hit) => {
        setCard(null);
        onOpen.current(hit);
      },
      // Shown after a moment; hidden a moment later, so the pointer can move onto the window.
      show: (hit, at) => {
        window.clearTimeout(timer.current);
        timer.current = window.setTimeout(() => setCard(hit && at ? { hit, at } : null), hit ? 250 : 200);
      },
    }),
    [ix],
  );

  return (
    <Ctx.Provider value={refs}>
      {props.children}
      {card && createPortal(<Card hit={card.hit} at={card.at} refs={refs} />, document.body)}
    </Ctx.Provider>
  );
}

/** Inside it, quotes are not linked: the documents themselves. */
export function DocRefsOff({ children }: { children: ReactNode }) {
  return <Ctx.Provider value={null}>{children}</Ctx.Provider>;
}

/** Text whose quotes of documents are linked. */
export function DocText({ text }: { text: string }) {
  const refs = useContext(Ctx);
  const pieces = useMemo(() => (refs ? link(text, refs.ix) : null), [text, refs]);
  if (!refs || !pieces || (pieces.length === 1 && !pieces[0].hit)) return <BlockText text={text} />;
  return (
    <>
      {pieces.map((p, i) =>
        p.hit ? (
          <span
            key={i}
            className="doc-ref"
            role="link"
            tabIndex={0}
            onMouseEnter={(e) => refs.show(p.hit!, e.currentTarget.getBoundingClientRect())}
            onMouseLeave={() => refs.show(null)}
            onClick={(e) => {
              e.stopPropagation();
              e.preventDefault();
              refs.open(p.hit!);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.stopPropagation();
                e.preventDefault();
                refs.open(p.hit!);
              }
            }}
          >
            {p.text}
          </span>
        ) : (
          <BlockText key={i} text={p.text} />
        ),
      )}
    </>
  );
}

function Card({ hit, at, refs }: { hit: DocHit; at: DOMRect; refs: Refs }) {
  const W = 380;
  const left = Math.max(8, Math.min(at.left, window.innerWidth - W - 8));
  const below = at.bottom + 6 + 200 < window.innerHeight;
  const style = below ? { left, top: at.bottom + 6, width: W } : { left, bottom: window.innerHeight - at.top + 6, width: W };
  return (
    <div
      className="doc-ref-card"
      style={style}
      role="button"
      tabIndex={-1}
      onMouseEnter={() => refs.show(hit, at)}
      onMouseLeave={() => refs.show(null)}
      onClick={() => refs.open(hit)}
    >
      <div className="doc-ref-where">
        <span className="doc-ref-doc">{hit.name}</span>
        {hit.trail.slice(1).map((t, i) => (
          <span key={i}> › {t}</span>
        ))}
      </div>
      <div className="doc-ref-excerpt">
        {hit.excerpt.map((l, i) => (
          <div key={i}>
            <Mark line={l} quote={hit.quote} />
          </div>
        ))}
      </div>
      <div className="doc-ref-go">點一下跳到文檔這裡</div>
    </div>
  );
}

function Mark({ line, quote }: { line: string; quote: string }) {
  const at = line.indexOf(quote);
  if (at < 0) return <>{line}</>;
  return (
    <>
      {line.slice(0, at)}
      <mark>{quote}</mark>
      {line.slice(at + quote.length)}
    </>
  );
}

/** Opens what is around a quote in a drawn document, scrolls to it and lights it a while. */
export function lightUp(root: HTMLElement, quote: string): boolean {
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  let all = "";
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    nodes.push(n as Text);
    all += (n as Text).data;
  }
  const at = all.indexOf(quote);
  if (at < 0) return false;
  const range = document.createRange();
  let pos = 0;
  for (const n of nodes) {
    const end = pos + n.data.length;
    if (at >= pos && at < end) range.setStart(n, at - pos);
    if (at + quote.length > pos && at + quote.length <= end) {
      range.setEnd(n, at + quote.length - pos);
      break;
    }
    pos = end;
  }
  (range.startContainer.parentElement ?? root).scrollIntoView({ block: "center", behavior: "smooth" });
  const highlights = (CSS as unknown as { highlights?: Map<string, unknown> }).highlights;
  const H = (window as unknown as { Highlight?: new (r: Range) => unknown }).Highlight;
  if (highlights && H) {
    highlights.set("doc-ref", new H(range));
    window.setTimeout(() => highlights.delete("doc-ref"), 4000);
  } else {
    const el = range.startContainer.parentElement;
    el?.classList.add("doc-ref-flash");
    window.setTimeout(() => el?.classList.remove("doc-ref-flash"), 4000);
  }
  return true;
}
