import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import type { CoreSession, LLMRoute, LLMSettings, ModelLogin, ProviderView } from "../api/client";
import { openURL } from "./AgentCommands";
import { composing } from "./ime";
import { IconCheck, IconClose } from "./Icons";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// The model picker (W8, item 1), as other harnesses have it: one search box,
// the models used last first, then every model grouped by the service it goes
// through. It sets what one kind of work uses — 規劃, 施工, 對話 — or all of
// them at once, and saved 組合 switch every kind at once. It sits in the
// status bar (showing what is in use) and beside the input boxes, and /model
// in a box opens it.

type AddKind = "openai" | "local" | "claude" | "gemini-cli" | "gemini";

const ADD: {
  key: AddKind;
  label: string;
  text: string;
  base?: string;
  model?: string;
  key_?: boolean;
}[] = [
  {
    key: "openai",
    label: "OpenAI 格式",
    text: "任何 OpenAI 相容的服務：網址、key、模型名稱",
    base: "https://api.openai.com/v1",
    key_: true,
  },
  {
    key: "local",
    label: "本地模型",
    text: "這台電腦上的 Ollama 或 LM Studio，不用 key",
    base: "http://localhost:11434/v1",
    model: "qwen3",
  },
  {
    key: "claude",
    label: "Claude Code",
    text: "用本機 Claude Code 的登入（訂閱）",
  },
  {
    key: "gemini-cli",
    label: "Gemini CLI",
    text: "用本機 gemini 指令的登入；只能規劃與回答，施工仍用原本的模型",
  },
  {
    key: "gemini",
    label: "Gemini API key",
    text: "Google AI Studio 的 key",
    base: "https://generativelanguage.googleapis.com/v1beta/openai",
    model: "gemini-2.5-flash",
    key_: true,
  },
];

/** Said on window when the models change, and to ask the app to open the settings. */
export const MODELS_CHANGED = "tealprint:models";
export const OPEN_SETTINGS = "tealprint:settings";

/** The kinds of work a model is chosen for; "all" sets every one. */
export type Purpose = "all" | "plan" | "build" | "chat";
const PURPOSES: { key: Purpose; label: string; text: string }[] = [
  { key: "all", label: "全部", text: "規劃、施工、對話與其他工作都用它" },
  { key: "plan", label: "規劃", text: "需求變成提案、文檔" },
  { key: "build", label: "施工", text: "寫程式" },
  { key: "chat", label: "對話", text: "跟積木或專案說話" },
];

/** The words for a provider: its model and how it is reached. */
export function providerLabel(p: ProviderView, s: LLMSettings): string {
  const preset = s.presets.find((x) => x.service === p.name && x.model === p.model);
  if (p.auth === "claude_login" || p.auth === "subscription") return "Claude Code（本機登入）";
  if (p.kind === "gemini-cli") return `Gemini CLI${p.model ? `：${p.model}` : ""}`;
  if (p.auth === "local") return `本地：${p.model ?? p.name}`;
  return preset?.label ?? (p.model ? `${p.model}（${p.name}）` : p.name);
}

const usable = (p: ProviderView) => p.hasKey || p.auth === "claude_login" || p.auth === "local" || p.kind === "gemini-cli";
const viaClaude = (p: ProviderView) => p.auth === "claude_login" || p.auth === "subscription";

/** One model to choose: a provider and the model on it ("" its own). */
interface Choice {
  provider: string;
  model: string;
  label: string;
  note: string;
}

