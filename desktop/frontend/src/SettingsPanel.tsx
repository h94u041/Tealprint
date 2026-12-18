import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import { viaClaudeCode, type CoreSession, type CoreSettings, type LLMService, type LLMSettings, type ProviderView } from "./api/client";
import Trouble from "./workbench/Trouble";
import { troubleLit } from "./workbench/troubleview";
import { errorWords } from "./workbench/errors";
import { notify } from "./workbench/noticestore";
import { pressed } from "./workbench/useAction";
import ErrorLine from "./workbench/ErrorLine";

/** Says in the user's words what went wrong and what to do (codes come from the core). */
export function failureText(code: string | undefined, error: string, service?: LLMService): string {
  switch (code) {
    case "not_logged_in": {
      // A program on this computer calls the AI for you; it is not signed in.
      const program = ["Claude Code", "Codex", "Gemini CLI"].find((p) => error.includes(p)) ?? "本機的 AI 程式";
      return `${program} 還沒登入（或登入過期了），和 API key 無關。按「排錯」可以直接登入。`;
    }
    case "no_credit":
      return `key 有效，但${service?.label ?? "這個服務"}的帳戶沒有額度。Claude 訂閱（Pro/Max）不包含 API 額度，要另外儲值。`;
    case "bad_key":
      return "API key 無效或已被撤銷，請重新貼上。";
    case "forbidden":
      return "這個 key 沒有權限使用這個模型（帳戶或工作區設定）。";
    case "no_model":
      return "這個帳戶不能使用這個模型，請換一個。";
    case "rate_limited":
      return "請求太頻繁，稍後再試。";
    case "overloaded":
      return "服務暫時過載，稍後再試或換一個模型。";
    case "not_configured":
    case "need_key":
      return "還沒有設定 API key：到「設定」分頁選一個模型並貼上 key。";
    case "refused":
      return "模型拒絕了這個需求，請換個說法再試。";
  }
  return error;
}

function open(url: string) {
  Browser.OpenURL(url).catch(() => window.open(url, "_blank"));
}

// AI model and API key settings (spec 11). Keys are write-only: the core only
// ever says whether one is set.

const KIND_TEXT: Record<string, string> = {
  anthropic: "Claude（Anthropic）",
  "openai-compatible": "OpenAI 相容（OpenRouter、Ollama…）",
  "gemini-cli": "Gemini CLI（本機）",
};

const TASK_TEXT: Record<string, string> = {
  plan: "需求變成提案",
  build: "施工（寫程式）",
  chat: "對話（積木、專案；沒設定就跟規劃一樣）",
  memory: "記憶整理",
  terms: "名詞判斷",
  understand: "讀懂專案",
  verify: "驗證失敗判斷",
  transcribe: "語音輸入（F9）",
};

interface Draft {
  name: string;
  kind: string;
  baseURL: string;
  model: string;
  apiKey: string;
  editing: boolean;
}

const EMPTY: Draft = { name: "claude", kind: "anthropic", baseURL: "", model: "", apiKey: "", editing: false };

