// Errors in words the user reads (U1 of the 2026-11-20 plan). Every place that
// shows an error goes through errorWords: what the core or the browser said
// becomes a sentence in Chinese with what to do; what this table does not know
// says 「發生錯誤」 and keeps the original as the detail. Pure, so it is tested.

export interface Explained {
  /** What happened and what to do, in Chinese. */
  text: string;
  /** What was really said, when the text is not it. */
  detail?: string;
  /** Calling the AI failed: 排錯 for the AI can look into it. */
  ai?: boolean;
}

interface Rule {
  test: RegExp;
  text: string | ((m: RegExpMatchArray) => string);
  ai?: boolean;
}

const PROGRAMS = ["Claude Code", "Codex", "Gemini CLI"];

const RULES: Rule[] = [
  // The AI (the core's llm errors; the codes are in SettingsPanel's failureText).
  {
    test: /not (signed|logged) in|not_logged_in|please run \/login/i,
    text: (m) => `${PROGRAMS.find((p) => m.input?.includes(p)) ?? "本機的 AI 程式"} 還沒登入（或登入過期了），和 API key 無關：登入就好。`,
    ai: true,
  },
  { test: /api key is invalid|invalid x-api-key|invalid api key|bad_key/i, text: "API key 無效或已被撤銷：到「設定」重新貼上。", ai: true },
  { test: /has no credit|credit balance|no_credit|insufficient.*(credit|quota)/i, text: "AI 服務的帳戶沒有額度：Claude 訂閱不包含 API 額度，要另外儲值。", ai: true },
  {
    // Claude Code's own words when it does not take a model's name.
    test: /issue with the selected model \(([^)]*)\)/i,
    text: (m) =>
      `Claude Code 不接受${m[1]?.trim() ? `模型「${m[1].trim()}」` : "它要用的模型"}：這一版 Claude Code 可能還不認得這個名稱，或你的帳戶不能用它。按「排錯」看修法：更新 Claude Code，或在狀態列的模型選單替 Claude Code 選一個模型。`,
    ai: true,
  },
  { test: /key may not use this model|forbidden/i, text: "這個 key 沒有權限使用這個模型（帳戶或工作區的設定）。", ai: true },
  { test: /model is not available to this account|no_model/i, text: "這個帳戶不能使用這個模型：換一個模型。", ai: true },
  { test: /rate.?limit|too many requests|\b429\b/i, text: "AI 服務暫時限制呼叫次數：稍後再試。", ai: true },
  { test: /overloaded|\b529\b/i, text: "AI 服務暫時忙碌：稍後再試，或換一個模型。", ai: true },
  { test: /needs an API key|no provider with an API key|need_key|not_configured/i, text: "還沒有設定 AI：到「設定」選一個模型並貼上 key，或登入 Claude Code。", ai: true },
  { test: /model declined|refused/i, text: "模型拒絕了這個需求：換個說法再試。", ai: true },
  { test: /Claude Code is not available/i, text: "找不到 Claude Code：先安裝它，或到「設定」改用其他服務。", ai: true },
  { test: /recording is too long/i, text: "錄音太長了：分成幾段再說。" },
  { test: /no audio/i, text: "沒有收到聲音：檢查麥克風。" },
  // Reaching the core.
  { test: /failed to fetch|networkerror|load failed|fetch failed|econnrefused|err_connection/i, text: "連不上 TealPrint 核心：它可能還在啟動或已經停止。稍等一下再試；一直這樣就重新開啟 TealPrint。" },
  { test: /aborted|aborterror/i, text: "已經取消。" },
  { test: /deadline exceeded|timed? ?out|timeout/i, text: "等太久沒有回應（逾時）：稍後再試。" },
  { test: /unknown project|project not found/i, text: "找不到這個專案：它可能已經從清單移除。" },
  { test: /event log failed verification/i, text: "這個專案的事件紀錄驗證失敗：紀錄可能被改動過。先不要繼續施工，用「排錯」或匯出紀錄查看。" },
  { test: /node not found/i, text: "找不到這個項目：它可能已經被移除。" },
  { test: /request body too large/i, text: "送出的內容太大了。" },
  { test: /not valid UTF-8/i, text: "送出的文字編碼不對（不是 UTF-8）。" },
  { test: /^conflict$|\b409\b/i, text: "別處剛改過同一份資料：重新整理後再做一次。" },
  { test: /^(stream )?401\b|unauthori[sz]ed/i, text: "TealPrint 核心不認得這個畫面的身分：重新開啟 TealPrint。" },
  { test: /^(stream )?403\b/i, text: "這個動作不被允許。" },
  { test: /^(stream )?404\b|not found/i, text: "找不到要的東西：它可能已經被移除或改名。" },
  { test: /^(stream )?50[234]\b/i, text: "TealPrint 核心暫時沒有回應：稍後再試。" },
  { test: /^(stream )?500\b|internal server error/i, text: "TealPrint 核心出錯了：再試一次；一直這樣就按「排錯」或重新開啟 TealPrint。" },
  { test: /unexpected (end of json|token)|is not valid json|invalid character/i, text: "收到的回應看不懂（格式不對）：再試一次。" },
];

/** Sentences that say calling the AI failed: 排錯 for the AI goes with them. */
export const AI_TEXTS = new Set<string>();

/** A sentence for what was said. Words already in Chinese are the core's own: they stay. */
export function explain(raw: string): Explained {
  const said = raw.replace(/^(Error|TypeError|DOMException):\s*/, "").trim();
  if (!said) return { text: "發生錯誤。" };
  if (/[㐀-鿿]/.test(said)) {
    // The core speaks Chinese; the AI's errors are still worth a 排錯.
    const rule = RULES.find((r) => r.ai && r.test.test(said));
    return rule ? { text: said, ai: true } : { text: said };
  }
  for (const r of RULES) {
    const m = said.match(r.test);
    if (m) {
      const text = typeof r.text === "string" ? r.text : r.text(m);
      if (r.ai) AI_TEXTS.add(text);
      return { text, detail: said, ai: r.ai };
    }
  }
  return { text: "發生錯誤。", detail: said };
}

const DETAIL = "（詳細：";

/**
 * What to show for an error, as one string: the sentence, and the original in
 * 「（詳細：…）」 when it says more. ErrorLine folds the detail away; anywhere
 * else it still reads well.
 */
export function errorWords(e: unknown): string {
  const raw = e instanceof Error ? e.message : typeof e === "string" ? e : String(e);
  const x = explain(raw);
  return x.detail && x.detail !== x.text ? `${x.text}${DETAIL}${x.detail}）` : x.text;
}

/** An errorWords string taken apart again: the sentence and its detail. */
export function splitError(s: string): { text: string; detail?: string; ai: boolean } {
  const at = s.lastIndexOf(DETAIL);
  const text = at > 0 && s.endsWith("）") ? s.slice(0, at) : s;
  const detail = at > 0 && s.endsWith("）") ? s.slice(at + DETAIL.length, -1) : undefined;
  return { text, detail, ai: AI_TEXTS.has(text) || explain(text).ai === true };
}
