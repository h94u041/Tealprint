import { useEffect, useState, type ReactNode } from "react";
import { PickFolder } from "../bindings/tealprint/desktop/core";
import Fold from "./workbench/Fold";
import type { CoreClient, CoreSession, DocView, ProjectSetup, Skeleton } from "./api/client";
import { IconChevron, IconFlag, IconProject, IconTrash } from "./workbench/Icons";
import VersionsPanel from "./VersionsPanel";
import McpSources from "./workbench/McpSources";
import { errorWords } from "./workbench/errors";
import { notify } from "./workbench/noticestore";
import { pressed } from "./workbench/useAction";
import ErrorLine from "./workbench/ErrorLine";

// Setting up one project (spec 3.5): where it is, how far the steps before
// construction are (the steps themselves are on the main screen, spec 24),
// and the project's own settings, folded until opened.

const LEVELS = [
  { key: "strict", name: "嚴格", text: "只有讀取不問；建置、測試、任何會改東西的指令都先問你" },
  { key: "standard", name: "標準", text: "讀取、建置、測試不問；安裝套件、連網路、不認得的指令先問你" },
  { key: "trusted", name: "信任", text: "安裝或移除套件也不問；連網路與不認得的指令仍然先問你" },
];

export { openFold } from "./workbench/Fold";

export default function ProjectPanel(props: {
  client: CoreClient;
  session: CoreSession;
  skeleton: Skeleton | null;
  onChanged: () => void; // name or folder changed: reload the project list
  onRemoved: () => void;
  /** The 專案 menu: open another folder or switch projects. */
  onProjectMenu: () => void;
  /** Shows the steps before construction on the main screen. */
  onOpenStart: () => void;
  /** Changes when something happened; the progress line reloads. */
  version: number;
  /** 工程記憶, folded in here (U7). */
  memory: ReactNode;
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

  // The project's working document: one of the steps before construction.
  useEffect(() => {
    let alive = true;
    client
      .docs()
      .then((d) => alive && setDoc(d.documents.find((x) => x.kind === "project") ?? null))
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
    client.setup().then(load).catch((e) => setError(errorWords(e)));
  }, [client]);

  // U4: the control pressed says 處理中 at once; done, the corner says it was saved.
  const act = async (fn: () => Promise<ProjectSetup | void>, changed = false, ok = "已儲存專案設定。") => {
    setBusy(true);
    setError(null);
    try {
      const next = await pressed(fn);
      if (next) load(next);
      if (changed) props.onChanged();
      if (ok) notify({ tone: "ok", text: ok });
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (!setup) return <div className="loading">{error ?? "檢查專案資料夾…"}</div>;
  const { project, readiness: r } = setup;
  const hasBlueprint = skeleton?.nodes.some((n) => n.type === "Block") ?? false;
  // Same count as the main screen: the document, and the blueprint when there is code.
  const left = (doc && doc.version > 0 ? 0 : 1) + (hasBlueprint || r.languages.length === 0 ? 0 : 1);

  return (
    <div className="detail project">
      <button className="project-path" onClick={props.onProjectMenu} title="開啟其他資料夾或切換專案">
        <IconProject size={14} />
        <span>{project.root}</span>
        <IconChevron size={12} open />
      </button>
      {error && <ErrorLine text={error} />}

      <div className={`start-line ${left ? "todo" : "done"}`}>
        <IconFlag size={14} />
        <span>{left ? `開始施工前：還差 ${left} 步` : "開始施工前：都完成了"}</span>
        <button className={left ? "primary" : ""} onClick={props.onOpenStart}>
          打開
        </button>
      </div>

      <Fold id="folder" title="資料夾">
        <dl>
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
      </Fold>

      <Fold id="hand" title="施工者的手">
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
        <div className="hint">agent 指令（在專案的對話上執行，例如 /compact、Remote Control）：沒列在下面的，每次執行前都先問你。</div>
        {(project.directAgentCommands ?? []).length > 0 ? (
          <ul className="allowed">
            {(project.directAgentCommands ?? []).map((c) => (
              <li key={c}>
                <code>{c === "remote-control" ? "Remote Control" : `/${c}`}</code> 直接執行
                <button className="link" onClick={() => act(() => client.updateProject({ directAgentCommands: (project.directAgentCommands ?? []).filter((x) => x !== c) }))}>
                  改回先問
                </button>
              </li>
            ))}
          </ul>
        ) : (
          <div className="hint">目前每個 agent 指令都會先問你。</div>
        )}
      </Fold>

      <Fold id="settings" title="設定">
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
              Claude Code 的每個工具動作都先交給 TealPrint 判定（照「施工者的手」的權限），只能動專案裡的檔案，每個改動都要標記才能結束；用的是 Claude Code 自己的帳號或訂閱。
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
      </Fold>

      <Fold id="memory" title="工程記憶">
        {props.memory}
      </Fold>

      <Fold id="mcp" title="MCP 來源（插頭）">
        <McpSources sources={project.mcpSources ?? []} busy={busy} onSave={(list) => act(() => client.updateProject({ mcpSources: list }), false, "已更新 MCP 來源。")} />
      </Fold>

      {project.selfHost && (
        <Fold id="versions" title="TealPrint 的版本">
          <VersionsPanel session={props.session} />
        </Fold>
      )}

      {!project.selfHost && (
        <div className="row remove">
          {confirmRemove ? (
            <>
              <span className="hint" title="積木圖與紀錄都保留，不會動到原始碼；再開啟同一個資料夾就會回來">
                從清單移除？紀錄都保留
              </span>
              <button className="danger" disabled={busy} onClick={() => act(() => client.removeProject().then(props.onRemoved), false, "已從清單移除這個專案；再開啟同一個資料夾就會回來。")}>
                移除
              </button>
              <button onClick={() => setConfirmRemove(false)}>取消</button>
            </>
          ) : (
            <button className="icon" onClick={() => setConfirmRemove(true)} title="從清單移除這個專案（積木圖與紀錄都保留；再開啟同一個資料夾就會回來）" aria-label="移除專案">
              <IconTrash size={14} />
            </button>
          )}
        </div>
      )}
    </div>
  );
}
