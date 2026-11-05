import { useState } from "react";
import type { McpSource } from "../api/client";
import { IconAdd, IconTrash } from "./Icons";
import { composing } from "./ime";

// The plug (U8): MCP servers this project uses as reference, such as a tig's
// documents and footprint (`tigprint mcp`). Builders (Claude Code, the
// built-in builder) and the planning conversations all get their tools; a
// builder's call to one still goes through the hands rules first.

/** A command line split into words; "quoted words" stay together. */
export function words(line: string): string[] {
  return (line.match(/"[^"]*"|\S+/g) ?? []).map((w) => w.replace(/^"(.*)"$/, "$1"));
}

const TIG: McpSource = { name: "tig", command: "tigprint", args: ["mcp"] };

export default function McpSources(props: { sources: McpSource[]; busy: boolean; onSave: (list: McpSource[]) => void }) {
  const { sources } = props;
  const [adding, setAdding] = useState(false);
  const [kind, setKind] = useState<"url" | "command">("command");
  const [name, setName] = useState("");
  const [target, setTarget] = useState("");

  const add = (s: McpSource) => {
    props.onSave([...sources, s]);
    setAdding(false);
    setName("");
    setTarget("");
  };
  const submit = () => {
    const n = name.trim();
    const t = target.trim();
    if (!n || !t) return;
    if (kind === "url") add({ name: n, url: t });
    else {
      const [command, ...args] = words(t);
      add({ name: n, command, args });
    }
  };

  return (
    <div className="mcp-sources">
      <p className="hint">接上 MCP 來源當作參照：施工者與規劃都會用到它的工具。本機指令在專案資料夾裡執行；施工者每次呼叫仍先經過施工者權限。</p>
      {sources.length > 0 && (
        <ul className="mcp-list">
          {sources.map((s, i) => (
            <li key={s.name} className={s.off ? "off" : ""}>
              <span className="mcp-kind">{s.url ? "網址" : "本機"}</span>
              <b>{s.name}</b>
              <code title={s.url ?? [s.command, ...(s.args ?? [])].join(" ")}>{s.url ?? [s.command, ...(s.args ?? [])].join(" ")}</code>
              <label title="停用時保留設定，但不給施工者與規劃">
                <input type="checkbox" checked={!s.off} disabled={props.busy} onChange={() => props.onSave(sources.map((x, j) => (j === i ? { ...x, off: !x.off } : x)))} />
                使用
              </label>
              <button className="icon" disabled={props.busy} onClick={() => props.onSave(sources.filter((_, j) => j !== i))} title="拔掉這個來源" aria-label={`拔掉 ${s.name}`}>
                <IconTrash size={13} />
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding ? (
        <div className="mcp-add">
          <div className="row">
            <select value={kind} onChange={(e) => setKind(e.target.value as "url" | "command")}>
              <option value="command">本機指令（stdio）</option>
              <option value="url">網址（HTTP）</option>
            </select>
            <input value={name} placeholder="名稱（英文，例如 tig）" onChange={(e) => setName(e.target.value)} />
          </div>
          <input
            value={target}
            placeholder={kind === "url" ? "https://…/mcp" : "例如 tigprint mcp"}
            onChange={(e) => setTarget(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && !composing(e) && submit()}
          />
          <div className="row">
            <button className="primary" disabled={props.busy || !name.trim() || !target.trim()} onClick={submit}>
              接上
            </button>
            <button onClick={() => setAdding(false)}>取消</button>
          </div>
        </div>
      ) : (
        <div className="row">
          <button onClick={() => setAdding(true)}>
            <IconAdd size={13} /> 接上 MCP 來源
          </button>
          {!sources.some((s) => s.name === TIG.name) && (
            <button disabled={props.busy} onClick={() => add(TIG)} title="用本機的 tigprint 把這個專案的 tig（文檔鏈與足跡）當作來源">
              接上 tig
            </button>
          )}
        </div>
      )}
    </div>
  );
}
