import { useState } from "react";
import type { CoreClient, Review, ReviewAsk, ReviewItem } from "../api/client";
import { Expand } from "./Shut";
import { errorWords } from "./errors";

// 獨立驗證 (spec 35): a second reading of what a construction left, by someone who
// does not hear what the builder said about it. It costs tokens, so it runs when you
// press for it, and what it says is advice: accepting does not depend on it.

const VERDICT: Record<string, string> = {
  conformant: "符合",
  partial: "部分符合",
  divergent: "偏離",
  unknown: "看不出來",
};

const WEIGHT = ["divergent", "partial", "unknown", "conformant"];

const KIND: Record<string, string> = {
  new: "要成立",
  related: "相關",
  done: "完成條件",
};

/** How many of each it said, for what it was there to judge. */
export function reviewSummary(items: ReviewItem[]): string {
  const counted = items.filter((i) => i.kind !== "related" || i.verdict !== "unknown");
  const parts: string[] = [];
  for (const v of WEIGHT) {
    const n = counted.filter((i) => i.verdict === v).length;
    if (n > 0) parts.push(`${VERDICT[v]} ${n}`);
  }
  return parts.join(" · ") || "沒有可以判斷的項目";
}

function Item({ item }: { item: ReviewItem }) {
  return (
    <div className="review-item">
      <div className="review-item-head">
        <span className={"review-verdict " + item.verdict}>{VERDICT[item.verdict] ?? item.verdict}</span>
        <span className="review-kind">{KIND[item.kind] ?? item.kind}</span>
        <span className="review-text">{item.text}</span>
      </div>
      {item.why && <div className="review-why">{item.why}</div>}
      {(item.evidence ?? []).map((e, i) => (
        <div key={i} className="review-evidence">
          <span className="review-source">{e.source}</span>
          <code>{e.quote}</code>
        </div>
      ))}
    </div>
  );
}

export default function ReviewBox(props: { client: CoreClient; changeSet: string; review?: Review | null; checks?: string[]; onChanged?: () => void }) {
  const { client, changeSet, review } = props;
  const [ask, setAsk] = useState<ReviewAsk[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const checks = props.checks ?? [];

  const start = async (allow?: "once" | "skip") => {
    setBusy(true);
    setError(null);
    try {
      const r = await client.review(changeSet, allow);
      setAsk(r.ask ?? null);
      props.onChanged?.();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  const stop = async () => {
    setBusy(true);
    try {
      await client.stopReview(changeSet);
      props.onChanged?.();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const running = review?.status === "running";
  const items = review?.items ?? [];
  const quiet = items.filter((i) => i.kind === "related" && i.verdict === "unknown");
  // What needs looking at comes first.
  const said = items.filter((i) => !quiet.includes(i)).sort((a, b) => WEIGHT.indexOf(a.verdict) - WEIGHT.indexOf(b.verdict));
  const failedChecks = (review?.checks ?? []).filter((c) => c.ran && !c.ok).length;

  return (
    <div className="review-box">
      <div className="review-head">
        <span className="review-title">獨立驗證</span>
        <span className="review-actions">
          {running ? (
            <button disabled={busy} onClick={stop}>
              停止
            </button>
          ) : (
            !ask && (
              <button disabled={busy} onClick={() => start()} title="會花一次模型額度">
                {review ? "再驗證一次" : "獨立驗證"}
              </button>
            )
          )}
        </span>
      </div>
      {review?.status === "done" && <div className="review-summary">{reviewSummary(items)}</div>}
      {running && <div className="hint">{review?.stage === "reading" ? "AI 正在讀改動" : "正在跑規劃時定下的檢查"}</div>}
      {!review && !ask && (
        <div className="hint">
          另一個 AI 只看規劃時固定的文句、實際改動和檢查輸出，不看施工者怎麼說。結果只是參考，不會擋你接受。
          {checks.length > 0 ? ` 會在結果的複本裡跑：${checks.join("、")}` : " 規劃時沒有定下要跑的檢查，它只讀改動。"}
        </div>
      )}
      {ask && (
        <div className="verify-ask">
          <div>這些檢查要你允許才會執行，都在結果的複本裡跑，不動專案：</div>
          {ask.map((c) => (
            <div key={c.command}>
              <code>{c.command}</code>（{c.reason}）
            </div>
          ))}
          <div className="row">
            <button disabled={busy} className="primary" onClick={() => start("once")}>
              允許這一次
            </button>
            <button disabled={busy} onClick={() => start("skip")}>
              不跑這些，只讀改動
            </button>
            <button disabled={busy} onClick={() => setAsk(null)}>
              先不要
            </button>
          </div>
        </div>
      )}
      {error && <div className="warn-box">{error}</div>}
      {review?.status === "failed" && <div className="warn-box">沒有跑完：{review.error}</div>}
      {failedChecks > 0 && <div className="review-note divergent">有 {failedChecks} 個檢查沒有通過。</div>}
      {(review?.testsChanged ?? []).length > 0 && (
        <div className="review-note">施工者也改了這些測試，通過不算完全獨立的證據：{review!.testsChanged!.join("、")}</div>
      )}
      {said.map((item, i) => (
        <Item key={i} item={item} />
      ))}
      {quiet.length > 0 && <div className="hint">另外 {quiet.length} 句相關的文句，沒有看到這次改動影響它們。</div>}
      {(review?.relatedLeftOut ?? 0) > 0 && <div className="hint">還有 {review!.relatedLeftOut} 句相關的文句太多沒有問。</div>}
      {(review?.unexplained ?? []).length > 0 && (
        <div className="review-note">
          沒有任何項目需要的改動：
          {review!.unexplained!.map((u) => (
            <div key={u.file + u.what}>
              <span className="review-source">{u.file}</span> {u.what}
            </div>
          ))}
        </div>
      )}
      {(review?.notShown ?? []).length > 0 && <div className="review-note">這些檔案太大或是二進位，它沒有讀到：{review!.notShown!.join("、")}</div>}
      {(review?.dropped ?? 0) > 0 && <div className="hint">它引用了 {review!.dropped} 段改動裡找不到的內容，已經丟掉。</div>}
      {(review?.checks ?? []).length > 0 && (
        <Expand className="review-checks" summary={`檢查 ${review!.checks!.length} 個`}>
          {review!.checks!.map((c) => (
            <div key={c.command} className="review-check">
              <code>{c.command}</code>
              <span className={c.ran && !c.ok ? "review-verdict divergent" : "hint"}>{!c.ran ? `沒有跑：${c.reason}` : c.ok ? "通過" : `沒有通過（exit ${c.exit}）`}</span>
              {c.ran && c.output && <pre className="verify-output">{c.output}</pre>}
            </div>
          ))}
        </Expand>
      )}
      {review?.model && review.status === "done" && <div className="hint">由 {review.model} 判斷</div>}
    </div>
  );
}
