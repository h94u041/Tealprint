import { createContext, useContext, useMemo, type ReactNode } from "react";
import type { SkeletonNode } from "../api/client";
import { RefText } from "./Chips";
import { cutsAName } from "./refs";

// Features named in what is said link to their block (item 6): in a reply,
// 「問候」 or 問候 opens the block's tab, so you see where the thing talked
// about is and what state it is in. Only names of two characters or more are
// linked, the longest first, so 「登入頁」 is not cut into 「登入」.

interface Refs {
  blocks: SkeletonNode[];
  find: RegExp | null;
  open: (id: string) => void;
}

const Ctx = createContext<Refs | null>(null);

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

export function BlockRefProvider(props: { nodes: SkeletonNode[]; onOpen: (id: string) => void; children: ReactNode }) {
  const value = useMemo(() => {
    const blocks = props.nodes.filter((n) => n.type === "Block" && (n.name ?? "").trim().length >= 2);
    const names = [...new Set(blocks.map((n) => n.name!.trim()))].sort((a, b) => b.length - a.length);
    return { blocks, find: names.length ? new RegExp(names.map(escape).join("|"), "g") : null, open: props.onOpen };
  }, [props.nodes, props.onOpen]);
  return <Ctx.Provider value={value}>{props.children}</Ctx.Provider>;
}

/** Leaves text as it is (where links would be in the way: an editor, a name). */
export function BlockRefsOff({ children }: { children: ReactNode }) {
  return <Ctx.Provider value={null}>{children}</Ctx.Provider>;
}

const STATUS: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在" };

/** Text whose feature names open their blocks. */
export function BlockText({ text }: { text: string }) {
  const refs = useContext(Ctx);
  const pieces = useMemo(() => {
    if (!refs?.find) return null;
    const out: (string | SkeletonNode)[] = [];
    let last = 0;
    for (const m of text.matchAll(refs.find)) {
      const node = refs.blocks.find((b) => b.name!.trim() === m[0]);
      if (!node || cutsAName(text, m.index!, m.index! + m[0].length)) continue;
      if (m.index! > last) out.push(text.slice(last, m.index));
      out.push(node);
      last = m.index! + m[0].length;
    }
    if (!out.length) return null;
    if (last < text.length) out.push(text.slice(last));
    return out;
  }, [text, refs]);
  if (!refs) return <>{text}</>;
  if (!pieces) return <RefText text={text} />;
  return (
    <>
      {pieces.map((p, i) =>
        typeof p === "string" ? (
          <RefText key={i} text={p} />
        ) : (
          <span
            key={i}
            className={`block-ref ${p.status ?? ""}`}
            role="link"
            tabIndex={0}
            title={`打開積木「${p.name}」${p.status ? `（${STATUS[p.status]}）` : ""}`}
            onClick={(e) => {
              e.stopPropagation();
              e.preventDefault();
              refs.open(p.id);
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              e.stopPropagation();
              e.preventDefault();
              refs.open(p.id);
            }}
          >
            {p.name}
          </span>
        ),
      )}
    </>
  );
}
