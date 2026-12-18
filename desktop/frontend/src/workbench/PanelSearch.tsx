import { useEffect, useMemo, useRef, useState } from "react";
import type { CoreClient, FileEntry, SearchHit } from "../api/client";
import type { Command, QuickItem } from "./CommandPalette";
import { excerptWords, flat, rank, refKind, type Findable, type FoundGroup } from "./finder";
import { IconClose, IconSearch } from "./Icons";
import { composing } from "./ime";
import type { Place } from "./place";
import type { TigView } from "./tigview";

// Finding anything from the edge of the bottom panel: a feature, a block, a sentence,
// an intent, a commit, a file, or words in the project. A feature found is a feature
// used: choosing it runs it, so nobody has to remember where its button is.

const HIT_TEXT: Record<SearchHit["kind"], string> = { block: "積木", definition: "名詞", memory: "記憶", mark: "施工標記", doc: "文件", code: "程式碼" };

export interface Finding {
  q: string;
  groups: FoundGroup[];
  items: ReturnType<typeof flat>;
  active: number;
  setActive: (i: number) => void;
  searching: boolean;
}

/** Everything the box looks through, kept together so the box and the list agree. */
export function useFinding(props: { q: string; client: CoreClient | null; view: TigView; commands: Command[]; blocks: QuickItem[]; go: (p: Place) => void; openHit: (h: SearchHit) => void; enabled: boolean }): Finding {
  const { q, client, enabled, view } = props;
  // The commands are made anew on every draw; what matters is whether the list changed.
  const commandsNow = useRef(props.commands);
  commandsNow.current = props.commands;
  const commandKey = props.commands.map((c) => c.id + c.label).join("\n");
  const [files, setFiles] = useState<FileEntry[]>([]);
  const [found, setFound] = useState<{ q: string; hits: SearchHit[] } | null>(null);
  const [direct, setDirect] = useState<{ q: string; item: Findable } | null>(null);
  const [active, setActive] = useState(0);
  const text = q.trim();
  const go = props.go;
  const openHit = useRef(props.openHit);
  openHit.current = props.openHit;

  // The files as they are now, not as they were when the project opened.
  useEffect(() => {
    if (!enabled || !client) return;
    let alive = true;
    client
      .files()
      .then((f) => alive && setFiles(f.files))
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, enabled]);

  useEffect(() => {
    if (!enabled || !client || text.length < 2) return;
    let alive = true;
    const t = window.setTimeout(() => {
      client.search(text).then(
        (hits) => alive && setFound({ q: text, hits }),
        () => alive && setFound({ q: text, hits: [] }),
      );
    }, 250);
    return () => {
      alive = false;
      window.clearTimeout(t);
    };
  }, [client, enabled, text]);

  // A reference someone typed: asked of tig, so it reaches what no list holds (an old revision, an event).
  useEffect(() => {
    setDirect(null);
    if (!enabled || !client || !refKind(text)) return;
    let alive = true;
    client
      .tigShow(text)
      .then((r) => {
        if (!alive) return;
        const label = (kind: string, what: string) => ({ id: `direct:${text}`, group: "直達" as const, label: `打開${kind} ${text}`, detail: what });
        if (r.intent) setDirect({ q: text, item: { ...label("意圖", r.intent.text), run: () => go({ kind: "intent", ref: text }) } });
        else if (r.work) setDirect({ q: text, item: { ...label("commit", ""), run: () => go({ kind: "commit", ref: r.work!.short }) } });
        else if (r.event) setDirect({ q: text, item: { ...label("事件", r.event.text ?? r.event.kind), run: () => go({ kind: "intent", ref: r.event!.short }) } });
        else if (r.line) {
          const p = r.line.places?.[0];
          const line = r.line;
          setDirect({ q: text, item: { ...label("文句", line.text), run: () => p && go({ kind: "sentence", path: p.path, line: p.line, text: line.text }) } });
        }
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, enabled, text, go]);

  const sources = useMemo<Findable[]>(() => {
    if (!enabled) return [];
    const out: Findable[] = [];
    for (const c of commandsNow.current) out.push({ id: `cmd:${c.id}`, group: "功能", label: c.label, detail: c.category, keywords: c.keywords, keys: c.keys, run: () => commandsNow.current.find((x) => x.id === c.id)?.run() });
    for (const b of props.blocks) out.push({ id: `block:${b.id}`, group: "積木", label: b.label, detail: b.detail, run: b.run });
    for (const s of view.rel?.sentences ?? []) out.push({ id: `s:${s.path}#${s.line}#${s.text}`, group: "文句", label: s.text, detail: `${s.path}:${s.line}`, run: () => go({ kind: "sentence", path: s.path, line: s.line, text: s.text }) });
    for (const i of view.intents) out.push({ id: `i:${i.short}`, group: "意圖", label: `${i.short} ${i.text}`, detail: i.state, run: () => go({ kind: "intent", ref: i.short }) });
    for (const c of view.rel?.commits ?? []) out.push({ id: `c:${c.short}`, group: "commit", label: `${c.short} ${c.intent}`, detail: c.acceptance === "candidate" ? "候選" : undefined, run: () => go({ kind: "commit", ref: c.short }) });
    for (const f of files) out.push({ id: `f:${f.path}`, group: "檔案", label: f.path, run: () => go({ kind: "file", path: f.path }) });
    return out;
  }, [enabled, commandKey, props.blocks, view.rel, view.intents, files, go]);

  const groups = useMemo(() => {
    if (!text) return [];
    const list = [...sources];
    if (direct?.q === text) list.push(direct.item);
    const out = rank(text, list);
    // Words found in the project's text: ranked by the search itself, shown last.
    const hits = found?.q === text ? found.hits : [];
    if (hits.length) {
      const items = hits.slice(0, 8).map((h) => ({
        id: `hit:${h.id}`,
        group: "全文" as const,
        label: h.title,
        detail: `${HIT_TEXT[h.kind] ?? h.kind}${h.excerpt ? " · " + excerptWords(h.excerpt) : ""}`,
        run: () => openHit.current(h),
        score: 0,
        hits: [] as number[],
      }));
      out.push({ group: "全文", total: hits.length, items });
    }
    return out;
  }, [text, sources, direct, found]);
  const items = useMemo(() => flat(groups), [groups]);
  useEffect(() => setActive(0), [text]);
  const searching = text.length >= 2 && found?.q !== text;
  return { q: text, groups, items, active: Math.min(active, Math.max(0, items.length - 1)), setActive, searching };
}

/** The search on the panel's edge: an icon that opens into a box. */
export function PanelSearchBox(props: { value: string | null; onChange: (q: string | null) => void; finding: Finding; onChoose: (i: number) => void }) {
  const input = useRef<HTMLInputElement>(null);
  const open = props.value !== null;
  useEffect(() => {
    if (open) input.current?.focus();
  }, [open]);
  if (!open) {
    return (
      <button className="panel-search-icon" title="搜尋：功能、積木、文句、意圖、commit、檔案、全文（Ctrl+Shift+F）" aria-label="搜尋" onClick={() => props.onChange("")}>
        <IconSearch size={14} />
      </button>
    );
  }
  const { finding } = props;
  return (
    <span className="panel-search-box">
      <IconSearch size={13} />
      <input
        ref={input}
        value={props.value ?? ""}
        placeholder="找功能、積木、文句、意圖、hashid、檔案…"
        aria-label="搜尋"
        onChange={(e) => props.onChange(e.target.value)}
        onKeyDown={(e) => {
          if (composing(e)) return;
          if (e.key === "Escape") {
            e.preventDefault();
            props.onChange(null);
          } else if (e.key === "ArrowDown") {
            e.preventDefault();
            finding.setActive(Math.min(finding.active + 1, finding.items.length - 1));
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            finding.setActive(Math.max(finding.active - 1, 0));
          } else if (e.key === "Enter") {
            e.preventDefault();
            props.onChoose(finding.active);
          }
        }}
      />
      <button title="收起（Esc）" aria-label="收起搜尋" onClick={() => props.onChange(null)}>
        <IconClose size={12} />
      </button>
    </span>
  );
}

const Highlight = ({ text, hits }: { text: string; hits: number[] }) => {
  if (!hits.length) return <>{text}</>;
  const set = new Set(hits);
  return (
    <>
      {[...text].map((ch, i) =>
        set.has(i) ? (
          <b key={i} className="hit">
            {ch}
          </b>
        ) : (
          ch
        ),
      )}
    </>
  );
};

/** What was found, in place of the panel's view. */
export function PanelSearchResults(props: { finding: Finding; onChoose: (i: number) => void }) {
  const { finding } = props;
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => {
    list.current?.querySelector(".find-item.active")?.scrollIntoView({ block: "nearest" });
  }, [finding.active]);
  if (!finding.q) return <div className="panel-message">輸入要找的東西。功能選了就會直接執行。</div>;
  let n = -1;
  return (
    <div className="find-results" ref={list}>
      {finding.groups.length === 0 && <div className="panel-message">{finding.searching ? "搜尋中…" : "沒有找到。"}</div>}
      {finding.groups.map((g) => (
        <div key={g.group}>
          <div className="find-group">
            {g.group}
            <span className="hint">{g.total > g.items.length ? `前 ${g.items.length} 項，共 ${g.total} 項` : `${g.total} 項`}</span>
          </div>
          {g.items.map((it) => {
            n++;
            const at = n;
            return (
              <div key={it.id} className={`find-item ${at === finding.active ? "active" : ""}`} role="option" aria-selected={at === finding.active} onMouseMove={() => finding.setActive(at)} onClick={() => props.onChoose(at)}>
                <span className="find-label">
                  <Highlight text={it.label} hits={it.hits} />
                </span>
                {it.keys && <kbd>{it.keys}</kbd>}
                {it.detail && <span className="find-detail">{it.detail}</span>}
              </div>
            );
          })}
        </div>
      ))}
    </div>
  );
}
