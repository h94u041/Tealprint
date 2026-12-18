import { useEffect, useMemo, useState } from "react";
import type { CoreClient, TigIntentEvent, TigIntentFork, TigIntentHistory, TigIntentRelation, TigIntentView, TigSet } from "../api/client";
import { BlockChip, FileChip, HashChip, IntentChip } from "./Chips";
import { intentWords, reasonWords, sentenceKey, stamp } from "./docpieces";
import { composing } from "./ime";
import { useAmbient, useGo, useTigView } from "./tigview";
import { errorWords } from "./errors";
import { pressed } from "./useAction";

// An intent on a page of its own: what it says, where it is, who decided what, what
// it has to do with other intents, and everything that ever happened to it. With no
// reference, the list of all of them, the retired ones too.

const STATE: Record<string, string> = { proposed: "推測", confirmed: "已確認", superseded: "已取代", deprecated: "已淘汰", rejected: "已否決" };
const SYNC: Record<string, string> = { ok: "和文檔一致", unsynced: "文檔改過，還沒有同步", review: "改過，等你確認", superseded: "被別的取代了", missing: "文檔裡找不到了", disputed: "有爭議" };
const WHO: Record<string, string> = { human: "你", ai: "AI", tool: "程式" };
const VIA: Record<string, string> = { direct: "直接", smooth: "暢通模式", analysis: "逆向標記", reverse: "逆向標記", builder: "施工者", planner: "規劃", agent: "其他 agent", init: "全部算成一個", migrated: "舊標記轉來" };
const EVENT: Record<string, string> = {
  proposed: "提出",
  confirmed: "確認",
  revised: "改了內容",
  touched: "所在的行被改到",
  split: "從別的意圖拆出來",
  composed: "由別的意圖合成",
  superseded: "被取代",
  deprecated: "淘汰",
  rejected: "否決",
  spans: "文字移動，內容沒變",
};
const RELATION: Record<string, string> = { depends_on: "依賴", part_of: "屬於", parallel: "獨立於" };
const ACCEPTANCE: Record<string, string> = { candidate: "候選", accepted: "已接受", rejected: "已拒絕" };

const person = (by?: string, via?: string, actor?: string) => [WHO[by ?? ""] ?? by, VIA[via ?? ""] ?? via, actor].filter(Boolean).join("・");

export default function IntentPage(props: { client: CoreClient; intent: string; version: number }) {
  if (!props.intent) return <IntentList />;
  return <OneIntent key={props.intent} {...props} />;
}

