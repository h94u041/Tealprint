import { useEffect, useState } from "react";
import type { CoreClient, MemoryItem, PolicyPoint, Skeleton } from "./api/client";

// Engineering memory (spec 6): what you state is long-term right away; what
// the AI notes is pending until it earns positive feedback.

const TYPE: Record<string, string> = {
  Decision: "決策",
  Constraint: "限制",
  FutureDirection: "未來方向",
  Note: "筆記",
};

const LEVEL: Record<string, string> = {
  never: "不過問",
  notify: "事後告訴你",
  if_major: "重大才問",
  always: "每次問",
  always_fixed: "每次問（不會被放寬）",
};

export default function MemoryPanel({ client, skeleton, selected, version }: { client: CoreClient; skeleton: Skeleton | null; selected: string | null; version: number }) {
  const [items, setItems] = useState<MemoryItem[] | null>(null);
  const [type, setType] = useState("Constraint");
  const [text, setText] = useState("");
  const [attach, setAttach] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [points, setPoints] = useState<PolicyPoint[]>([]);

  useEffect(() => {
    client.memory().then(setItems).catch((e) => setError(String(e)));
  }, [client, version]);

  useEffect(() => {
    client.policy().then((p) => setPoints(p.points)).catch(() => {});
  }, [client]);

  const names = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []);
  const selectedName = selected ? names.get(selected) : null;

  const add = async () => {
    setError(null);
    try {
      await client.addMemory(type, text.trim(), attach && selected ? [selected] : []);
      setText("");
      setItems(await client.memory());
    } catch (e) {
      setError(String(e));
    }
  };

  const object = async (id: string) => {
    try {
      await client.objectMemory(id);
      setItems(await client.memory());
    } catch (e) {
      setError(String(e));
    }
  };

  return (
    <div className="detail memory">
      <h2>工程記憶</h2>
      <p className="hint">決策、限制和未來方向會放進每次提案與施工的 context。你寫下的立刻是長期記憶；AI 的筆記要被沿用、沒有異議才會晉升。</p>
      {error && <div className="error">{error}</div>}
      <div className="form">
        <select value={type} onChange={(e) => setType(e.target.value)}>
          {Object.entries(TYPE).map(([k, v]) => (
            <option key={k} value={k}>
              {v}
            </option>
          ))}
        </select>
        <textarea rows={2} value={text} placeholder="例如：現在是單機，未來要支援 PvP，核心資料不能把這條路封死" onChange={(e) => setText(e.target.value)} />
        {selectedName && (
          <label className="check">
            <input type="checkbox" checked={attach} onChange={(e) => setAttach(e.target.checked)} /> 掛在「{selectedName}」上（不勾就是整個專案）
          </label>
        )}
        <button disabled={!text.trim()} onClick={add}>
          記下來
        </button>
      </div>
      {!items ? (
        <div className="loading">載入中…</div>
      ) : items.length === 0 ? (
        <p className="hint">還沒有記憶。</p>
      ) : (
        <ul className="memories">
          {items.map((m) => (
            <li key={m.id} className={`${m.tier} ${m.objected ? "objected" : ""}`}>
              <span className="tag">{TYPE[m.type] ?? m.type}</span> {m.text}
              <div className="hint">
                {m.objected ? "你標成不對" : m.tier === "long-term" ? "長期記憶" : `待確認（正回饋 ${m.feedback}）`}
                {" · "}
                {m.blocks.length ? m.blocks.map((b) => names.get(b) ?? b).join("、") : "整個專案"}
                {!m.objected && (
                  <button className="link" onClick={() => object(m.id)}>
                    不對
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {points.length > 0 && (
        <>
          <h3>什麼時候會問你</h3>
          <ul className="policy">
            {points.map((p) => (
              <li key={p.key}>
                {p.name}
                <span className="state">{LEVEL[p.effective] ?? p.effective}</span>
                {p.tightened && <div className="hint">{p.tightened}</div>}
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}