/** Every model the usable providers can run, grouped by provider. */
function choices(s: LLMSettings): { provider: ProviderView; group: string; items: Choice[] }[] {
  return s.providers.filter(usable).map((p) => {
    const items: Choice[] = [
      {
        provider: p.name,
        model: "",
        label: p.model ? modelLabel(s, p.model) : "預設模型",
        note: p.model ? "這個服務設定的模型" : "服務自己的預設",
      },
    ];
    // The presets of the service it stands for; Claude Code runs the Claude models.
    const service = viaClaude(p) ? "anthropic" : p.service;
    for (const pr of s.presets) {
      if (pr.service !== service || pr.model === p.model) continue;
      items.push({
        provider: p.name,
        model: pr.model,
        label: pr.label,
        note: pr.note,
      });
    }
    // Models routed by hand that are not presets.
    for (const r of [...Object.values(s.routes), ...Object.values(s.combos ?? {}).flatMap((c) => Object.values(c))]) {
      if (r.provider === p.name && r.model && !items.some((i) => i.model === r.model))
        items.push({
          provider: p.name,
          model: r.model,
          label: modelLabel(s, r.model),
          note: "用過的",
        });
    }
    const svc = !viaClaude(p) && s.services.find((x) => x.name === p.service);
    return { provider: p, group: svc ? svc.label : providerLabel(p, s), items };
  });
}

function modelLabel(s: LLMSettings, model: string): string {
  return s.presets.find((p) => p.model === model)?.label ?? model;
}

/** What a kind of work uses now; 對話 goes where 規劃 goes until it has its own. */
export function routeOf(s: LLMSettings, purpose: Exclude<Purpose, "all">): LLMRoute | undefined {
  const r = s.routes[purpose] ?? (purpose === "chat" ? s.routes.plan : undefined);
  if (r?.provider) return r;
  return s.default ? { provider: s.default } : undefined;
}

/** The words for a route: the model, else the provider. */
function routeLabel(s: LLMSettings, r?: LLMRoute): string {
  if (!r) return "還沒設定";
  const p = s.providers.find((x) => x.name === r.provider);
  if (r.model) return modelLabel(s, r.model);
  return p ? (p.model ? modelLabel(s, p.model) : providerLabel(p, s)) : r.provider;
}

const same = (a: LLMRoute | undefined, c: Choice) => !!a && a.provider === c.provider && (a.model ?? "") === c.model;

// The models chosen last, for this viewer (a convenience: lost is fine).
const RECENT = "tealprint.models.recent";
function recentList(): { provider: string; model: string }[] {
  try {
    return JSON.parse(localStorage.getItem(RECENT) ?? "[]");
  } catch {
    return [];
  }
}
function remember(c: Choice) {
  try {
    const list = [{ provider: c.provider, model: c.model }, ...recentList().filter((r) => r.provider !== c.provider || r.model !== c.model)].slice(0, 5);
    localStorage.setItem(RECENT, JSON.stringify(list));
  } catch {
    /* no storage: no recent list */
  }
}

