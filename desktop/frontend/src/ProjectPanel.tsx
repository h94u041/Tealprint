import { useEffect, useState } from "react";
import { PickFolder } from "../bindings/tealprint/desktop/core";
import type { CoreClient, CoreSession, DocView, Flow, ProjectSetup, Skeleton } from "./api/client";
import { QuestionBox } from "./FlowPanel";
import VersionsPanel from "./VersionsPanel";

// Setting up one project (spec 3.5): what TealPrint found in the folder, the
// steps before construction can start, and the project's own settings.

const LEVELS = [
  { key: "strict", name: "嚴格", text: "只有讀取不問；建置、測試、任何會改東西的指令都先問你" },
  { key: "standard", name: "標準", text: "讀取、建置、測試不問；安裝套件、連網路、不認得的指令先問你" },
  { key: "trusted", name: "信任", text: "安裝或移除套件也不問；連網路與不認得的指令仍然先問你" },
];

export default function ProjectPanel(props: {
  client: CoreClient;
  session: CoreSession;
  skeleton: Skeleton | null;
  onChanged: () => void; // name or folder changed: reload the project list
  onRemoved: () => void;
  onBuildBlueprint: () => void;
  onOpenDoc: (id: string) => void;
  /** Changes when something happened; the document step reloads. */
  version: number;
}) {
  const { client, skeleton } = props;
  const [setup, setSetup] = useState<ProjectSetup | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [name, setName] = useState("");
  const [test, setTest] = useState("");
  const [ignore, setIgnore] = useState("");
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [doc, setDoc] = useState<DocView | null>(null);
  const [docQuestions, setDocQuestions] = useState<Flow["questions"]>([]);

  // The project's working document and its open questions.
  useEffect(() => {
    let alive = true;
    Promise.all([client.docs(), client.flow()])
      .then(([d, f]) => {
        if (!alive) return;
        const project = d.documents.find((x) => x.kind === "project") ?? null;
        setDoc(project);
        setDocQuestions(project ? f.questions.filter((q) => q.attrs.document === project.id && q.attrs.kind === "doc" && q.attrs.status === "open") : []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, props.version]);

  const load = (s: ProjectSetup) => {
    setSetup(s);
    setName(s.project.name);
    setTest(s.project.testCommand ?? "");
    setIgnore((s.project.ignore ?? []).join(", "));
  };

  useEffect(() => {
    setSetup(null);
    setConfirmRemove(false);
    client.setup().then(load).catch((e) => setError(String(e)));
  }, [client]);

  const act = async (fn: () => Promise<ProjectSetup | void>, changed = false) => {
    setBusy(true);
    setError(null);
    try {
      const next = await fn();
      if (next) load(next);
      if (changed) props.onChanged();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  if (!setup) return <div className="loading">{error ?? "檢查專案資料夾…"}</div>;
  const { project, readiness: r, tests } = setup;
  const hasBlueprint = skeleton?.nodes.some((n) => n.type === "Block") ?? false;

  return (
    <div className="detail project">
      <h2>專案設定</h2>
      {error && <div className="error">{error}</div>}

      <h3>開始施工前</h3>
      <ol className="steps">
        <li className={r.ready ? "done" : "todo"}>
          <b>Git</b>：
          {!r.gitInstalled
            ? "這台電腦沒有安裝 Git，請先安裝（git-scm.com）"
            : r.ready
              ? `已就緒${r.changed ? `（${r.changed} 個檔案還沒 commit，施工前會自動記下）` : ""}`
              : r.gitRepo
                ? "是 Git repo，但還沒有任何 commit"
                : "這個資料夾還不是 Git repo"}
          {r.gitInstalled && !r.ready && (
            <div className="row">
              <button className="primary" disabled={busy} onClick={() => act(() => client.gitInit())}>
                {r.gitRepo ? "建立第一次 commit" : "初始化 Git 並建立第一次 commit"}
              </button>
              <div className="hint">施工前的快照與撤回都靠 Git。不會改寫已有的歷史{!r.gitRepo ? "；沒有 .gitignore 時會自動略過 node_modules、dist 等資料夾" : ""}。</div>
            </div>
          )}
        </li>
        <li className={tests.length || project.noTests ? "done" : "todo"}>
          <b>測試</b>：{project.noTests ? "不執行測試" : tests.length ? <code>{tests.join(" ")}</code> : "找不到測試指令（施工後不會自動測試）"}
          {!project.testCommand && tests.length > 0 && <span className="hint">（自動偵測）</span>}
        </li>
        <li className={doc && doc.version > 0 ? "done" : "todo"}>
          <b>工作文檔</b>：
          {!doc && "還沒有。TealPrint 先問你幾個問題，再寫出這個專案的工作文檔，才會開始施工。"}
          {doc?.status === "asking" && docQuestions.length === 0 && doc.version === 0 && "TealPrint 正在讀專案、準備問題…"}
          {doc?.status === "asking" && docQuestions.length > 0 && `請回答 ${docQuestions.length} 個問題，回答完 TealPrint 就會寫文檔`}
          {doc?.status === "writing" && "TealPrint 正在寫工作文檔…"}
          {doc?.status === "failed" && <span className="warn-text">沒有寫成：{doc.error}</span>}
          {doc && doc.version > 0 && doc.status !== "writing" && `已寫好（第 ${doc.version} 版）`}
          {doc?.summary && doc.version === 0 && <div className="hint">TealPrint 的理解：{doc.summary}</div>}
          {docQuestions.map((q) => (
            <QuestionBox key={q.id} q={q} busy={busy} onAnswer={(a) => act(async () => void (await client.answer(q.id, a)))} />
          ))}
          <div className="row">
            {(!doc || doc.status === "failed") && (
              <button className="primary" disabled={busy} onClick={() => act(async () => void (await client.askProjectDoc()))}>
                開始問答
              </button>
            )}
            {doc && doc.version > 0 && (
              <>
                <button onClick={() => props.onOpenDoc(doc.id)}>開啟</button>
                <button disabled={busy || doc.status === "writing"} onClick={() => act(async () => void (await client.askProjectDoc()))} title="TealPrint 再問一次並更新文檔">
                  重新釐清
                </button>
              </>
            )}
          </div>
        </li>
        <li className={hasBlueprint ? "done" : "todo"}>
          <b>積木圖</b>：{hasBlueprint ? "已建立" : "還沒有"}
          {!hasBlueprint && (
            <div className="row">
              <button onClick={props.onBuildBlueprint}>
                到「工作」建立積木圖
              </button>
            </div>
          )}
        </li>
      </ol>

      <h3>資料夾</h3>
      <dl>
        <dt>位置</dt>
        <dd className="path">{project.root}</dd>
        <dt>語言</dt>
        <dd>{r.languages.length ? r.languages.join("、") : "沒有認出來"}</dd>
        <dt>略過</dt>
        <dd>{[...r.ignored, ...(project.ignore ?? [])].join("、") || "—"}</dd>
      </dl>
      {!project.selfHost && (
        <div className="row">
          <button
            disabled={busy}
            onClick={() =>
              act(async () => {
                const folder = await PickFolder();
                if (folder) return client.updateProject({ root: folder });
              }, true)
            }
            title="資料夾搬家或改名後，重新指到新的位置；歷史都保留"
          >
            更換資料夾位置
          </button>
        </div>
      )}

      <h3>施工者的手</h3>
      <p className="hint">施工者的每個指令都先經過 TealPrint：會改 Git 歷史、碰專案以外或 TealPrint 自己的資料、讀密鑰的指令一律拒絕；下面決定其他指令要不要先問你。</p>
      <div className="levels">
        {LEVELS.map((l) => (
          <label key={l.key} className={(project.handLevel || "standard") === l.key ? "on" : ""}>
            <input
              type="radio"
              name="hand-level"
              checked={(project.handLevel || "standard") === l.key}
              onChange={() => act(() => client.updateProject({ handLevel: l.key }))}
            />{" "}
            <b>{l.name}</b> <span className="hint">{l.text}</span>
          </label>
        ))}
      </div>
      {(project.allowedCommands ?? []).length > 0 && (
        <>
          <div className="hint">你說過不用再問的指令：</div>
          <ul className="allowed">
            {(project.allowedCommands ?? []).map((c) => (
              <li key={c}>
                <code>{c}</code>
                <button className="link" onClick={() => act(() => client.updateProject({ allowedCommands: (project.allowedCommands ?? []).filter((x) => x !== c) }))}>
                  收回
                </button>
              </li>
            ))}
          </ul>
        </>
      )}

      <h3>設定</h3>
      <div className="form">
        <label>
          施工者
          <select value={project.builder ?? ""} disabled={busy} onChange={(e) => act(() => client.updateProject({ builder: e.target.value }))}>
            <option value="">內建施工者（用你設定的模型）</option>
            <option value="claude-code">Claude Code（每個動作都經過 TealPrint 的規則）</option>
          </select>
        </label>
        {project.builder === "claude-code" && (
          <div className="hint">
            Claude Code 的每個工具動作都先交給 TealPrint 判定（照上面「施工者的手」的權限），只能動專案裡的檔案，每個改動都要標記才能結束；用的是 Claude Code 自己的帳號或訂閱。
          </div>
        )}
        <label>
          名稱
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <label>
          測試指令（留空＝自動偵測）
          <input value={test} placeholder={r.testCommand.join(" ") || "例如 npm test"} disabled={project.noTests} onChange={(e) => setTest(e.target.value)} />
        </label>
        <label className="check">
          <input type="checkbox" checked={!!project.noTests} onChange={(e) => act(() => client.updateProject({ noTests: e.target.checked }))} /> 這個專案不執行測試
        </label>
        <label>
          另外略過的資料夾（名稱，用逗號分開）
          <input value={ignore} placeholder="例如 assets, tmp" onChange={(e) => setIgnore(e.target.value)} />
        </label>
        <div className="row">
          <button
            disabled={busy}
            onClick={() =>
              act(
                () =>
                  client.updateProject({
                    name,
                    testCommand: test,
                    ignore: ignore
                      .split(/[,，、\s]+/)
                      .map((s) => s.trim())
                      .filter(Boolean),
                  }),
                name !== project.name,
              )
            }
          >
            儲存
          </button>
        </div>
      </div>

      {project.selfHost && <VersionsPanel session={props.session} />}

      {!project.selfHost && (
        <>
          <h3>移除專案</h3>
          <p className="hint">只是從清單拿掉，積木圖與紀錄都保留；之後再新增同一個資料夾就會回來。不會動到你的原始碼。</p>
          {confirmRemove ? (
            <div className="row">
              <button className="danger" disabled={busy} onClick={() => act(() => client.removeProject().then(props.onRemoved))}>
                確定移除
              </button>
              <button onClick={() => setConfirmRemove(false)}>取消</button>
            </div>
          ) : (
            <button onClick={() => setConfirmRemove(true)}>從清單移除</button>
          )}
        </>
      )}
    </div>
  );
}
