import { useEffect, useState } from "react";
import type { CoreClient, Parameter, ParameterDecl } from "./api/client";
import { errorWords } from "./workbench/errors";
import { notify } from "./workbench/noticestore";
import { pressed } from "./workbench/useAction";

// A feature's adjustable settings (colours, physical properties, numbers,
// switches…), each tied to the exact value in the code. Changing one changes
// the code directly, no AI needed; the change is marked to the block and can
// be taken back. Collapsible, grouped by feature and by group.

const KINDS: [Parameter["attrs"]["kind"], string][] = [
  ["color", "顏色"],
  ["number", "數值"],
  ["integer", "整數"],
  ["boolean", "開關"],
  ["choice", "選項"],
  ["text", "文字"],
];

export default function ParametersPanel(props: {
  client: CoreClient;
  blockId: string;
  name: string;
  paths: string[];
  revision?: number;
  onHighlight: (blocks: string[]) => void;
  onRequest: (text: string, scope: string[]) => void;
}) {
  const { client, blockId } = props;
  const [list, setList] = useState<Parameter[] | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<string | null>(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    client.parameters(blockId).then(setList).catch((e) => setError(errorWords(e)));
  }, [client, blockId, props.revision, reload]);

  // U4: the control pressed says 處理中 at once; done, the corner says it was saved.
  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await pressed(fn);
      notify({ tone: "ok", text: "已儲存參數。" });
      setReload((r) => r + 1);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  const save = (p: Parameter, value: string) =>
    run(async () => {
      await client.setParameter(p.id, value);
      setDrafts((d) => {
        const next = { ...d };
        delete next[p.id];
        return next;
      });
    });

  const confirm = (p: Parameter) =>
    run(() => client.commands([{ type: "ConfirmNode", expectedRevision: p.revision, payload: { id: p.id } }]));

  // Group by feature, then by group.
  const groups = new Map<string, Parameter[]>();
  for (const p of list ?? []) {
    const key = `${p.feature}${p.attrs.group ? ` › ${p.attrs.group}` : ""}`;
    groups.set(key, [...(groups.get(key) ?? []), p]);
  }

  return (
    <details className="parameters" open={(list ?? []).length > 0}>
      <summary>參數{list ? `（${list.length}）` : ""}</summary>
      {error && <div className="warn-box">{error}</div>}
      {list && list.length === 0 && <p className="hint">還沒有參數。可以請 AI 找出來，或自己指定程式碼裡的那一行。</p>}
      {[...groups.entries()].map(([group, items]) => (
        <div key={group} className="param-group">
          <div className="param-group-name">{group}</div>
          {items.map((p) => {
            const draft = drafts[p.id];
            const value = draft ?? p.current;
            const set = (v: string) => setDrafts((d) => ({ ...d, [p.id]: v }));
            return (
              <div key={p.id} className={`param ${p.problem ? "problem" : ""}`} onMouseEnter={() => props.onHighlight([p.block])} onMouseLeave={() => props.onHighlight([])}>
                <div className="param-head">
                  <span className="param-name">{p.attrs.name}</span>
                  {p.provisional && (
                    <button className="chip warn" disabled={busy} onClick={() => confirm(p)} title="AI 提出的參數，確認後才算數">
                      AI 提出 · 確認
                    </button>
                  )}
                  {removing === p.id ? (
                    <>
                      <button className="link danger" disabled={busy} onClick={() => run(() => client.removeParameter(p.id)).then(() => setRemoving(null))} title="程式碼不會被改">
                        確定從積木移除
                      </button>
                      <button className="link" onClick={() => setRemoving(null)}>
                        取消
                      </button>
                    </>
                  ) : (
                    <button className="link" onClick={() => setRemoving(p.id)}>
                      移除
                    </button>
                  )}
                </div>
                {p.problem ? (
                  <div className="warn-box">{p.problem}</div>
                ) : (
                  <div className="param-edit">
                    <Editor p={p} value={value} onChange={set} onCommit={(v) => save(p, v)} busy={busy} />
                    {p.attrs.unit && <span className="hint">{p.attrs.unit}</span>}
                    {draft !== undefined && draft !== p.current && p.attrs.kind !== "boolean" && (
                      <>
                        <button className="primary" disabled={busy} onClick={() => save(p, draft)}>
                          套用
                        </button>
                        <button className="link" onClick={() => setDrafts((d) => ({ ...d, [p.id]: p.current }))}>
                          取消
                        </button>
                      </>
                    )}
                  </div>
                )}
                <div className="param-where hint" title={p.attrs.template}>
                  {p.attrs.path}
                  {p.attrs.note ? ` · ${p.attrs.note}` : ""}
                </div>
              </div>
            );
          })}
        </div>
      ))}

      <div className="row">
        <button
          disabled={busy}
          onClick={() =>
            props.onRequest(
              `找出「${props.name}」裡使用者會想調整的設定（色系、物理屬性、數值、開關、選項…），用 declare_parameter 宣告到對應的功能積木。不要改變程式的行為。`,
              [blockId],
            )
          }
        >
          請 AI 找出這塊積木的參數
        </button>
        <button className="link" onClick={() => setAdding((v) => !v)}>
          {adding ? "收起" : "自己指定"}
        </button>
      </div>
      {adding && <AddParameter paths={props.paths} busy={busy} onAdd={(d) => run(() => client.addParameter(blockId, d)).then(() => setAdding(false))} />}
    </details>
  );
}

