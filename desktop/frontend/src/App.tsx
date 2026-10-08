import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Connection as getConnection, PickFolder } from "../bindings/tealprint/desktop/core";
import { ActionEvent, CoreClient, CoreSession, DriftFinding, DriftReport, Flow, NodeDetail, ProjectInfo, Skeleton, SkeletonNode } from "./api/client";
import FlowPanel, { latestProgress, waitingOnUser } from "./FlowPanel";
import MemoryPanel from "./MemoryPanel";
import ProjectPanel from "./ProjectPanel";
import ResolveBox, { issuesByBlock } from "./ResolveBox";

// Blocks are features, stacked by dependency layer with the core at the bottom
// (spec 13.1). The 3D view is the default; the flat view reads the same skeleton.

const BlockScene = lazy(() => import("./view3d/BlockScene"));
const SettingsPanel = lazy(() => import("./SettingsPanel"));

type Status = "constructed" | "partial" | "planned";

type Panel = "project" | "work" | "block" | "memory" | "drift" | "settings";

const PANELS: [Panel, string][] = [
  ["project", "專案"],
  ["work", "工作"],
  ["block", "積木"],
  ["memory", "記憶"],
  ["drift", "比對"],
  ["settings", "設定"],
];

const STATUS_TEXT: Record<Status, string> = { constructed: "已施工", partial: "部分施工", planned: "只有圖紙" };

const LAST_PROJECT = "tealprint.lastProject";

function remembered(): string | null {
  try {
    return localStorage.getItem(LAST_PROJECT);
  } catch {
    return null;
  }
}

function remember(id: string) {
  try {
    localStorage.setItem(LAST_PROJECT, id);
  } catch {
    // per-viewer convenience only
  }
}

