import { useEffect, useState } from "react";
import Glossary from "./Glossary";
import type { CoreClient, MemoryItem, PolicyState, Skeleton } from "./api/client";
import { LEVELS } from "./workbench/AskLevel";
import { errorWords } from "./workbench/errors";
import ErrorLine from "./workbench/ErrorLine";
import { notify } from "./workbench/noticestore";
import { pressed } from "./workbench/useAction";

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
  const [policy, setPolicy] = useState<PolicyState | null>(null);
  const [policyErr, setPolicyErr] = useState<string | null>(null);
  const points = policy?.points ?? [];

  useEffect(() => {
    client.memory().then(setItems).catch((e) => setError(errorWords(e)));
  }, [client, version]);

  useEffect(() => {
    client.policy().then(setPolicy).catch(() => {});
  }, [client, version]);

  const changePolicy = (run: () => Promise<PolicyState>) => {
    setPolicyErr(null);
    run()
      .then(setPolicy)
      .catch((e) => setPolicyErr(errorWords(e)));
  };
  const pointName = new Map(points.map((p) => [p.key, p.name]));

  const names = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []);
  const selectedName = selected ? names.get(selected) : null;

  // U4: the button pressed says 處理中 at once; done, the corner says what was kept.
  const add = async () => {
    setError(null);
    try {
      await pressed(() => client.addMemory(type, text.trim(), attach && selected ? [selected] : []));
      setText("");
      notify({ tone: "ok", text: `已記下這條${TYPE[type] ?? "記憶"}，之後的提案與施工都會帶著它。` });
      setItems(await client.memory());
    } catch (e) {
      setError(errorWords(e));
    }
  };

  const object = async (id: string) => {
    try {
      await pressed(() => client.objectMemory(id));
      notify({ tone: "ok", text: "已記下你的異議，這條筆記不會晉升。" });
      setItems(await client.memory());
    } catch (e) {
      setError(errorWords(e));
    }
  };

  return (
    <div className="detail memory">
      <p className="hint">決策、限制和未來方向會放進每次提案與施工的 context。你寫下的立刻是長期記憶；AI 的筆記要被沿用、沒有異議才會晉升。</p>
      {error && <ErrorLine text={error} />}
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
              {m.notice && <div className="hint">{m.notice}</div>}
              <div className="hint">
                {m.objected ? "你標成不對" : m.tier === "long-term" ? "長期記憶" : `待確認（正回饋 ${m.feedback}）`}
                {" · "}
                {m.blocks.filter((b) => names.has(b)).map((b) => names.get(b)).join("、") || "整個專案"}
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
      <Glossary client={client} version={version} />
      {points.length > 0 && (
        <>
          <h3>確認點：什麼時候會問你</h3>
          <div className="hint">
            你可以手動調整；你的回答也會調整它：連續 {policy?.relaxAfter ?? 3} 次直接同意放寬一級（最多到事後提示），拒絕或撤回收緊一級。標著「固定」的一定每次問。
          </div>
          <ul className="policy">
            {points.map((p) => {
              const locked = p.default === "always_fixed";
              return (
                <li key={p.key}>
                  <div className="policy-row">
                    <span>{p.name}</span>
                    {locked ? (
                      <span className="state">每次問（固定）</span>
                    ) : !p.adjustable ? (
                      <span className="state">{LEVEL[p.effective] ?? p.effective}</span>
                    ) : (
                      <select value={p.effective} disabled={!!p.tightened} onChange={(e) => changePolicy(() => client.setPolicy(p.key, e.target.value))}>
                        {LEVELS.map((l) => (
                          <option key={l.key} value={l.key}>
                            {l.name}
                          </option>
                        ))}
                      </select>
                    )}
                    {p.adjustable && p.effective !== p.default && !p.tightened && (
                      <button className="link" title={`恢復預設：${LEVEL[p.default] ?? p.default}`} onClick={() => changePolicy(() => client.resetPolicy(p.key))}>
                        恢復
                      </button>
                    )}
                  </div>
                  {p.tightened && <div className="hint">{p.tightened}</div>}
                  {!locked && !p.adjustable && p.governed && <div className="hint">{p.governed}</div>}
                </li>
              );
            })}
          </ul>
          {policyErr && <ErrorLine text={policyErr} />}
          <h3>學習紀錄</h3>
          {policy && policy.changes.length === 0 ? (
            <div className="hint">還沒有調整過。</div>
          ) : (
            <ul className="policy-history">
              {policy?.changes.map((c) => (
                <li key={c.seq}>
                  <span className={`who ${c.by}`}>{c.by === "memory" ? "學到" : "你"}</span>
                  {pointName.get(c.point) ?? c.point} → {LEVEL[c.level] ?? c.level}
                  <span className="hint">（{c.reason}，{new Date(c.at).toLocaleString()}）</span>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </div>
  );
}