export default function SettingsPanel({ session, troubleAt }: { session: CoreSession; /** Asked to look into calling the AI right away. */ troubleAt?: number }) {
  const [settings, setSettings] = useState<LLMSettings | null>(null);
  const [draft, setDraft] = useState<Draft>(EMPTY);
  const [error, setError] = useState<string | null>(null);
  const [tests, setTests] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [pick, setPick] = useState<string>("");
  const [key, setKey] = useState("");
  const [result, setResult] = useState<{ ok: boolean; text: string; billing?: string } | null>(null);
  const [advanced, setAdvanced] = useState(false);
  const [core, setCore] = useState<CoreSettings | null>(null);

  useEffect(() => {
    session.llmSettings().then(setSettings).catch((e) => setError(errorWords(e)));
    session.coreSettings().then(setCore).catch(() => setCore(null));
  }, [session]);

  const setResident = (resident: boolean) =>
    session
      .putCoreSettings({ ...core, resident })
      .then(setCore)
      .catch((e) => setError(errorWords(e)));

  // U4: the button pressed says 處理中 at once; done, the corner says what changed.
  const run = async (fn: () => Promise<LLMSettings>, ok?: string) => {
    setBusy(true);
    setError(null);
    try {
      setSettings(await pressed(fn));
      if (ok) notify({ tone: "ok", text: ok });
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const save = () =>
    run(async () => {
      const body: { kind: string; baseURL: string; model: string; apiKey?: string } = {
        kind: draft.kind,
        baseURL: draft.kind === "openai-compatible" ? draft.baseURL : "",
        model: draft.model,
      };
      if (draft.apiKey || !draft.editing) body.apiKey = draft.apiKey; // editing + empty: keep the stored key
      const next = await session.putProvider(draft.name.trim(), body);
      setDraft(EMPTY);
      return next;
    }, `已儲存「${draft.name.trim()}」。`);

  const edit = (p: ProviderView) =>
    setDraft({ name: p.name, kind: p.kind, baseURL: p.baseURL ?? "", model: p.model ?? "", apiKey: "", editing: true });

  const test = async (name: string) => {
    setTests((t) => ({ ...t, [name]: "測試中…" }));
    try {
      const r = await session.testProvider(name);
      setTests((t) => ({ ...t, [name]: r.ok ? `可以使用（${r.model}）` : failureText(r.code, r.error ?? "", settings?.services.find((s) => s.name === name)) }));
    } catch (e) {
      setTests((t) => ({ ...t, [name]: `失敗：${e}` }));
    }
  };

  if (!settings) return <div className="loading">{error ?? "載入設定…"}</div>;

  const current = settings.providers.find((p) => p.name === settings.default);
  const currentPreset = settings.presets.find((p) => p.service === current?.service && p.model === current?.model);
  const chosen = settings.presets.find((p) => p.id === (pick || currentPreset?.id)) ?? settings.presets[0];
  const service = settings.services.find((s) => s.name === chosen.service)!;
  // A provider added by hand for the same service counts: its key is reused.
  const standing = settings.providers.find((p) => p.service === service.name);
  const hasKey = !!standing?.hasKey || standing?.auth === "claude_login";
  const anthropic = service.kind === "anthropic";

  // The local Claude Code login: no key; every call goes through Claude Code.
  const useLogin = async () => {
    setBusy(true);
    setError(null);
    setResult({ ok: true, text: "儲存並測試中（會開一次 Claude Code）…" });
    try {
      const name = standing?.name ?? service.name;
      await session.putProvider(name, { kind: service.kind, baseURL: service.baseURL ?? "", model: chosen.model, auth: "claude_login" });
      setSettings(await session.setDefaultProvider(name));
      const r = await session.testProvider(name);
      setResult(r.ok ? { ok: true, text: "可以使用：本機 Claude Code 的登入（你的訂閱）" } : { ok: false, text: failureText(r.code, r.error ?? "", service) });
    } catch (e) {
      setResult(null);
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };
  // Back to the stored API key.
  const useAPIKey = () =>
    run(() => session.putProvider(standing!.name, { kind: service.kind, baseURL: service.baseURL ?? "", model: chosen.model, auth: "api_key" }), "已改用 API 金鑰。");

  // Save the choice, then send a tiny test request so problems show up here, not mid-work.
  const use = async () => {
    setBusy(true);
    setError(null);
    setResult({ ok: true, text: "儲存並測試中…" });
    try {
      const next = await session.usePreset(chosen.id, key.trim());
      setSettings(next);
      setKey("");
      const r = await session.testProvider(next.providers.find((p) => p.service === service.name)?.name ?? service.name);
      setResult(
        r.ok
          ? { ok: true, text: `可以使用：${chosen.label}` }
          : { ok: false, text: failureText(r.code, r.error ?? "", service), billing: r.code === "no_credit" ? service.billingURL : undefined },
      );
    } catch (e) {
      setResult(null);
      setError(errorWords(e).includes("needs an API key") ? `請貼上 ${service.label} 的 API key` : errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="detail settings">
      <h2>AI 模型與 API key</h2>
      <p className="hint">key 只存在這台電腦（用 Windows 加密），不會出現在紀錄裡，也不會再顯示出來。</p>
      {error && <ErrorLine text={error} />}

      <p>
        目前使用：
        <b>
          {viaClaudeCode(current)
            ? `Claude 訂閱，經由本機 Claude Code 代勞（${current?.auth === "claude_login" ? "Claude Code 的登入" : "訂閱 token"}；模型用 Claude Code 自己的預設）`
            : currentPreset
              ? `${currentPreset.label}（${settings.services.find((s) => s.name === currentPreset.service)?.label}）`
              : current
                ? `${current.name} · ${current.model || "預設模型"}`
                : "還沒有設定"}
        </b>
      </p>
      <Trouble
        kind="ai"
        lit={troubleLit({ kind: "ai", failed: result?.ok === false || Object.values(tests).some((t) => !t.startsWith("可以使用")) })}
        title="查呼叫 AI 需要的東西：用哪個服務、本機程式裝了沒、登入了沒、連不連得到。不會送東西給 AI，也不花錢。"
        autoAt={troubleAt}
      />
      {viaClaudeCode(current) && (
        <p className="hint">訂閱不直接呼叫 API：規劃、文檔、積木對話、施工都由本機的 Claude Code 代勞，它只能用 TealPrint 給的工具，照 TealPrint 的規則執行。每個積木、專案各有一段對話，在積木與施工流程裡看得到，也能在 Claude Code 的 /resume 接續。</p>
      )}

      <h3>選一個模型</h3>
      {settings.services.map((svc) => (
        <div key={svc.name} className="preset-group">
          <div className="hint">
            {svc.label}
            {svc.kind === "anthropic" && viaClaudeCode(current) && "（經由 Claude Code 代勞時用 Claude Code 自己的預設模型，這裡的選擇不影響）"}
          </div>
          {settings.presets
            .filter((p) => p.service === svc.name)
            .map((p) => (
              <label key={p.id} className={`preset ${chosen.id === p.id ? "on" : ""}`}>
                <input type="radio" name="preset" checked={chosen.id === p.id} onChange={() => (setPick(p.id), setResult(null))} />
                <b>{p.label}</b> <span className="hint">{p.note}</span>
              </label>
            ))}
        </div>
      ))}
      <div className="form">
        <label>
          {anthropic ? `${service.label} 的 API key 或訂閱 token` : `${service.label} 的 API key`}
          <input
            type="password"
            autoComplete="off"
            value={key}
            placeholder={hasKey ? "已儲存，留空表示不變" : anthropic ? "貼上 API key 或訂閱 token" : "貼上 API key"}
            onChange={(e) => setKey(e.target.value)}
          />
        </label>
        {anthropic && (
          <p className="hint">
            API key 用 API 額度計費（和 Claude 訂閱分開）。有 Claude 訂閱的話，貼上 <code>claude setup-token</code> 產生的訂閱 token（sk-ant-oat…），或直接用本機 Claude Code 的登入：TealPrint 會改請 Claude Code 代勞。
          </p>
        )}
        <div className="row">
          <button onClick={use} disabled={busy || (!hasKey && !key.trim())}>
            使用這個模型
          </button>
          <button className="link" onClick={() => open(service.keyURL)}>
            取得 key
          </button>
        </div>
        {anthropic && (
          <div className="row">
            <button onClick={useLogin} disabled={busy || standing?.auth === "claude_login"}>
              用本機 Claude Code 的登入（不貼 key）
            </button>
            {viaClaudeCode(standing) && standing?.hasKey && standing.auth === "claude_login" && (
              <button className="link" onClick={useAPIKey} disabled={busy}>
                改回用已存的 key
              </button>
            )}
          </div>
        )}
        {result && (
          <div className={result.ok ? "hint" : "warn-box"}>
            {result.text}
            {result.billing && (
              <button className="link" onClick={() => open(result.billing!)}>
                前往儲值
              </button>
            )}
          </div>
        )}
      </div>

      <button className="link" onClick={() => setAdvanced((v) => !v)}>
        {advanced ? "收起進階設定" : "進階設定（自訂服務、各項工作用不同模型）"}
      </button>
      {advanced && (
      <>
      <h3>已設定的 provider</h3>
      {settings.providers.length === 0 && <p className="hint">還沒有。在下面新增一個 Claude API key 或 OpenRouter。</p>}
      <ul className="providers">
        {settings.providers.map((p) => (
          <li key={p.name}>
            <label>
              <input
                type="radio"
                name="default"
                checked={settings.default === p.name}
                onChange={() => run(() => session.setDefaultProvider(p.name), `已把預設改成「${p.name}」。`)}
              />{" "}
              <b>{p.name}</b>
            </label>
            <span className="state">{p.auth === "claude_login" ? "本機 Claude Code 登入" : p.kind === "gemini-cli" ? "本機 Gemini CLI 登入" : p.auth === "local" ? "本地模型，不用 key" : p.auth === "subscription" ? "訂閱 token 已設定" : p.hasKey ? "key 已設定" : "沒有 key"}</span>
            <div className="hint">
              {KIND_TEXT[p.kind] ?? p.kind} · {p.model || "預設模型"}
              {p.baseURL ? ` · ${p.baseURL}` : ""}
            </div>
            <div className="row">
              <button onClick={() => test(p.name)} disabled={!p.hasKey && p.auth !== "claude_login" && p.auth !== "local" && p.kind !== "gemini-cli"}>測試</button>
              <button onClick={() => edit(p)}>修改</button>
              <button onClick={() => run(() => session.deleteProvider(p.name), `已刪除「${p.name}」。`)}>刪除</button>
              {tests[p.name] && <span className="hint">{tests[p.name]}</span>}
            </div>
          </li>
        ))}
      </ul>
      <p className="hint">選中的是預設 provider；測試會送出一個很短的請求，花費極少的 token。</p>

      <h3>{draft.editing ? `修改 ${draft.name}` : "新增 provider"}</h3>
      <div className="form">
        <label>
          類型
          <select
            value={draft.kind}
            disabled={draft.editing}
            onChange={(e) =>
              setDraft({
                ...draft,
                kind: e.target.value,
                name: e.target.value === "anthropic" ? "claude" : "openrouter",
                baseURL: e.target.value === "openai-compatible" ? "https://openrouter.ai/api/v1" : "",
              })
            }
          >
            {settings.kinds.map((k) => (
              <option key={k} value={k}>
                {KIND_TEXT[k] ?? k}
              </option>
            ))}
          </select>
        </label>
        <label>
          名稱
          <input value={draft.name} disabled={draft.editing} onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
        </label>
        {draft.kind === "openai-compatible" && (
          <label>
            Base URL
            <input value={draft.baseURL} onChange={(e) => setDraft({ ...draft, baseURL: e.target.value })} />
          </label>
        )}
        <label>
          模型
          <input
            value={draft.model}
            placeholder={draft.kind === "anthropic" ? "claude-opus-5-5（預設）" : "例如 anthropic/claude-opus-5-5"}
            onChange={(e) => setDraft({ ...draft, model: e.target.value })}
          />
        </label>
        <label>
          API key
          <input
            type="password"
            autoComplete="off"
            value={draft.apiKey}
            placeholder={draft.editing ? "已設定，留空表示不變" : ""}
            onChange={(e) => setDraft({ ...draft, apiKey: e.target.value })}
          />
        </label>
        <div className="row">
          <button onClick={save} disabled={busy || !draft.name.trim() || (!draft.editing && !draft.apiKey)}>
            {draft.editing ? "儲存" : "新增"}
          </button>
          {draft.editing && <button onClick={() => setDraft(EMPTY)}>取消</button>}
        </div>
      </div>

      <h3>各項工作用哪個模型</h3>
      <ul className="routes">
        {settings.tasks.map((task) => {
          const route = settings.routes[task];
          return (
            <li key={task}>
              <span>{TASK_TEXT[task] ?? task}</span>
              <select
                value={route?.provider ?? ""}
                onChange={(e) => run(() => session.setRoute(task, { provider: e.target.value, model: route?.model ?? "" }))}
              >
                <option value="">預設 provider</option>
                {settings.providers.map((p) => (
                  <option key={p.name} value={p.name}>
                    {p.name}
                  </option>
                ))}
              </select>
              {route?.provider && (
                <input
                  defaultValue={route.model ?? ""}
                  placeholder="模型（留空用 provider 的設定）"
                  onBlur={(e) => run(() => session.setRoute(task, { provider: route.provider, model: e.target.value }))}
                />
              )}
            </li>
          );
        })}
      </ul>
      </>
      )}

      {core && (
        <>
          <h2>關閉視窗之後</h2>
          <label className="check">
            <input type="checkbox" checked={core.resident} onChange={(e) => setResident(e.target.checked)} />
            常駐：關掉視窗後，TealPrint 留在系統匣
          </label>
          <p className="hint">
            {core.resident
              ? "關掉視窗後，核心留在系統匣：施工完成等你確認、施工失敗或停下時會通知你。點系統匣圖示可以再打開，右鍵選「結束」就會結束（有施工在跑時，等它完成）。"
              : "關掉視窗後，TealPrint 會在施工完成後才結束，不會把施工做到一半丟下。"}
          </p>
        </>
      )}
    </div>
  );
}
