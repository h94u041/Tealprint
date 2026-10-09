import { useState } from "react";
import type { CoreClient, SharedChange } from "./api/client";

// Removing a block (spec 7, marks): changes marked to it and to other blocks
// are contained by those features and cannot simply go. TealPrint shows them
// and asks, Questions style; nothing is removed until you answer.

const KEEP = "保留這個積木";
const MOVE = "移除積木，共用的部分改由其他積木擁有（不刪程式碼）";
const AI = "交給 AI 提出拆分提案";

type Stage =
  | { kind: "idle" }
  | { kind: "preview"; shared: SharedChange[] }
  | { kind: "question"; id: string; shared: SharedChange[] };

export default function RemoveBlock(props: { client: CoreClient; blockId: string; name: string; onRequest: () => void }) {
  const { client, blockId, name } = props;
  const [stage, setStage] = useState<Stage>({ kind: "idle" });
  const [own, setOwn] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [note, setNote] = useState<string | null>(null);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  const remove = () =>
    run(async () => {
      const r = await client.removeBlock(blockId);
      if (!r.removed) setStage({ kind: "question", id: r.question, shared: r.shared });
    });

  const answer = (text: string) =>
    run(async () => {
      if (stage.kind !== "question") return;
      const r = await client.answer(stage.id, text);
      setStage({ kind: "idle" });
      if (r.request) {
        setNote("已送出需求，AI 會先提出拆分提案給你看。");
        props.onRequest();
      } else if (text === KEEP) {
        setNote("保留了這個積木。");
      } else if (text !== MOVE) {
        setNote("已記下你的回答，積木沒有移除。");
      }
    });

  const list = (shared: SharedChange[]) => (
    <ul className="shared-list">
      {shared.map((s, i) => (
        <li key={i}>
          <code>{s.path ?? `指令 ${s.command}`}</code> 也屬於「{s.names.join("」「")}」
        </li>
      ))}
    </ul>
  );

  return (
    <div className="remove-block">
      {error && <div className="warn-box">{error}</div>}
      {note && <div className="hint">{note}</div>}
      {stage.kind === "idle" && (
        <button
          className="danger"
          disabled={busy}
          onClick={() => run(async () => setStage({ kind: "preview", shared: (await client.removalPreview(blockId)).shared }))}
        >
          移除這個積木
        </button>
      )}
      {stage.kind === "preview" && (
        <div className="question">
          {stage.shared.length === 0 ? (
            <div>「{name}」的改動沒有被其他功能包含。移除後積木和它的內部功能會從圖上拿掉，程式碼不會被刪除（之後比對時會標出沒有歸屬的程式碼）。</div>
          ) : (
            <>
              <div>「{name}」有 {stage.shared.length} 個改動也被其他功能包含，不能跟著移除：</div>
              {list(stage.shared)}
              <div className="hint">繼續的話，TealPrint 會用問題請你決定怎麼處理。</div>
            </>
          )}
          <div className="row">
            <button className="danger" disabled={busy} onClick={remove}>
              {stage.shared.length === 0 ? "確定移除" : "繼續"}
            </button>
            <button onClick={() => setStage({ kind: "idle" })}>取消</button>
          </div>
        </div>
      )}
      {stage.kind === "question" && (
        <div className="question">
          <div className="hint">需要你決定</div>
          <div>要移除「{name}」，但這些改動也被其他功能包含：</div>
          {list(stage.shared)}
          <div className="row options">
            {[KEEP, MOVE, AI].map((o) => (
              <button key={o} disabled={busy} onClick={() => answer(o)}>
                {o}
              </button>
            ))}
          </div>
          <div className="row">
            <input value={own} placeholder="或自己輸入" onChange={(e) => setOwn(e.target.value)} />
            <button disabled={busy || !own.trim()} onClick={() => answer(own.trim())}>
              回答
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
