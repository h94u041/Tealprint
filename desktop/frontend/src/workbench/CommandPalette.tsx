import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import { composing } from "./ime";

// The command palette, like VS Code's: Ctrl+P opens blocks by name, ">"
// switches to commands (Ctrl+Shift+P opens there), "%" searches the whole
// project's text, and it doubles as an input box for commands that need words
// (a request, for example).

export interface Command {
  id: string;
  category: string;
  label: string;
  keys?: string;
  run: () => void;
}

export interface QuickItem {
  id: string;
  label: string;
  detail?: string;
  /** A heading shown above the first item of a group. */
  section?: string;
  /** Always first and always shown, whatever is typed. */
  pinned?: boolean;
  run: () => void;
}

export type PaletteMode =
  | { kind: "quick"; prefix: string }
  | { kind: "input"; prompt: string; placeholder: string; onSubmit: (text: string) => void };

/** Fuzzy match: the query's letters in order; returns their positions or null. */
export function fuzzy(text: string, query: string): number[] | null {
  const t = text.toLowerCase();
  const q = query.toLowerCase().replace(/\s+/g, "");
  const hits: number[] = [];
  let from = 0;
  for (const ch of q) {
    const at = t.indexOf(ch, from);
    if (at < 0) return null;
    hits.push(at);
    from = at + 1;
  }
  return hits;
}

/** How far a match spreads: the first matched character to the last. */
export function span(hits: number[]): number {
  return hits.length ? hits[hits.length - 1] - hits[0] : 0;
}

function Highlight({ text, hits }: { text: string; hits: number[] }) {
  const set = new Set(hits);
  return (
    <>
      {[...text].map((ch, i) =>
        set.has(i) ? (
          <b key={i} className="hit">
            {ch}
          </b>
        ) : (
          <span key={i}>{ch}</span>
        ),
      )}
    </>
  );
}

export default function CommandPalette(props: {
  mode: PaletteMode;
  commands: Command[];
  items: QuickItem[];
  /** Full-text search ("%"); absent: not offered. */
  search?: (q: string) => Promise<QuickItem[]>;
  onClose: () => void;
}) {
  const { mode } = props;
  const [query, setQuery] = useState(mode.kind === "quick" ? mode.prefix : "");
  const [active, setActive] = useState(0);
  const [found, setFound] = useState<{ q: string; items: QuickItem[] } | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);

  useEffect(() => input.current?.focus(), []);

  const commandsMode = mode.kind === "quick" && query.startsWith(">");
  const searchMode = mode.kind === "quick" && !!props.search && query.startsWith("%");
  const searchText = searchMode ? query.slice(1).trim() : "";
  useEffect(() => {
    if (!searchText || !props.search) return;
    let live = true;
    const t = setTimeout(() => {
      props.search!(searchText).then(
        (items) => live && setFound({ q: searchText, items }),
        () => live && setFound({ q: searchText, items: [] }),
      );
    }, 250);
    return () => {
      live = false;
      clearTimeout(t);
    };
  }, [searchText, props.search]);

  const results = useMemo(() => {
    if (mode.kind === "input") return [];
    if (searchMode) {
      return (found?.q === searchText ? found.items : []).map((it) => ({ key: it.id, text: it.label, hits: [] as number[], detail: it.detail, run: it.run }));
    }
    if (commandsMode) {
      const q = query.slice(1).trim();
      return props.commands
        .map((c) => ({ c, hits: fuzzy(`${c.category}: ${c.label}`, q) }))
        .filter((r) => r.hits)
        // The tightest match first: 「顯示施工」 before 「顯示檔案（…提出施工）」.
        .sort((a, b) => span(a.hits!) - span(b.hits!))
        .map((r) => ({ key: r.c.id, text: `${r.c.category}: ${r.c.label}`, hits: r.hits!, detail: r.c.keys, run: r.c.run }));
    }
    const q = query.trim();
    return props.items
      .map((it) => ({ it, hits: it.pinned ? ([] as number[]) : fuzzy(it.label, q) }))
      .filter((r) => r.hits)
      .sort((a, b) => (a.it.pinned !== b.it.pinned ? (a.it.pinned ? -1 : 1) : a.hits!.length && b.hits!.length ? a.hits![0] - b.hits![0] : 0))
      .map((r) => ({ key: r.it.id, text: r.it.label, hits: r.hits!, detail: r.it.detail, run: r.it.run, section: r.it.section }));
  }, [query, mode, props.commands, props.items, commandsMode, searchMode, searchText, found]);

  useEffect(() => setActive(0), [query]);
  useEffect(() => {
    list.current?.querySelector(".palette-item.active")?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const choose = (i: number) => {
    if (mode.kind === "input") {
      if (query.trim()) {
        props.onClose();
        mode.onSubmit(query.trim());
      }
      return;
    }
    const r = results[i];
    if (!r) return;
    props.onClose();
    r.run();
  };

  return (
    <div className="palette-backdrop" onMouseDown={props.onClose}>
      <div className="palette" onMouseDown={(e) => e.stopPropagation()}>
        {mode.kind === "input" && <div className="palette-prompt">{mode.prompt}</div>}
        <input
          ref={input}
          className="palette-input"
          value={query}
          placeholder={mode.kind === "input" ? mode.placeholder : commandsMode ? "輸入指令名稱" : searchMode ? "輸入要找的文字（積木、名詞、記憶、施工標記、文件、程式碼）" : props.search ? "輸入積木名稱開啟它；> 執行指令；% 全文檢索" : "輸入積木名稱開啟它，或輸入 > 執行指令"}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (composing(e)) return; // the input method picks the word
            if (e.key === "Escape") props.onClose();
            else if (e.key === "ArrowDown") {
              e.preventDefault();
              setActive((a) => Math.min(a + 1, results.length - 1));
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((a) => Math.max(a - 1, 0));
            } else if (e.key === "Enter") {
              e.preventDefault();
              choose(active);
            }
          }}
        />
        {mode.kind === "quick" && (
          <div className="palette-list" ref={list}>
            {results.length === 0 && (
              <div className="palette-empty">
                {commandsMode ? "沒有符合的指令" : searchMode ? (!searchText ? "輸入要找的文字" : found?.q === searchText ? "沒有找到" : "搜尋中…") : "沒有符合的積木"}
              </div>
            )}
            {results.map((r, i) => (
              <Fragment key={r.key}>
              {sectionOf(r) && (i === 0 || sectionOf(results[i - 1]) !== sectionOf(r)) && <div className="palette-section">{sectionOf(r)}</div>}
              <div className={`palette-item ${i === active ? "active" : ""}`} onMouseMove={() => setActive(i)} onClick={() => choose(i)}>
                <span className="palette-label">
                  <Highlight text={r.text} hits={r.hits} />
                </span>
                {r.detail && <span className="palette-detail">{r.detail}</span>}
              </div>
              </Fragment>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

function sectionOf(r: object): string | undefined {
  return (r as { section?: string }).section;
}
