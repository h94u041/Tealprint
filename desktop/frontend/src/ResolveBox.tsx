import { useState } from "react";
import type { CoreClient, DriftFinding, Skeleton, SkeletonNode } from "./api/client";

// The question-style window for one drift finding (spec 9): what is wrong,
// the choices, or your own words. Nothing changes until you pick one.

interface Props {
  client: CoreClient;
  skeleton: Skeleton;
  node: SkeletonNode;
  findings: DriftFinding[];
  /** Hands a request to the AI and opens the work tab. */
  onRequest: (text: string) => void;
  onDone: () => void;
}

export default function ResolveBox({ client, skeleton, node, findings, onRequest, onDone }: Props) {
  const [choice, setChoice] = useState<string>("");
  const [name, setName] = useState(node.name?.replace(/^未歸屬：/, "") ?? "");
  const [into, setInto] = useState("");
  const [path, setPath] = useState("");
  const [own, setOwn] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const unowned = node.origin === "unowned";
  // Marked changes that are no longer in the code (spec 9).
  const gone = findings.filter((f) => f.kind === "mark_missing" && f.path);
  const label = node.name ?? node.id;
  // Blocks on the blueprint (not other unowned code) that can take this code.
  const blueprint = skeleton.nodes.filter((n) => n.type === "Block" && !n.origin && n.id !== node.id);
  const areas = blueprint.filter((n) => !n.parent);
  const nameOf = (n: SkeletonNode) => (n.parent ? `${skeleton.nodes.find((p) => p.id === n.parent)?.name ?? ""} › ${n.name}` : n.name ?? n.id);

  const run = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await fn();
      onDone();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  const options: { key: string; text: string }[] = gone.length
    ? [
        { key: "accept", text: "接受現在的程式碼（記成這個積木的改動）" },
        { key: "ai", text: "交給 AI 把改動補回來" },
        { key: "own", text: "我自己說明" },
      ]
    : unowned
    ? [
        { key: "keep", text: "這是一個功能，保留下來" },
        { key: "merge", text: "它屬於現有的功能" },
        { key: "ai", text: "交給 AI 判斷並提出整理提案" },
        { key: "own", text: "我自己說明" },
      ]
    : [
        { key: "planned", text: "還沒做，標成還不存在（虛線）" },
        { key: "bind", text: "程式碼在別的位置" },
        { key: "ai", text: "交給 AI 補上這段程式碼" },
        { key: "own", text: "我自己說明" },
      ];

  const aiText = gone.length
    ? `「${label}」標記的改動不在程式碼裡了：${gone.map((f) => f.message).join("；")}。請檢查並把應該有的改動補回來；如果現在的寫法才是對的，請說明並重新標記。`
    : unowned
    ? `「${label}」的程式碼不在積木圖上。請判斷它屬於哪個功能，提出整理積木圖的提案（不需要改程式碼的話 items 留空）。`
    : `「${label}」在積木圖上標成已施工，但找不到對應的程式碼：${findings.map((f) => f.message).join("；")}。請補上這段功能。`;

  return (
    <div className="resolve">
      <div className="resolve-title">⚠ {label}</div>
      <ul className="resolve-findings">
        {unowned && <li>掃描時發現的程式碼，積木圖上沒有對應的功能，可能是多出來的。不處理而繼續施工，它就會轉成確定。</li>}
        {findings.map((f, i) => (
          <li key={i}>{f.message}</li>
        ))}
      </ul>
      {error && <div className="warn-box">{error}</div>}
      <div className="resolve-options">
        {options.map((o) => (
          <label key={o.key} className={choice === o.key ? "on" : ""}>
            <input type="radio" name={`resolve-${node.id}`} checked={choice === o.key} onChange={() => setChoice(o.key)} /> {o.text}
          </label>
        ))}
      </div>

      {choice === "keep" && (
        <div className="form">
          <input value={name} placeholder="功能名稱" onChange={(e) => setName(e.target.value)} />
          <select value={into} onChange={(e) => setInto(e.target.value)}>
            <option value="">自成一個功能區</option>
            {areas.map((a) => (
              <option key={a.id} value={a.id}>
                放進「{a.name}」
              </option>
            ))}
          </select>
          <button className="primary" disabled={busy || !name.trim()} onClick={() => run(() => client.resolve(node.id, { action: "keep", name: name.trim(), into: into || undefined }))}>
            保留
          </button>
        </div>
      )}
      {choice === "merge" && (
        <div className="form">
          <select value={into} onChange={(e) => setInto(e.target.value)}>
            <option value="">選一個功能</option>
            {blueprint.map((b) => (
              <option key={b.id} value={b.id}>
                {nameOf(b)}
              </option>
            ))}
          </select>
          <button className="primary" disabled={busy || !into} onClick={() => run(() => client.resolve(node.id, { action: "merge", into }))}>
            歸過去
          </button>
        </div>
      )}
      {choice === "planned" && (
        <div className="form">
          <div className="hint">積木保留在圖紙上，之後再施工。</div>
          <button className="primary" disabled={busy} onClick={() => run(() => client.resolve(node.id, { action: "planned" }))}>
            標成還不存在（虛線）
          </button>
        </div>
      )}
      {choice === "bind" && (
        <div className="form">
          <input value={path} placeholder="專案裡的路徑，例如 src/combat" onChange={(e) => setPath(e.target.value)} />
          <button className="primary" disabled={busy || !path.trim()} onClick={() => run(() => client.resolve(node.id, { action: "bind", path: path.trim() }))}>
            對應過去
          </button>
        </div>
      )}
      {choice === "accept" && (
        <div className="form">
          <div className="hint">把這些檔案現在的內容記成「{label}」的改動（你的施工標記）。之後就以現在的內容為準。</div>
          <button
            className="primary"
            disabled={busy}
            onClick={() => run(async () => {
              for (const p of [...new Set(gone.map((f) => f.path!))]) await client.resolve(node.id, { action: "accept", path: p });
            })}
          >
            接受
          </button>
        </div>
      )}
      {choice === "ai" && (
        <div className="form">
          <div className="hint">會送出這個需求，AI 先提出提案，你批准後才會動手：</div>
          <div className="quote">{aiText}</div>
          <button className="primary" onClick={() => onRequest(aiText)}>
            送出
          </button>
        </div>
      )}
      {choice === "own" && (
        <div className="form">
          <textarea rows={2} value={own} placeholder="說明你想怎麼處理，會當成需求送出" onChange={(e) => setOwn(e.target.value)} />
          <button className="primary" disabled={!own.trim()} onClick={() => onRequest(`關於「${label}」：${own.trim()}`)}>
            送出
          </button>
        </div>
      )}
    </div>
  );
}

/** Finding kinds this window can handle; the others stay in the drift panel. */
const RESOLVABLE = new Set(["missing_code", "constructed_without_code", "mark_missing"]);

/** Findings that need the user, per block id; unowned code counts as one. */
export function issuesByBlock(skeleton: Skeleton | null, findings: DriftFinding[]): Map<string, DriftFinding[]> {
  const out = new Map<string, DriftFinding[]>();
  for (const f of findings) {
    if (f.block && RESOLVABLE.has(f.kind)) out.set(f.block, [...(out.get(f.block) ?? []), f]);
  }
  for (const n of skeleton?.nodes ?? []) {
    if (n.origin === "unowned" && !out.has(n.id)) out.set(n.id, []);
  }
  return out;
}