export default function ModelMenu(props: {
  session: CoreSession;
  version?: unknown;
  /** Opens the settings; without it the app is asked to (tealprint:settings). */
  onSettings?: () => void;
  onChanged?: () => void;
  /** What it sets when opened ("all" in the status bar). */
  purpose?: Purpose;
  /** Beside an input box: a small button. */
  compact?: boolean;
  /** Opens it with a search, each time n changes (from /model). */
  openWith?: { n: number; query: string };
}) {
  const { session, version, onSettings, onChanged } = props;
  const [s, setS] = useState<LLMSettings | null>(null);
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState<DOMRect | null>(null);
  const [purpose, setPurpose] = useState<Purpose>(props.purpose ?? "all");
  const [query, setQuery] = useState("");
  const [cursor, setCursor] = useState(0);
  const [adding, setAdding] = useState<AddKind | null>(null);
  const [form, setForm] = useState({ base: "", key: "", model: "" });
  const [comboName, setComboName] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const box = useRef<HTMLSpanElement>(null);
  const popRef = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    session
      .llmSettings()
      .then(setS)
      .catch(() => {});
  }, [session, version]);
  // Every picker shows the same: one that changes something tells the others.
  useEffect(() => {
    const again = () =>
      session
        .llmSettings()
        .then(setS)
        .catch(() => {});
    window.addEventListener(MODELS_CHANGED, again);
    return () => window.removeEventListener(MODELS_CHANGED, again);
  }, [session]);
  const show = (q = "") => {
    if (button.current) setAt(button.current.getBoundingClientRect());
    setPurpose(props.purpose ?? "all");
    setQuery(q);
    setCursor(0);
    setAdding(null);
    setComboName(null);
    setError(null);
    setOpen(true);
    session
      .llmSettings()
      .then(setS)
      .catch(() => {});
  };
  useEffect(() => {
    if (props.openWith && props.openWith.n > 0) show(props.openWith.query);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.openWith?.n]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => !box.current?.contains(e.target as Node) && !popRef.current?.contains(e.target as Node) && setOpen(false);
    window.addEventListener("mousedown", close);
    return () => window.removeEventListener("mousedown", close);
  }, [open]);

  const groups = useMemo(() => (s ? choices(s) : []), [s]);
  const q = query.trim().toLowerCase();
  const match = (c: Choice, group: string) => !q || `${c.label} ${c.model} ${c.provider} ${group} ${c.note}`.toLowerCase().includes(q);
  const shown = groups.map((g) => ({ ...g, items: g.items.filter((c) => match(c, g.group)) })).filter((g) => g.items.length > 0);
  const recent = recentList()
    .map((r) => groups.flatMap((g) => g.items).find((c) => c.provider === r.provider && c.model === r.model))
    .filter((c): c is Choice => !!c && match(c, ""));
  // The order the arrow keys walk: recent first, then each group.
  const flat = [...recent, ...shown.flatMap((g) => g.items)];

  const current = (p: Purpose) => (s ? (p === "all" ? routeOf(s, "build") : routeOf(s, p)) : undefined);
  const plan = s ? routeLabel(s, routeOf(s, "plan")) : "";
  const build = s ? routeLabel(s, routeOf(s, "build")) : "";
  const chat = s ? routeLabel(s, routeOf(s, "chat")) : "";
  const label = !s
    ? "模型"
    : props.compact
      ? routeLabel(s, current(props.purpose ?? "plan"))
      : plan === build && build === chat
        ? build
        : `施工 ${build} · 規劃 ${plan}${chat !== plan ? ` · 對話 ${chat}` : ""}`;

  const act = async (f: () => Promise<LLMSettings>) => {
    setBusy(true);
    setError(null);
    try {
      setS(await f());
      onChanged?.();
      window.dispatchEvent(new Event(MODELS_CHANGED));
      return true;
    } catch (e) {
      setError(errorWords(e));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const providerOf = (name: string) => s?.providers.find((p) => p.name === name);
  // The Gemini CLI cannot build: it plans and talks, construction keeps its model.
  const cannot = (c: Choice, p: Purpose) => p === "build" && providerOf(c.provider)?.kind === "gemini-cli";
  const choose = (c: Choice, p: Purpose = purpose) => {
    if (cannot(c, p)) return setError("Gemini CLI 不能施工：施工請選別的模型");
    const route = { provider: c.provider, model: c.model || undefined };
    return act(async () => {
      if (p !== "all") return session.setRoute(p, route);
      let next = await session.setDefaultProvider(c.provider);
      for (const task of ["plan", "chat", "build"] as const) {
        if (cannot(c, task)) continue;
        next = await session.setRoute(task, route);
      }
      return next;
    }).then((ok) => {
      if (!ok) return;
      remember(c);
      setOpen(false);
    });
  };

  const startAdd = (k: AddKind) => {
    const a = ADD.find((x) => x.key === k)!;
    setAdding(k);
    setForm({ base: a.base ?? "", key: "", model: a.model ?? "" });
    setError(null);
  };
  const save = async () => {
    if (!s || !adding) return;
    const taken = new Set(s.providers.map((p) => p.name));
    const name = (stem: string) => {
      if (!taken.has(stem)) return stem;
      for (let i = 2; ; i++) if (!taken.has(`${stem}-${i}`)) return `${stem}-${i}`;
    };
    const m = form.model.trim();
    const slug = m
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, "-")
      .replace(/^-+|-+$/g, "");
    let p: {
      name: string;
      body: {
        kind: string;
        baseURL: string;
        model: string;
        apiKey?: string;
        auth?: string;
      };
    };
    switch (adding) {
      case "openai":
        p = {
          name: name(slug || "openai-format"),
          body: {
            kind: "openai-compatible",
            baseURL: form.base.trim(),
            model: m,
            apiKey: form.key.trim(),
          },
        };
        break;
      case "local":
        p = {
          name: name(`local-${slug || "model"}`),
          body: {
            kind: "openai-compatible",
            baseURL: form.base.trim(),
            model: m,
            auth: "local",
          },
        };
        break;
      case "claude":
        p = {
          name: name("claude-code"),
          body: {
            kind: "anthropic",
            baseURL: "",
            model: "",
            auth: "claude_login",
          },
        };
        break;
      case "gemini-cli":
        p = {
          name: name("gemini-cli"),
          body: { kind: "gemini-cli", baseURL: "", model: m, auth: "local" },
        };
        break;
      case "gemini":
        p = {
          name: name("gemini"),
          body: {
            kind: "openai-compatible",
            baseURL: form.base.trim(),
            model: m,
            apiKey: form.key.trim(),
          },
        };
        break;
    }
    const a = ADD.find((x) => x.key === adding)!;
    if (a.key_ && !p.body.apiKey) return setError("請貼上 API key");
    if ((adding === "openai" || adding === "local" || adding === "gemini") && !m) return setError("請填模型名稱");
    if (!(await act(() => session.putProvider(p.name, p.body)))) return;
    setAdding(null);
    await choose({ provider: p.name, model: "", label: "", note: "" }, purpose);
  };
  const saveCombo = async () => {
    const name = (comboName ?? "").trim();
    if (!name) return setError("組合要有名字");
    if (await act(() => session.saveCombo(name))) setComboName(null);
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (composing(e)) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (flat.length) setCursor((i) => (i + (e.key === "ArrowDown" ? 1 : flat.length - 1)) % flat.length);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const c = flat[Math.min(cursor, flat.length - 1)];
      if (c) choose(c);
    } else if (e.key === "Escape") {
      e.preventDefault();
      setOpen(false);
    }
  };

  const item = (c: Choice, i: number, key: string) => {
    const on = same(current(purpose), c);
    return (
      <button
        key={key}
        className={`model-item ${on ? "on" : ""} ${i === cursor ? "cursor" : ""}`}
        disabled={busy || cannot(c, purpose)}
        onMouseEnter={() => setCursor(i)}
        onClick={() => choose(c)}
        title={cannot(c, purpose) ? "Gemini CLI 不能施工" : c.note}
      >
        <span className="model-check">{on && <IconCheck size={13} />}</span>
        <span>{c.label}</span>
        <span className="hint">{c.note}</span>
      </button>
    );
  };

  // Opens away from the edge it is near: up from the status bar, down from a box near the top.
  const up = at ? at.top > window.innerHeight / 2 : true;
  const pos = at
    ? {
        left: Math.max(8, Math.min(at.left, window.innerWidth - 410)),
        ...(up ? { bottom: window.innerHeight - at.top + 4 } : { top: at.bottom + 4 }),
      }
    : {};
  let n = 0;
  const combos = Object.keys(s?.combos ?? {});

  return (
    <span className={`model-menu ${props.compact ? "compact" : ""}`} ref={box}>
      <button
        ref={button}
        className={open ? "on" : ""}
        onClick={() => (open ? setOpen(false) : show())}
        title={s ? `規劃：${plan}\n施工：${build}\n對話：${chat}\n點一下切換（也可以在輸入框打 /model）` : "模型"}
      >
        {props.compact && <span className="model-purpose">{PURPOSES.find((p) => p.key === (props.purpose ?? "plan"))?.label}</span>}
        {label} ▾
      </button>
      {open &&
        s &&
        // On the body: no box around it clips it or styles its buttons.
        createPortal(
          <div className="model-pop" ref={popRef} style={pos} role="dialog" aria-label="選擇模型">
            <input
              className="model-search"
              autoFocus
              value={query}
              placeholder="搜尋模型或服務…（↑↓ 選，Enter 使用）"
              onChange={(e) => (setQuery(e.target.value), setCursor(0))}
              onKeyDown={onKey}
              spellCheck={false}
            />
            <div className="model-purposes" role="tablist">
              {PURPOSES.map((p) => (
                <button key={p.key} role="tab" aria-selected={purpose === p.key} className={purpose === p.key ? "on" : ""} onClick={() => setPurpose(p.key)} title={p.text}>
                  {p.label}
                  {p.key !== "all" && <span className="hint">{routeLabel(s, routeOf(s, p.key))}</span>}
                </button>
              ))}
            </div>
            {recent.length > 0 && (
              <>
                <div className="model-pop-title">最近用的</div>
                {recent.map((c) => item(c, n++, `recent-${c.provider}-${c.model}`))}
              </>
            )}
            {shown.map((g) => (
              <div key={g.provider.name} className="model-group">
                <div className="model-pop-title">
                  {g.group}
                  <span className="hint"> · {g.provider.name}</span>
                </div>
                {g.items.map((c) => item(c, n++, `${c.provider}-${c.model}`))}
              </div>
            ))}
            {groups.length === 0 && <div className="hint model-none">還沒有可以用的模型，從下面加入一個。</div>}
            {groups.length > 0 && shown.length === 0 && <div className="hint model-none">沒有符合「{query}」的模型。</div>}

            <div className="model-pop-title">組合（一次切換規劃、施工、對話）</div>
            {combos.map((name) => (
              <div key={name} className="model-combo">
                <button className="model-item" disabled={busy} onClick={() => act(() => session.useCombo(name)).then((ok) => ok && setOpen(false))} title="套用這個組合">
                  <span className="model-check">◆</span>
                  <span>{name}</span>
                  <span className="hint">
                    {(["plan", "build", "chat"] as const)
                      .map((k) => s.combos[name][k])
                      .filter(Boolean)
                      .map((r) => routeLabel(s, r))
                      .join(" / ") || "全部用預設"}
                  </span>
                </button>
                <button className="link" disabled={busy} onClick={() => act(() => session.deleteCombo(name))} title="刪除這個組合">
                  <IconClose size={13} />
                </button>
              </div>
            ))}
            {comboName === null ? (
              <button className="model-item add" onClick={() => setComboName("")}>
                <span className="model-check">＋</span>
                <span>把現在的選擇存成組合</span>
                <span className="hint">
                  {build} / {plan} / {chat}
                </span>
              </button>
            ) : (
              <div className="model-form row">
                <input
                  autoFocus
                  value={comboName}
                  placeholder="組合名稱，例如：省錢、最強"
                  onChange={(e) => setComboName(e.target.value)}
                  onKeyDown={(e) => !composing(e) && e.key === "Enter" && saveCombo()}
                />
                <button className="vsc-button small" disabled={busy} onClick={saveCombo}>
                  存
                </button>
                <button className="vsc-button secondary small" onClick={() => setComboName(null)}>
                  取消
                </button>
              </div>
            )}

            <Logins session={session} />

            <div className="model-pop-title">加入模型</div>
            {adding === null ? (
              ADD.map((a) => (
                <button key={a.key} className="model-item add" onClick={() => startAdd(a.key)} title={a.text}>
                  <span className="model-check">＋</span>
                  <span>{a.label}</span>
                  <span className="hint">{a.text}</span>
                </button>
              ))
            ) : (
              <div className="model-form">
                <div className="model-form-head">{ADD.find((a) => a.key === adding)!.label}</div>
                <div className="hint">{ADD.find((a) => a.key === adding)!.text}</div>
                {(adding === "openai" || adding === "local" || adding === "gemini") && (
                  <label>
                    網址
                    <input value={form.base} onChange={(e) => setForm({ ...form, base: e.target.value })} spellCheck={false} />
                  </label>
                )}
                {ADD.find((a) => a.key === adding)!.key_ && (
                  <label>
                    API key
                    <input type="password" value={form.key} onChange={(e) => setForm({ ...form, key: e.target.value })} placeholder="只存在這台電腦，加密保存" spellCheck={false} />
                  </label>
                )}
                {adding !== "claude" && (
                  <label>
                    模型
                    <input
                      value={form.model}
                      onChange={(e) => setForm({ ...form, model: e.target.value })}
                      placeholder={adding === "gemini-cli" ? "留空用 Gemini CLI 的預設" : ""}
                      spellCheck={false}
                    />
                  </label>
                )}
                <div className="row">
                  <button className="vsc-button small" disabled={busy} onClick={save}>
                    加入並使用
                  </button>
                  <button className="vsc-button secondary small" onClick={() => setAdding(null)}>
                    取消
                  </button>
                </div>
              </div>
            )}
            {error && <ErrorLine text={error} />}
            <button className="model-item more" onClick={() => (setOpen(false), onSettings ? onSettings() : window.dispatchEvent(new Event(OPEN_SETTINGS)))}>
              <span className="model-check" />
              <span>更多設定（記憶整理、讀懂專案等其他工作的模型、測試 key）…</span>
            </button>
          </div>,
          document.body,
        )}
    </span>
  );
}