export default function App() {
  const [session, setSession] = useState<CoreSession | null>(null);
  const [projects, setProjects] = useState<ProjectInfo[]>([]);
  const [projectId, setProjectId] = useState<string | null>(null);
  const client = useMemo(() => (session && projectId ? session.project(projectId) : null), [session, projectId]);
  const [skeleton, setSkeleton] = useState<Skeleton | null>(null);
  const [connected, setConnected] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [verified, setVerified] = useState<string>("");
  const [mode, setMode] = useState<"3d" | "2d">("3d");
  const [drift, setDrift] = useState<DriftReport | null>(null);
  const [driftError, setDriftError] = useState<string | null>(null);
  const [panel, setPanel] = useState<Panel>("work");
  // Bumped on every core event; panels that read the flow or memory refetch.
  const [version, setVersion] = useState(0);
  const [flow, setFlow] = useState<Flow | null>(null);
  const [buildEvents, setBuildEvents] = useState<ActionEvent[]>([]);

  const select = (id: string | null) => {
    setSelected(id);
    if (id) setPanel("block");
  };

  const loadFlow = async () => {
    if (!client) return;
    const f = await client.flow();
    setFlow(f);
    const building = f.changeSets.find((c) => c.attrs.status === "approved" || c.attrs.status === "building");
    setBuildEvents(building ? await client.actions(building.id) : []);
  };

  // Dragging a block stores its position as a manual setting; layout never moves it again.
  const move = async (node: SkeletonNode, x: number, z: number) => {
    if (!client) return;
    try {
      await client.commands([
        { type: "UpdateNode", expectedRevision: node.revision, payload: { id: node.id, attrs: { position: [round(x), round(z)] } } },
      ]);
    } catch (e) {
      setError(String(e).includes("conflict") ? "這個積木剛被別處改過，已重新載入" : String(e));
      throw e;
    }
  };

  useEffect(() => {
    getConnection()
      .then(async (conn) => {
        const s = new CoreSession(conn);
        const list = await s.projects();
        setSession(s);
        setProjects(list);
        const last = remembered();
        const pick = list.find((p) => p.id === last) ?? list.find((p) => p.selfHost) ?? list[0];
        if (pick) setProjectId(pick.id);
      })
      .catch((e) => setError(String(e)));
  }, []);

  const selectProject = (id: string) => {
    remember(id);
    setProjectId(id);
    setSkeleton(null);
    setDrift(null);
    setSelected(null);
    setVerified("");
    setFlow(null);
    setBuildEvents([]);
  };

  const addProject = async () => {
    if (!session) return;
    try {
      const folder = await PickFolder();
      if (!folder) return;
      const name = folder.split(/[\/]/).filter(Boolean).pop() ?? folder;
      const created = await session.createProject(name, folder);
      setProjects(await session.projects());
      selectProject(created.id);
      setPanel("project"); // check Git, tests and the blueprint first
    } catch (e) {
      setError(String(e));
    }
  };

  // Load the skeleton first, then follow the stream; refetch (debounced) on change.
  // Domain events change the blueprint; action events only report construction.
  useEffect(() => {
    if (!client) return;
    let timer: number | undefined;
    let domainChanged = false;
    const refresh = () =>
      client
        .skeleton()
        .then((s) => {
          setSkeleton(s);
          setError(null);
        })
        .catch((e) => setError(String(e)));
    const checkDrift = () =>
      client
        .drift()
        .then((r) => {
          setDrift(r);
          setDriftError(null);
        })
        .catch((e) => setDriftError(String(e)));
    refresh();
    checkDrift();
    client.verify().then((v) => setVerified(v.ok ? `${v.verified} 筆事件驗證通過` : `驗證失敗：${v.error}`));
    const stop = client.stream(
      0,
      (e) => {
        if (e.stream === "domain") domainChanged = true;
        window.clearTimeout(timer);
        timer = window.setTimeout(() => {
          if (domainChanged) {
            domainChanged = false;
            refresh();
            checkDrift();
          }
          setVersion((v) => v + 1);
        }, 150);
      },
      setConnected,
    );
    return () => {
      stop();
      window.clearTimeout(timer);
    };
  }, [client]);

  useEffect(() => {
    loadFlow().catch((e) => setError(String(e)));
  }, [client, version]);

  // Feature areas under construction glow with their progress (spec 13.1).
  const building = useMemo(() => {
    const out = new Map<string, number>();
    const cs = flow?.changeSets.find((c) => c.attrs.status === "approved" || c.attrs.status === "building");
    if (!cs || !skeleton) return out;
    const parent = new Map(skeleton.nodes.map((n) => [n.id, n.parent]));
    const area = (id: string) => {
      for (let i = 0; i < 32 && parent.get(id); i++) id = parent.get(id)!;
      return id;
    };
    const { value } = latestProgress(buildEvents);
    for (const it of cs.attrs.items ?? []) out.set(area(it.block), value);
    for (const id of cs.attrs.createdBlocks ?? []) out.set(area(id), value);
    return out;
  }, [flow, buildEvents, skeleton]);
  const waiting = waitingOnUser(flow);

  // Drift findings you can handle, per block; the 3D view shows a ⚠ count per area (spec 9).
  const issues = useMemo(() => issuesByBlock(skeleton, drift?.findings ?? []), [skeleton, drift]);
  const areaOf = (id: string) => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    for (let i = 0; i < 32 && parent.get(id); i++) id = parent.get(id)!;
    return id;
  };
  const warnings = useMemo(() => {
    const out = new Map<string, number>();
    for (const id of issues.keys()) out.set(areaOf(id), (out.get(areaOf(id)) ?? 0) + 1);
    return out;
  }, [issues, skeleton]);
  // A choice that needs the AI becomes a request; you see the proposal first.
  const sendRequest = async (text: string) => {
    if (!client) return;
    try {
      await client.request(text);
      setPanel("work");
      await loadFlow();
    } catch (e) {
      setError(String(e));
    }
  };

  const blocks = useMemo(() => skeleton?.nodes.filter((n) => n.type === "Block" && !n.parent) ?? [], [skeleton]);
  const layers = useMemo(() => {
    const byLayer = new Map<number, SkeletonNode[]>();
    for (const b of blocks) byLayer.set(b.layer, [...(byLayer.get(b.layer) ?? []), b]);
    return [...byLayer.entries()].sort((a, b) => b[0] - a[0]); // top layer first, core at the bottom
  }, [blocks]);

  return (
    <div className="app">
      <header>
        <span className="brand">TealPrint</span>
        <select
          className="project"
          value={projectId ?? ""}
          onChange={(e) => selectProject(e.target.value)}
          aria-label="專案"
        >
          {projects.length === 0 && <option value="">還沒有專案</option>}
          {projects.map((p) => (
            <option key={p.id} value={p.id} title={p.root}>
              {p.name}
              {p.selfHost ? "（自我託管）" : ""}
            </option>
          ))}
        </select>
        <button className="pill" onClick={addProject} title="選擇一個原始碼資料夾，交給 TealPrint 管理">
          ＋ 新增專案
        </button>
        <span className={connected ? "pill ok" : "pill"}>{connected ? "已連線" : "連線中…"}</span>
        {skeleton && <span className="pill">事件 #{skeleton.seq}</span>}
        {verified && <span className="pill">{verified}</span>}
        <button
          className={`pill check ${drift && drift.errors + drift.warnings === 0 ? "ok" : "warn"}`}
          onClick={() => setPanel("drift")}
          title="比對積木圖和實際程式碼"
        >
          {driftError ? "檢查無法執行" : !drift ? "檢查中…" : drift.errors + drift.warnings === 0 ? `積木與程式碼一致（${drift.files} 個檔案）` : `${drift.errors + drift.warnings} 個不一致`}
        </button>
        <span className="spacer" />
        <div className="switch" role="group" aria-label="檢視方式">
          <button className={mode === "3d" ? "on" : ""} onClick={() => setMode("3d")}>立體</button>
          <button className={mode === "2d" ? "on" : ""} onClick={() => setMode("2d")}>平面</button>
        </div>
      </header>
      {error && <div className="error">{error}</div>}
      <main>
        {mode === "3d" ? (
          <section className="scene" aria-label="立體積木圖">
            {projects.length === 0 && session ? (
              <div className="loading">還沒有專案。按「＋ 新增專案」選擇一個原始碼資料夾。</div>
            ) : skeleton && skeleton.nodes.every((n) => n.type !== "Block") ? (
              <div className="loading">這個專案還沒有積木圖。在右邊「工作」按「建立積木圖」：AI 會掃描程式碼提出積木圖，你批准後才建立。</div>
            ) : skeleton ? (
              <Suspense fallback={<div className="loading">載入立體畫面…</div>}>
                <BlockScene skeleton={skeleton} selected={selected} building={building} warnings={warnings} onSelect={select} onMove={move} />
              </Suspense>
            ) : (
              !error && <div className="loading">載入骨架…</div>
            )}
            <div className="scene-hint">拖曳積木移動 · 拖曳空白處旋轉 · 滾輪縮放 · 右鍵平移</div>
          </section>
        ) : (
        <section className="stack" aria-label="積木圖（依依賴層級堆疊）">
          {!skeleton && !error && <div className="loading">載入骨架…</div>}
          {layers.map(([layer, nodes]) => (
            <div className="layer" key={layer}>
              <span className="layer-label">L{layer}</span>
              <div className="layer-blocks">
                {nodes.map((n) => (
                  <BlockCard key={n.id} node={n} selected={selected === n.id} building={building.has(n.id)} onSelect={() => select(n.id)} />
                ))}
              </div>
            </div>
          ))}
        </section>
        )}
        <aside>
          <nav className="tabs" role="tablist">
            {PANELS.map(([key, label]) => (
              <button key={key} role="tab" aria-selected={panel === key} className={panel === key ? "on" : ""} onClick={() => setPanel(key)}>
                {label}
                {key === "work" && waiting > 0 && <span className="badge" title="等你處理">{waiting}</span>}
              </button>
            ))}
          </nav>
          {panel === "settings" && session ? (
            <Suspense fallback={<div className="loading">載入設定…</div>}>
              <SettingsPanel session={session} />
            </Suspense>
          ) : !client ? (
            <Legend />
          ) : panel === "project" ? (
            <ProjectPanel
              client={client}
              skeleton={skeleton}
              onChanged={() => session?.projects().then(setProjects)}
              onRemoved={async () => {
                if (!session) return;
                const list = await session.projects();
                setProjects(list);
                const next = list.find((p) => p.selfHost) ?? list[0];
                if (next) selectProject(next.id);
                else setProjectId(null);
                setPanel("work");
              }}
              onBuildBlueprint={() => setPanel("work")}
            />
          ) : panel === "work" ? (
            <FlowPanel client={client} skeleton={skeleton} flow={flow} buildEvents={buildEvents} reload={loadFlow} />
          ) : panel === "memory" ? (
            <MemoryPanel client={client} skeleton={skeleton} selected={selected} version={version} />
          ) : panel === "drift" ? (
            <DriftPanel report={drift} error={driftError} client={client} onSelect={(id) => select(areaOf(id))} />
          ) : selected ? (
            <DetailPanel id={selected} client={client} skeleton={skeleton} issues={issues} onRequest={sendRequest} />
          ) : (
            <Legend />
          )}
        </aside>
      </main>
    </div>
  );
}

