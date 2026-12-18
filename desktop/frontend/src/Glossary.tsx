import { useEffect, useState } from "react";
import type { CoreClient, Term } from "./api/client";
import { errorWords } from "./workbench/errors";
import ErrorLine from "./workbench/ErrorLine";

// The glossary (spec 4): every term with its meaning and aliases. Asking or
// searching by an alias finds the term; term drift knows the aliases too.
// A term the AI proposed is provisional until you save it.

const split = (s: string) =>
  s
    .split(/[,，、\n]/)
    .map((a) => a.trim())
    .filter(Boolean);

export default function Glossary({ client, version }: { client: CoreClient; version: number }) {
  const [terms, setTerms] = useState<Term[] | null>(null);
  const [editing, setEditing] = useState<string | null>(null); // term id, or "new"
  const [draft, setDraft] = useState({ name: "", meaning: "", aliases: "" });
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    client.glossary().then(setTerms, (e) => setErr(errorWords(e)));
  }, [client, version]);

  const edit = (t?: Term) => {
    setErr(null);
    setEditing(t ? t.id : "new");
    setDraft(t ? { name: t.name, meaning: t.meaning, aliases: t.aliases.join("、") } : { name: "", meaning: "", aliases: "" });
  };
  const save = async (t?: Term) => {
    setErr(null);
    try {
      const body = { name: draft.name, meaning: draft.meaning, aliases: split(draft.aliases) };
      setTerms(t ? await client.putTerm(t.id, { ...body, revision: t.revision }) : await client.addTerm(body));
      setEditing(null);
    } catch (e) {
      setErr(errorWords(e));
    }
  };

  const form = (t?: Term) => (
    <div className="form glossary-form">
      <input value={draft.name} placeholder="名詞" onChange={(e) => setDraft({ ...draft, name: e.target.value })} />
      <textarea rows={2} value={draft.meaning} placeholder="它在這個專案裡的意思" onChange={(e) => setDraft({ ...draft, meaning: e.target.value })} />
      <input value={draft.aliases} placeholder="別名（用頓號或逗號分開，例如英文名稱、程式碼裡的名稱）" onChange={(e) => setDraft({ ...draft, aliases: e.target.value })} />
      <div>
        <button disabled={!draft.name.trim() || !draft.meaning.trim()} onClick={() => save(t)}>
          {t?.provisional ? "確認並儲存" : "儲存"}
        </button>
        <button className="link" onClick={() => setEditing(null)}>
          取消
        </button>
      </div>
    </div>
  );

  return (
    <>
      <h3>名詞表</h3>
      <div className="hint">每個名詞在這個專案裡只有一個意思。用別名問或搜尋也找得到它；名詞類漂移也會把別名算進去。</div>
      {err && <ErrorLine text={err} />}
      {!terms ? (
        <div className="loading">載入中…</div>
      ) : (
        <ul className="glossary">
          {terms.map((t) =>
            editing === t.id ? (
              <li key={t.id}>{form(t)}</li>
            ) : (
              <li key={t.id} className={t.provisional ? "provisional" : ""}>
                <b>{t.name}</b>
                {t.provisional && <span className="tag">暫定</span>}：{t.meaning}
                {t.aliases.length > 0 && <div className="hint">別名：{t.aliases.join("、")}</div>}
                <button className="link" onClick={() => edit(t)}>
                  修改
                </button>
              </li>
            ),
          )}
          {terms.length === 0 && editing !== "new" && <li className="hint">還沒有名詞。</li>}
        </ul>
      )}
      {editing === "new" ? (
        form()
      ) : (
        <button className="secondary" onClick={() => edit()}>
          新增名詞
        </button>
      )}
    </>
  );
}