function Editor(props: { p: Parameter; value: string; onChange: (v: string) => void; onCommit: (v: string) => void; busy: boolean }) {
  const { p, value, onChange } = props;
  const a = p.attrs;
  switch (a.kind) {
    case "color":
      return (
        <>
          {/^#[0-9a-fA-F]{6}$/.test(value) && <input type="color" value={value} onChange={(e) => onChange(e.target.value)} />}
          <input className="short" value={value} onChange={(e) => onChange(e.target.value)} />
          <span className="swatch-color" style={{ background: value }} />
        </>
      );
    case "number":
    case "integer": {
      const step = a.step ?? (a.kind === "integer" ? 1 : "any");
      return (
        <>
          {a.min !== undefined && a.max !== undefined && (
            <input type="range" min={a.min} max={a.max} step={a.step ?? (a.kind === "integer" ? 1 : (a.max - a.min) / 100)} value={Number(value)} onChange={(e) => onChange(e.target.value)} />
          )}
          <input className="short" type="number" min={a.min} max={a.max} step={step} value={value} onChange={(e) => onChange(e.target.value)} />
        </>
      );
    }
    case "boolean":
      return (
        <label className="switch-toggle">
          <input type="checkbox" disabled={props.busy} checked={value.toLowerCase() === "true"} onChange={(e) => props.onCommit(String(e.target.checked))} />
          {value.toLowerCase() === "true" ? "開" : "關"}
        </label>
      );
    case "choice":
      return (
        <select value={value} onChange={(e) => onChange(e.target.value)}>
          {(a.options ?? []).map((o) => (
            <option key={o} value={o}>
              {o}
            </option>
          ))}
        </select>
      );
  }
  return <input value={value} onChange={(e) => onChange(e.target.value)} />;
}

function AddParameter(props: { paths: string[]; busy: boolean; onAdd: (d: ParameterDecl) => void }) {
  const [d, setD] = useState<ParameterDecl & { optionsText: string; minText: string; maxText: string }>({
    name: "",
    label: "",
    kind: "number",
    path: props.paths[0] ?? "",
    line: "",
    value: "",
    group: "",
    unit: "",
    optionsText: "",
    minText: "",
    maxText: "",
  });
  const num = (s: string) => (s.trim() === "" ? undefined : Number(s));
  const set = (k: string, v: string) => setD({ ...d, [k]: v });
  return (
    <div className="form param-add">
      <label>
        名稱
        <input value={d.label} placeholder="例如 重力、主色" onChange={(e) => set("label", e.target.value)} />
      </label>
      <label>
        類型
        <select value={d.kind} onChange={(e) => set("kind", e.target.value)}>
          {KINDS.map(([k, t]) => (
            <option key={k} value={k}>
              {t}
            </option>
          ))}
        </select>
      </label>
      <label>
        檔案
        <input value={d.path} list="param-paths" placeholder="例如 src/physics.ts" onChange={(e) => set("path", e.target.value)} />
        <datalist id="param-paths">
          {props.paths.map((p) => (
            <option key={p} value={p} />
          ))}
        </datalist>
      </label>
      <label>
        程式碼裡的那一行（照抄）
        <input value={d.line} placeholder="例如 export const gravity = 9.8;" onChange={(e) => set("line", e.target.value)} />
      </label>
      <label>
        那一行裡的值
        <input value={d.value} placeholder="例如 9.8" onChange={(e) => set("value", e.target.value)} />
      </label>
      <label>
        分組（選填）
        <input value={d.group} placeholder="例如 色系、物理" onChange={(e) => set("group", e.target.value)} />
      </label>
      {(d.kind === "number" || d.kind === "integer") && (
        <div className="row">
          <input className="short" placeholder="最小" value={d.minText} onChange={(e) => set("minText", e.target.value)} />
          <input className="short" placeholder="最大" value={d.maxText} onChange={(e) => set("maxText", e.target.value)} />
          <input className="short" placeholder="單位" value={d.unit} onChange={(e) => set("unit", e.target.value)} />
        </div>
      )}
      {d.kind === "choice" && (
        <label>
          選項（用逗號分開）
          <input value={d.optionsText} onChange={(e) => set("optionsText", e.target.value)} />
        </label>
      )}
      <button
        disabled={props.busy || !d.label.trim() || !d.path.trim() || !d.line.trim() || !d.value.trim()}
        onClick={() =>
          props.onAdd({
            name: d.label,
            label: d.label.trim(),
            kind: d.kind,
            path: d.path.trim(),
            line: d.line,
            value: d.value.trim(),
            group: d.group?.trim() || undefined,
            unit: d.unit?.trim() || undefined,
            min: num(d.minText),
            max: num(d.maxText),
            options: d.kind === "choice" ? d.optionsText.split(/[,，、]/).map((s) => s.trim()).filter(Boolean) : undefined,
          })
        }
      >
        加入參數
      </button>
    </div>
  );
}