function BlockCard({ node, selected, building, onSelect }: { node: SkeletonNode; selected: boolean; building: boolean; onSelect: () => void }) {
  return (
    <button
      className={`block ${node.provisional ? "provisional" : "confirmed"} ${node.status ?? ""} ${selected ? "selected" : ""} ${building ? "building" : ""}`}
      onClick={onSelect}
      title={node.id}
    >
      <span className="block-name">{node.name ?? node.id.slice(0, 8)}</span>
      <span className="block-meta">rev {node.revision}</span>
    </button>
  );
}

// Detail is the third loading layer: fetched only when a block is selected.
function DetailPanel(props: {
  id: string;
  client: CoreClient;
  skeleton: Skeleton | null;
  issues: Map<string, DriftFinding[]>;
  onRequest: (text: string) => void;
}) {
  const { id, client, skeleton, issues } = props;
  const [detail, setDetail] = useState<NodeDetail | null>(null);
  const [handling, setHandling] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const names = useRef(new Map<string, string>());
  names.current = new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.type]) ?? []);
  const rev = skeleton?.nodes.find((n) => n.id === id)?.revision;

  useEffect(() => {
    const abort = new AbortController();
    setErr(null);
    client
      .node(id, abort.signal)
      .then(setDetail)
      .catch((e) => !abort.signal.aborted && setErr(String(e)));
    return () => abort.abort();
  }, [id, rev, client]);

  if (err) return <div className="error">{err}</div>;
  if (!detail || detail.node.id !== id) return <div className="loading">載入細節…</div>;
  const a = detail.node.attrs;
  const status = skeleton?.nodes.find((n) => n.id === id)?.status as Status | undefined;
  const inner = skeleton?.nodes.filter((n) => n.parent === id) ?? [];
  const self = skeleton?.nodes.find((n) => n.id === id);
  const resolve = (n: SkeletonNode) =>
    skeleton && (
      <ResolveBox client={client} skeleton={skeleton} node={n} findings={issues.get(n.id) ?? []} onRequest={props.onRequest} onDone={() => setHandling(null)} />
    );
  const pending = inner.filter((n) => issues.has(n.id)).length;
  return (
    <div className="detail">
      <h2>{String(a.name ?? id)}</h2>
      <p>{String(a.description ?? "")}</p>
      {pending > 0 && <div className="warn-box">⚠ 有 {pending} 項需要你處理，按下面的 ⚠ 打開。</div>}
      {self && issues.has(id) && resolve(self)}
      <dl>
        <dt>狀態</dt>
        <dd>{status ? STATUS_TEXT[status] : "—"}</dd>
        <dt>確認</dt>
        <dd>{detail.node.provisional ? `暫定（${detail.node.actor}）` : "已確認"}</dd>
        <dt>Revision</dt>
        <dd>{detail.node.revision}</dd>
      </dl>
      {inner.length > 0 && (
        <>
          <h3>內部功能</h3>
          <ul className="features">
            {inner.map((n) => (
              <li key={n.id} className={n.status}>
                <span className="dot" /> {n.name}
                {issues.has(n.id) && (
                  <button className="warn-btn" onClick={() => setHandling(handling === n.id ? null : n.id)} title="需要你處理">
                    ⚠
                  </button>
                )}
                <span className="state">{STATUS_TEXT[(n.status ?? "planned") as Status]}</span>
                {n.missing && n.missing.length > 0 && <div className="missing">還缺：{n.missing.join("、")}</div>}
                {handling === n.id && resolve(n)}
              </li>
            ))}
          </ul>
        </>
      )}
      <h3>建立在</h3>
      <ul>
        {detail.outgoing.filter((e) => e.type === "depends_on").map((e) => (
          <li key={e.id}>
            {names.current.get(e.to) ?? e.to}
          </li>
        ))}
      </ul>
      <h3>支撐</h3>
      <ul>
        {detail.incoming.filter((e) => e.type === "depends_on").map((e) => (
          <li key={e.id}>{names.current.get(e.from) ?? e.from}</li>
        ))}
      </ul>
      <h3>對應的程式碼</h3>
      <ul className="code">
        {detail.outgoing.filter((e) => e.type === "binds").map((e) => (
          <li key={e.id}>{names.current.get(e.to) ?? e.to}</li>
        ))}
        {!detail.outgoing.some((e) => e.type === "binds") && <li className="hint">{inner.length > 0 ? "見內部功能" : "還沒有（只有圖紙）"}</li>}
      </ul>
    </div>
  );
}