function IntentList() {
  const view = useTigView();
  const [q, setQ] = useState("");
  const [state, setState] = useState("all");
  const words = q.trim().toLowerCase();
  const counts = useMemo(() => {
    const out = new Map<string, number>();
    for (const i of view.intents) out.set(i.state, (out.get(i.state) ?? 0) + 1);
    return out;
  }, [view.intents]);
  const shown = view.intents.filter((i) => (state === "all" || i.state === state) && (!words || i.short.includes(words) || i.text.toLowerCase().includes(words)));
  return (
    <div className="editor-page commit-page intent-page">
      <h2>意圖</h2>
      <div className="commit-tools">
        <div className="seg small">
          <button className={state === "all" ? "on" : ""} onClick={() => setState("all")}>
            全部 {view.intents.length}
          </button>
          {[...counts.entries()].map(([k, n]) => (
            <button key={k} className={state === k ? "on" : ""} onClick={() => setState(k)}>
              {STATE[k] ?? k} {n}
            </button>
          ))}
        </div>
        <input className="vsc-input small" value={q} placeholder="找意圖編號或內容" onChange={(e) => setQ(e.target.value)} onKeyDown={(e) => !composing(e) && e.key === "Escape" && setQ("")} />
      </div>
      {view.intents.length === 0 && <div className="hint">還沒有意圖。文檔同步之後，每一行會記下一個意圖。</div>}
      {view.intents.length > 0 && shown.length === 0 && <div className="hint">沒有符合的意圖。</div>}
      <ul className="intent-list">
        {shown.map((i) => (
          <li key={i.short}>
            <IntentChip id={i.short} revision={i.revision} />
            <span className="intent-list-text">{i.text}</span>
            {i.disputed && <span className="tag state dispute">有爭議</span>}
            {i.review && <span className="tag state ask">改過，等你確認</span>}
            <span className="hint">{STATE[i.state] ?? i.state}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function OneIntent(props: { client: CoreClient; intent: string; version: number }) {
  const { client, intent: ref, version } = props;
  const view = useTigView();
  const go = useGo();
  const [one, setOne] = useState<TigIntentView | null>(null);
  const [log, setLog] = useState<TigIntentHistory | null>(null);
  const [set, setSet] = useState<TigSet | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let alive = true;
    client
      .tigShowIntent(ref)
      .then((r) => {
        if (!alive) return;
        setOne(r.intent ?? null);
        setError(r.intent ? null : "找不到這個意圖。");
      })
      .catch((e) => alive && setError(errorWords(e)));
    client
      .tigIntentLog(ref)
      .then((l) => alive && setLog(l))
      .catch(() => alive && setLog(null));
    client
      .tigSet({ intents: [ref.split("#")[0]] })
      .then((s) => alive && setSet(s))
      .catch(() => alive && setSet(null));
    return () => {
      alive = false;
    };
  }, [client, ref, version, tick]);

  const blockIds = useMemo(() => {
    const short = ref.split("#")[0];
    const out = new Set<string>();
    for (const s of view.rel?.sentences ?? []) if (s.intents?.some((i) => i.short === short) || view.states.get(sentenceKey(s))?.disputes.includes(short)) for (const b of s.blocks ?? []) out.add(b);
    return [...out];
  }, [view.rel, view.states, ref]);
  useAmbient(`intent:${ref}`, blockIds);

  const act = async (f: () => Promise<unknown>, words: string) => {
    setBusy(true);
    setNote(null);
    try {
      await pressed(f);
      setNote(words);
      setTick((n) => n + 1);
      view.refresh();
    } catch (e) {
      setNote(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (error) return <div className="editor-message error-text">{error}</div>;
  if (!one) return <div className="editor-message">載入意圖…</div>;
  const short = one.short;
  const disputed = one.sync === "disputed" || !!one.forks?.length;
  const names = new Map((view.rel?.blocks ?? []).map((b) => [b.id, b.name]));
  const canConfirm = one.state === "proposed" || one.sync === "review" || disputed;
  const canReject = one.state === "proposed" || disputed;
  const canRetire = one.state === "confirmed" || disputed;
  // One side of a dispute may have taken the mark off the line; the line itself is still there, in the same words.
  const places = one.places?.length ? one.places : (view.rel?.sentences ?? []).filter((s) => view.states.get(sentenceKey(s))?.disputes.includes(short)).map((s) => ({ path: s.path, line: s.line, ref: short }));

  return (
    <div className="editor-page commit-page intent-page">
      <h2>
        <code className="hash-chip">
          {short}#{one.revision}
        </code>{" "}
        {one.text}
      </h2>
      <div className="hint">
        {intentWords({ state: one.state, by: one.by, via: one.via })}
        {one.actor ? `・${one.actor}` : ""} · {SYNC[one.sync] ?? one.sync}
        {!one.current && " · 這不是最新的版本"}
      </div>
      {one.previous && (
        <div className="hint">
          上一版：{one.previous.text}
          {one.previous.reason ? `（${one.previous.reason}）` : ""}
        </div>
      )}
      {disputed && <div className="notice-box warn">對這個意圖有互相衝突的決定，還沒有人定案。下面選一個，就是你的最後決定。</div>}
      <div className="doc-rel-actions">
        {canConfirm && (
          <button className="vsc-button small" disabled={busy} title="這句的意思沒錯" onClick={() => act(() => client.tigDecideIntent(short, "confirm"), "已確認這個意圖。")}>
            這句沒錯
          </button>
        )}
        {canReject && (
          <button className="vsc-button small secondary" disabled={busy} title="這句不是原本的意思" onClick={() => act(() => client.tigDecideIntent(short, "reject"), "已否決這個意圖。")}>
            這句不對
          </button>
        )}
        {canRetire && (
          <button className="vsc-button small secondary" disabled={busy} title="不再適用；文句還在文檔裡" onClick={() => act(() => client.tigDecideIntent(short, "retire"), "已淘汰，文句還在文檔裡。")}>
            淘汰
          </button>
        )}
        {note && <span className="hint">{note}</span>}
      </div>

      <h3>在文檔的位置（{places.length}）</h3>
      {!places.length && <div className="hint">文檔裡已經沒有這一行。</div>}
      <ul className="commit-marks">
        {places.map((p) => (
          <li key={`${p.path}:${p.line}`}>
            <button className="be-link mono" title="打開文檔的這一句" onClick={() => go?.({ kind: "sentence", path: p.path, line: p.line, text: one.text })}>
              {p.path}:{p.line}
            </button>
          </li>
        ))}
      </ul>

      <h3>對到的程式（{one.works?.length ?? 0}）</h3>
      {!one.works?.length && <div className="hint">還沒有程式對到它：這是設計，還沒有施工。</div>}
      <ul className="intent-works">
        {one.works?.map((w) => (
          <li key={w.short}>
            <HashChip id={w.short} candidate={w.acceptance === "candidate"} />
            <span className="tag">{ACCEPTANCE[w.acceptance] ?? w.acceptance}</span>
            <span className="hint">
              {w.state === "proposed" ? "等你確認" : w.state === "confirmed" ? "已確認" : w.state === "rejected" ? "已否決" : w.state}
              {person(w.by, w.via) ? `　${person(w.by, w.via)}` : ""}
            </span>
            {w.reason && <span className="hint">依據：{reasonWords(w.reason)}</span>}
            {w.state === "proposed" && (
              <span className="doc-rel-actions">
                <button className="vsc-button small" disabled={busy} onClick={() => act(() => client.tigDecideLink(short, w.short, "confirmed"), "已確認這個對應。")}>
                  程式對得上
                </button>
                <button className="vsc-button small secondary" disabled={busy} onClick={() => act(() => client.tigDecideLink(short, w.short, "rejected"), "已否決這個對應，不會再提議。")}>
                  程式對不上
                </button>
              </span>
            )}
          </li>
        ))}
      </ul>

      <h3>和其他意圖的關係（{one.relations?.length ?? 0}）</h3>
      {!one.relations?.length && <div className="hint">還沒有人說過它和其他意圖有關。</div>}
      <ul className="intent-relations">
        {one.relations?.map((r) => (
          <RelationRow key={`${r.kind}:${r.with}:${r.incoming ? 1 : 0}`} relation={r} self={short} busy={busy} onDecide={(state) => act(() => (r.incoming ? client.tigRelate(r.with, short, r.kind, state) : client.tigRelate(short, r.with, r.kind, state)), state === "confirmed" ? "已確認這個關係。" : "已否決這個關係，不會再提議。")} />
        ))}
      </ul>
      {!!one.rejected?.length && (
        <details className="intent-rejected">
          <summary className="hint">否決過的關係（{one.rejected.length}）</summary>
          <ul className="intent-relations">
            {one.rejected.map((r) => (
              <RelationRow key={`${r.kind}:${r.with}:${r.incoming ? 1 : 0}`} relation={r} self={short} busy={busy} />
            ))}
          </ul>
        </details>
      )}

      {(blockIds.length > 0 || !!set?.files?.length) && <h3>積木和檔案</h3>}
      {blockIds.length > 0 && (
        <div className="chip-row">
          {blockIds.map((b) => (
            <BlockChip key={b} id={b} name={names.get(b) ?? b} />
          ))}
        </div>
      )}
      {!!set?.files?.length && (
        <div className="chip-row">
          {set.files.map((f) => (
            <FileChip key={f} path={f} />
          ))}
        </div>
      )}

      {!!one.forks?.length && (
        <>
          <h3>互相衝突的決定</h3>
          {one.forks.map((f) => (
            <Fork key={f.after} fork={f} />
          ))}
        </>
      )}

      <h3>全部歷史（{log?.log?.length ?? 0}）</h3>
      <ol className="intent-log">
        {[...(log?.log ?? [])].reverse().map((e) => (
          <EventRow key={e.id} event={e} />
        ))}
      </ol>
    </div>
  );
}

function RelationRow(props: { relation: TigIntentRelation; self: string; busy: boolean; onDecide?: (state: "confirmed" | "rejected") => void }) {
  const { relation: r } = props;
  const view = useTigView();
  const other = view.intents.find((i) => i.short === r.with);
  const word = RELATION[r.kind] ?? r.kind;
  return (
    <li>
      <span className="intent-relation-words">
        {r.incoming ? (
          <>
            <IntentChip id={r.with} /> {word} <span className="hint">這個意圖</span>
          </>
        ) : (
          <>
            <span className="hint">這個意圖</span> {word} <IntentChip id={r.with} />
          </>
        )}
      </span>
      {other && <span className="intent-list-text">{other.text}</span>}
      <span className="hint">
        {r.state === "proposed" ? "提議，等你確認" : r.state === "confirmed" ? "已確認" : r.state === "rejected" ? "已否決" : r.state}
        {person(r.by, r.via, r.actor) ? `　${person(r.by, r.via, r.actor)}` : ""}
      </span>
      {r.reason && <span className="hint">依據：{reasonWords(r.reason)}</span>}
      {r.state === "proposed" && props.onDecide && (
        <span className="doc-rel-actions">
          <button className="vsc-button small" disabled={props.busy} onClick={() => props.onDecide!("confirmed")}>
            對
          </button>
          <button className="vsc-button small secondary" disabled={props.busy} onClick={() => props.onDecide!("rejected")}>
            不對
          </button>
        </span>
      )}
    </li>
  );
}

function Fork({ fork }: { fork: TigIntentFork }) {
  return (
    <ul className="intent-fork">
      {fork.events.map((e) => (
        <li key={e.id}>
          <b>{EVENT[e.kind] ?? e.kind}</b>
          <span className="hint">
            {person(e.by, e.via, e.actor)}
            {e.at ? `　${stamp(e.at)}` : ""}
          </span>
          {e.reason && <span className="hint">{e.reason}</span>}
        </li>
      ))}
    </ul>
  );
}

function EventRow({ event: e }: { event: TigIntentEvent }) {
  return (
    <li>
      <span className="intent-log-kind">{EVENT[e.kind] ?? e.kind}</span>
      <span className="hint">
        第 {e.revision} 版 · {person(e.by, e.via, e.actor)} · {stamp(e.at)}
      </span>
      {e.text && <div className="intent-log-text">{e.text}</div>}
      {e.reason && <div className="hint">{e.reason}</div>}
    </li>
  );
}
