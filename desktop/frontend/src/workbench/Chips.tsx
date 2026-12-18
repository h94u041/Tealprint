import type { ReactNode } from "react";
import { usePeek } from "./Peek";
import { scanRefs, placeOfToken } from "./refs";
import type { Place } from "./place";
import { useGo, useSetLit, useTigView } from "./tigview";

// The small things that lead somewhere: a hashid, an intent, a file, a block, a
// document. Every screen uses these, so they look and behave the same everywhere.

function Lead(props: { place: Place; className: string; title?: string; children: ReactNode; onEnter?: () => void; onLeave?: () => void; peek?: boolean }) {
  const go = useGo();
  const peek = usePeek(props.peek ? props.place : null);
  if (!go) return <code className={props.className}>{props.children}</code>;
  return (
    <button
      className={props.className}
      title={props.title}
      onClick={(e) => {
        e.stopPropagation();
        e.preventDefault();
        peek.onMouseLeave?.();
        go(props.place);
      }}
      onMouseEnter={(e) => {
        peek.onMouseEnter?.(e);
        props.onEnter?.();
      }}
      onMouseLeave={() => {
        peek.onMouseLeave?.();
        props.onLeave?.();
      }}
    >
      {props.children}
    </button>
  );
}

/** A hashid: opens its commit. */
export function HashChip({ id, candidate }: { id: string; candidate?: boolean }) {
  return (
    <Lead place={{ kind: "commit", ref: id }} className={`hash-chip ${candidate ? "candidate" : ""}`} title={candidate ? "候選：還沒有接受。點一下打開這個 commit" : "打開這個 commit"} peek>
      {id}
    </Lead>
  );
}

/** An intent: opens its page, with its history. */
export function IntentChip({ id, revision }: { id: string; revision?: number }) {
  return (
    <Lead place={{ kind: "intent", ref: id }} className="hash-chip intent" title="打開這個意圖：它的歷史、關係和對到的程式" peek>
      {id}
      {revision ? `#${revision}` : ""}
    </Lead>
  );
}

/** A file: opens it, at a line when one is given. */
export function FileChip({ path, line, label }: { path: string; line?: number; label?: string }) {
  return (
    <Lead place={{ kind: "file", path, line }} className="file-chip mono" title={`打開 ${path}${line ? `:${line}` : ""}`}>
      {label ?? path}
      {line ? `:${line}` : ""}
    </Lead>
  );
}

/** A block: opens it, and lights it on the graph while pointed at. */
export function BlockChip({ id, name, title }: { id: string; name: string; title?: string }) {
  const setLit = useSetLit();
  return (
    <Lead place={{ kind: "block", id }} className="chip block" title={title ?? "打開這個積木"} onEnter={() => setLit([id])} onLeave={() => setLit([])} peek>
      {name}
    </Lead>
  );
}

/** A document: opens it in the viewer. */
export function DocChip({ path, label }: { path: string; label?: string }) {
  return (
    <Lead place={{ kind: "doc", path }} className="file-chip doc" title={`打開文檔 ${path}`}>
      {label ?? path}
    </Lead>
  );
}

function pieceClass(p: Place) {
  return p.kind === "file" ? "ref-link file" : "ref-link";
}

/** Text in which hashids, intents and paths this project really has are linked. */
export function RefText({ text }: { text: string }) {
  const { known } = useTigView();
  const go = useGo();
  if (!go) return <>{text}</>;
  const pieces = scanRefs(text, known);
  if (pieces.length === 1 && !pieces[0].place) return <>{text}</>;
  return (
    <>
      {pieces.map((p, i) => (p.place ? <RefLink key={i} text={p.text} place={p.place} /> : p.text))}
    </>
  );
}

function RefLink({ text, place }: { text: string; place: Place }) {
  return (
    <Lead place={place} className={pieceClass(place)} peek={place.kind !== "file"}>
      {text}
    </Lead>
  );
}

/** Code in what someone wrote: when it names something the project has, it leads there. */
export function CodeRef({ text }: { text: string }) {
  const { known } = useTigView();
  const go = useGo();
  const place = go ? placeOfToken(text.trim(), known) : null;
  if (!place) return <code>{text}</code>;
  return (
    <Lead place={place} className={`${pieceClass(place)} code`} peek={place.kind !== "file"}>
      {text}
    </Lead>
  );
}