function DriftPanel(props: { report: DriftReport | null; error: string | null; client: CoreClient; onSelect: (block: string) => void }) {
  const { report, error } = props;
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  if (error) return <div className="error">{error}</div>;
  if (!report) return <div className="loading">檢查中…</div>;
  const unowned = report.findings.filter((f) => f.kind === "unowned_file").length;
  const adopt = async () => {
    setBusy(true);
    try {
      const r = await props.client.adopt();
      setNote(r.adopted ? `標出了 ${r.adopted} 個暫定積木，在「圖紙上沒有的程式碼」裡` : "積木圖還是空的：請先到「工作」建立積木圖");
    } catch (e) {
      setNote(String(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="detail drift">
      <h2>積木與程式碼比對</h2>
      <p className="hint">
        掃描 {report.files} 個檔案：{report.errors} 個錯誤、{report.warnings} 個警告。點有積木的項目可以打開它處理。
      </p>
      {unowned > 0 && (
        <div className="row">
          <button disabled={busy} onClick={adopt} title="每個資料夾一個半透明的暫定積木；不處理而繼續施工就會轉成確定">
            把 {unowned} 個沒有歸屬的檔案標成暫定積木
          </button>
        </div>
      )}
      {note && <p className="hint">{note}</p>}
      {report.findings.length === 0 && <p>每個檔案都有對應的功能積木，狀態與依賴也和程式碼一致。</p>}
      <ul className="findings">
        {report.findings.map((f, i) => (
          <li key={i} className={`${f.severity} ${f.block ? "link-row" : ""}`} onClick={() => f.block && props.onSelect(f.block)}>
            {f.message}
          </li>
        ))}
      </ul>
    </div>
  );
}

function Legend() {
  return (
    <div className="legend">
      <h3>說明</h3>
      <p>每個積木是一項功能，依依賴層級堆疊，越核心越底層。點選積木看細節，拖曳可以移動擺放位置。</p>
      <p>
        <span className="swatch confirmed" /> 已施工　<span className="swatch partial" /> 部分施工　<span className="swatch planned" /> 只有圖紙　<span className="swatch provisional" /> 暫定
      </p>
      <p className="hint">施工中的積木會發光，旁邊的圓環順時鐘顯示進度。</p>
      <p className="hint">📌 表示你手動擺放過，版面不會再移動它。</p>
    </div>
  );
}

function round(v: number) {
  return Math.round(v * 100) / 100;
}
