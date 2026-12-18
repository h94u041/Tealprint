import { useEffect, useRef, useState } from "react";
import type { CoreClient, Flow } from "../api/client";
import { changeSetFeature, QuestionBox, STEPPED } from "../FlowPanel";
import { IconQuestion } from "./Icons";
import { QuestionSteps } from "./Questions";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// A proposal's questions on the main screen (spec 27): the side bar keeps
// one line with 「回答 N 題」; here the planner's questions go one at a time
// (as in 開始施工前) and the builder's are answered as they are. When none
// is left the page closes itself and the side bar shows what comes next.

export default function AnswerPage(props: {
  /** The ChangeSet; empty for the questions of no proposal. */
  id: string;
  client: CoreClient;
  flow: Flow | null;
  names: Map<string, string>;
  reload: () => Promise<void>;
  /** Close this page and show the work side bar. */
  onDone: () => void;
}) {
  const { id, client, flow } = props;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const answered = useRef(false);

  const cs = id ? flow?.changeSets.find((c) => c.id === id) : undefined;
  const open = (flow?.questions ?? []).filter((q) => q.attrs.status === "open" && (id ? q.attrs.changeSet === id : !q.attrs.changeSet && q.attrs.kind !== "doc"));
  const stepped = cs?.attrs.status === "waiting_answers" ? open.filter((q) => STEPPED.has(q.attrs.kind)) : [];
  const asIs = open.filter((q) => !stepped.includes(q));
  // 「現在施作」: the last answer plans it again and builds it.
  const now = !!cs && flow?.requests.find((r) => r.id === cs.attrs.request)?.attrs.build === true;

  // Everything answered here: back to the side bar.
  useEffect(() => {
    if (answered.current && flow && open.length === 0) props.onDone();
  }, [flow, open.length]);

  if (!flow) return <div className="editor-message">載入問題…</div>;

  const answer = async (qid: string, text: string) => {
    setBusy(true);
    setError(null);
    try {
      answered.current = true;
      await client.answer(qid, text);
      await props.reload();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="answer-page">
      <h1>
        <IconQuestion size={22} />
        {id ? "回答提案的問題" : "需要你回答的問題"}
      </h1>
      {cs && (
        <div className="answer-of">
          <span className="answer-feature">{changeSetFeature(cs.attrs, props.names)}</span>
          <span className="answer-goal">{cs.attrs.goal}</span>
        </div>
      )}
      {open.length === 0 ? (
        <>
          <p className="lead hint">這裡的問題都回答了。</p>
          <button className="vsc-button secondary" onClick={props.onDone}>
            回到施工
          </button>
        </>
      ) : (
        <p className="lead hint">
          {stepped.length > 0
            ? `TealPrint 規劃這個提案時，有 ${stepped.length} 件事要你決定。一題一題選，最後檢查再送出；送出後${now ? "依回答重新規劃，接著施工" : "依回答重新提案，再到左側「施工」批准"}。`
            : id
              ? "施工者在等你的回答；回答後施工繼續。"
              : "這些問題不屬於任何提案，回答後 TealPrint 照你的回答處理。"}
        </p>
      )}
      {stepped.length > 0 && (
        <QuestionSteps
          autoFocus
          questions={stepped}
          submitText={now ? "送出並施工" : "送出並重新提案"}
          submitHint={now ? "送出後依回答重新規劃，接著施工" : "送出後 TealPrint 依回答重新提案"}
          onSubmit={async (answers) => {
            answered.current = true;
            for (const x of answers) await client.answer(x.id, x.answer);
            // 「現在施作」 plans again by itself after the last answer.
            if (cs && !now && open.length === stepped.length) await client.replan(cs.id);
            await props.reload();
          }}
        />
      )}
      {asIs.map((q) => (
        <QuestionBox key={q.id} q={q} busy={busy} onAnswer={(ans) => answer(q.id, ans)} />
      ))}
      {error && <ErrorLine text={error} />}
    </div>
  );
}
