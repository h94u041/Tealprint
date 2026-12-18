import { createContext, useContext, useMemo, type MouseEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import BlockBadge from "./BlockBadge";
import { FloatCard, useCards } from "./FloatCard";
import { intentWords } from "./docpieces";
import { KIND_TEXT } from "./kinds";
import type { Place } from "./place";
import { useGo, useTigView } from "./tigview";

// Pointing at a hashid, an intent or a block shows what it is without going there:
// a window you can drag away and keep beside what you are reading.

interface Peeking {
  show: (place: Place, at: DOMRect) => void;
  hide: () => void;
}

const Ctx = createContext<Peeking | null>(null);

export function PeekProvider({ children }: { children: ReactNode }) {
  const { cards, hover, keep, pin, close, dismiss } = useCards<Place>();
  const go = useGo();
  const value = useMemo<Peeking>(() => ({ show: (place, at) => hover(place, at), hide: () => hover(null) }), [hover]);
  return (
    <Ctx.Provider value={value}>
      {children}
      {cards.length > 0 &&
        createPortal(
          cards.map((c) => (
            <FloatCard
              key={c.id}
              className="peek-card"
              at={c.at}
              width={340}
              pinned={c.pinned}
              onPin={() => pin(c.id)}
              onClose={() => close(c.id)}
              onOpen={() => {
                dismiss();
                go?.(c.item);
              }}
              onEnter={keep}
              onLeave={() => !c.pinned && hover(null)}
            >
              <PeekBody place={c.item} />
            </FloatCard>
          )),
          document.body,
        )}
    </Ctx.Provider>
  );
}

/** The handlers that make something show its window when pointed at. */
export function usePeek(place: Place | null) {
  const peek = useContext(Ctx);
  if (!peek || !place) return {};
  return {
    onMouseEnter: (e: MouseEvent<HTMLElement>) => peek.show(place, e.currentTarget.getBoundingClientRect()),
    onMouseLeave: () => peek.hide(),
  };
}

const ACCEPTANCE: Record<string, string> = { candidate: "候選：還沒有人接受", accepted: "已接受", rejected: "已拒絕" };

function PeekBody({ place }: { place: Place }) {
  const view = useTigView();
  const { rel } = view;
  if (place.kind === "commit") {
    const c = rel?.commits.find((x) => x.short === place.ref || x.id.startsWith(place.ref));
    const said = (rel?.sentences ?? []).filter((s) => s.ids?.includes(place.ref));
    const blocks = (rel?.blocks ?? []).filter((b) => b.commits?.includes(place.ref));
    if (!c) return <PeekHead code={place.ref} title="commit" body="找不到這個 commit。" />;
    return (
      <>
        <PeekHead code={c.short} title={c.undone ? "已撤回" : ACCEPTANCE[c.acceptance ?? ""] ?? "commit"} body={c.intent} />
        <PeekFacts rows={[c.files?.length ? `改到 ${c.files.length} 個檔案` : "", blocks.length ? `積木：${blocks.map((b) => b.name).join("、")}` : "", said.length ? `${said.length} 句文句對到它` : "還沒有文句對到它"]} />
        {said.slice(0, 2).map((s) => (
          <div key={`${s.path}:${s.line}`} className="peek-quote">
            {s.text}
          </div>
        ))}
        <div className="peek-go">點一下打開；拖曳可以留在畫面上</div>
      </>
    );
  }
  if (place.kind === "intent") {
    const i = view.intents.find((x) => x.short === place.ref);
    const on = (rel?.sentences ?? []).find((s) => s.intents?.some((x) => x.short === place.ref));
    const here = on?.intents?.find((x) => x.short === place.ref);
    if (!i && !here) return <PeekHead code={place.ref} title="意圖" body="找不到這個意圖。" />;
    const relations = here?.relations?.length ?? 0;
    return (
      <>
        <PeekHead code={place.ref} title={intentWords({ state: i?.state ?? here!.state, review: i?.review ?? here?.review, by: i?.by ?? here?.by, via: i?.via ?? here?.via })} body={i?.text ?? here!.text} />
        <PeekFacts rows={[i?.disputed || here?.disputed ? "有爭議：決定互相衝突，還沒有人定案" : "", on ? `在 ${on.path}:${on.line}` : "已不在文檔裡", relations ? `和 ${relations} 個意圖有關` : ""]} />
        <div className="peek-go">點一下打開；拖曳可以留在畫面上</div>
      </>
    );
  }
  if (place.kind === "block") {
    const b = rel?.blocks.find((x) => x.id === place.id);
    const st = view.standings.get(place.id);
    return (
      <>
        <PeekHead title={KIND_TEXT[b?.kind ?? ""] ?? "積木"} body={b?.name ?? place.id} />
        <div className="peek-badge">
          <BlockBadge standing={st} />
        </div>
        <PeekFacts rows={[st?.sentences ? `已對照 ${st.matched} / ${st.sentences} 句` : "沒有文句", b?.commits?.length ? `${b.commits.length} 個 hashid` : ""]} />
        <div className="peek-go">點一下打開；拖曳可以留在畫面上</div>
      </>
    );
  }
  return null;
}

function PeekHead(props: { code?: string; title: string; body: string }) {
  return (
    <>
      <div className="peek-head">
        {props.code && <code className="hash-chip">{props.code}</code>}
        <span className="hint">{props.title}</span>
      </div>
      <div className="peek-text">{props.body}</div>
    </>
  );
}

function PeekFacts({ rows }: { rows: string[] }) {
  const shown = rows.filter(Boolean);
  if (!shown.length) return null;
  return (
    <div className="peek-facts">
      {shown.map((r) => (
        <div key={r}>{r}</div>
      ))}
    </div>
  );
}