/**
 * 登入模型帳號 (item 1b): each service's own login on the web — Claude Code,
 * the Codex CLI, the Gemini CLI, OpenRouter's page. Done, the service is in
 * the list of models.
 */
function Logins({ session }: { session: CoreSession }) {
  const [list, setList] = useState<ModelLogin[] | null>(null);
  const [note, setNote] = useState<Record<string, string>>({});
  const [watch, setWatch] = useState(0); // until when to look again
  const load = () =>
    session
      .logins()
      .then((l) => {
        setList((old) => {
          if (old && l.some((x) => x.added && !old.find((o) => o.name === x.name)?.added)) window.dispatchEvent(new Event(MODELS_CHANGED));
          return l;
        });
      })
      .catch(() => {});
  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session]);
  // While a login waits for the browser, look again every two seconds.
  const waiting = !!list?.some((l) => l.running) || Date.now() < watch;
  useEffect(() => {
    if (!waiting) return;
    const t = setInterval(load, 2000);
    return () => clearInterval(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [waiting]);

  const start = async (l: ModelLogin) => {
    setNote((n) => ({ ...n, [l.name]: "開始登入…" }));
    try {
      const r = await session.startLogin(l.name);
      if (r.url) openURL(r.url);
      setNote((n) => ({ ...n, [l.name]: r.message }));
      setWatch(Date.now() + 5 * 60_000);
      load();
    } catch (e) {
      setNote((n) => ({ ...n, [l.name]: errorWords(e) }));
    }
  };

  if (!list) return null;
  return (
    <>
      <div className="model-pop-title">登入模型帳號（在網頁登入，不用貼 key）</div>
      {list.map((l) => (
        <div key={l.name} className="model-login">
          <span className={`model-login-state ${l.loggedIn ? "ok" : ""}`}>{l.loggedIn ? "已登入" : "未登入"}</span>
          <span className="model-login-name" title={l.note}>
            {l.label}
            <span className="hint">{l.error ?? note[l.name] ?? (!l.installed ? `需要先安裝：${l.install}` : l.loggedIn ? (l.added ? "已登入，已在模型清單" : "已登入") : l.note)}</span>
          </span>
          {l.loggedIn && l.added ? (
            <span className="hint">已登入</span>
          ) : l.loggedIn ? (
            <button className="vsc-button small" onClick={() => start(l)} title="已在這台電腦登入：加入模型清單">
              加入
            </button>
          ) : (
            <button className="vsc-button small" disabled={!l.installed || l.running} onClick={() => start(l)} title={l.installed ? "打開這個服務的登入頁" : `需要先安裝：${l.install}`}>
              {l.running ? "等待登入…" : "登入"}
            </button>
          )}
        </div>
      ))}
    </>
  );
}
