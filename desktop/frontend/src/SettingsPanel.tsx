import { useEffect, useState } from "react";
import { Browser } from "@wailsio/runtime";
import type { CoreSession, LLMService, LLMSettings, ProviderView } from "./api/client";

/** Says in the user's words what went wrong and what to do (codes come from the core). */
export function failureText(code: string | undefined, error: string, service?: LLMService): string {
  switch (code) {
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
};

const TASK_TEXT: Record<string, string> = {
  plan: "需求變成提案",
  build: "施工（寫程式）",
  memory: "記憶整理",
  terms: "名詞判斷",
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

export default function SettingsPanel({ session }: { session: CoreSession }) {
  const [settings, setSettings] = useState<LLMSettings | null>(null);
  const [draft, setDraft] = useState<Draft>(EMPTY);
  const [error, setError] = useState<string | null>(null);
  const [tests, setTests] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [pick, setPick] = useState<string>("");
  const [key, setKey] = useState("");
  const [result, setResult] = useState<{ ok: boolean; text: string; billing?: string } | null>(null);
  const [advanced, setAdvanced] = useState(false);

  useEffect(() => {
    session.llmSettings().then(setSettings).catch((e) => setError(String(e)));
  }, [session]);

  const run = async (fn: () => Promise<LLMSettings>) => {
    setBusy(true);
    setError(null);
    try {
      setSettings(await fn());
    } catch (e) {
      setError(String(e));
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
    });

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
  const currentPreset = settings.presets.find((p) => p.service === current?.name && p.model === current?.model);
  const chosen = settings.presets.find((p) => p.id === (pick || currentPreset?.id)) ?? settings.presets[0];
  const service = settings.services.find((s) => s.name === chosen.service)!;
  const hasKey = settings.providers.some((p) => p.name === service.name && p.hasKey);

  // Save the choice, then send a tiny test request so problems show up here, not mid-work.
  const use = async () => {
    setBusy(true);
    setError(null);
    setResult({ ok: true, text: "儲存並測試中…" });
    try {
      setSettings(await session.usePreset(chosen.id, key.trim()));
      setKey("");
      const r = await session.testProvider(service.name);
      setResult(
        r.ok
          ? { ok: true, text: `可以使用：${chosen.label}` }
          : { ok: false, text: failureText(r.code, r.error ?? "", service), billing: r.code === "no_credit" ? service.billingURL : undefined },
      );
    } catch (e) {
      setResult(null);
      setError(String(e).includes("needs an API key") ? `請貼上 ${service.label} 的 API key` : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="detail settings">
      <h2>AI 模型與 API key</h2>
      <p className="hint">key 只存在這台電腦（用 Windows 加密），不會出現在紀錄裡，也不會再顯示出來。</p>
      {error && <div className="error">{error}</div>}

      <p>
        目前使用：<b>{currentPreset ? `${currentPreset.label}（${settings.services.find((s) => s.name === currentPreset.service)?.label}）` : current ? `${current.name} · ${current.model || "預設模型"}` : "還沒有設定"}</b>
      </p>

      <h3>選一個模型</h3>
      {settings.services.map((svc) => (
        <div key={svc.name} className="preset-group">
          <div className="hint">{svc.label}</div>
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
          {service.label} 的 API key
          <input
            type="password"
            autoComplete="off"
            value={key}
            placeholder={hasKey ? "已儲存，留空表示不變" : "貼上 API key"}
            onChange={(e) => setKey(e.target.value)}
          />
        </label>
        <div className="row">
          <button onClick={use} disabled={busy || (!hasKey && !key.trim())}>
            使用這個模型
          </button>
          <button className="link" onClick={() => open(service.keyURL)}>
            取得 key
          </button>
        </div>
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
                onChange={() => run(() => session.setDefaultProvider(p.name))}
              />{" "}
              <b>{p.name}</b>
            </label>
            <span className="state">{p.hasKey ? "key 已設定" : "沒有 key"}</span>
            <div className="hint">
              {KIND_TEXT[p.kind] ?? p.kind} · {p.model || "預設模型"}
              {p.baseURL ? ` · ${p.baseURL}` : ""}
            </div>
            <div className="row">
              <button onClick={() => test(p.name)} disabled={!p.hasKey}>測試</button>
              <button onClick={() => edit(p)}>修改</button>
              <button onClick={() => run(() => session.deleteProvider(p.name))}>刪除</button>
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
    </div>
  );
}
