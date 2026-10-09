import { Fragment, type ReactNode, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Connection as getConnection, PickFolder } from "../bindings/tealprint/desktop/core";
import { ActionEvent, CoreSession, DriftReport, Flow, ProjectInfo, Skeleton, SkeletonNode, StreamEvent } from "./api/client";
import FlowPanel, { latestProgress, waitingOnUser } from "./FlowPanel";
import MemoryPanel from "./MemoryPanel";
import ProjectPanel from "./ProjectPanel";
import { issuesByBlock } from "./ResolveBox";
import SessionView from "./SessionView";
import AskLevel from "./workbench/AskLevel";
import BlockEditor from "./workbench/BlockEditor";
import BlockChat from "./workbench/BlockChat";
import DocEditor from "./workbench/DocEditor";
import Explorer from "./workbench/Explorer";
import CommandPalette, { Command, PaletteMode, QuickItem } from "./workbench/CommandPalette";
import { OutputPanel, ProblemsPanel, UsagePanel, Welcome } from "./workbench/Panels";
import * as G from "./workbench/groups";
import { Tab, tabKey } from "./workbench/groups";
import {
  IconBell,
  IconBlocks,
  IconBuild,
  IconChat,
  IconClose,
  IconCube,
  IconError,
  IconGear,
  IconHand,
  IconLayers,
  IconMemory,
  IconPanel,
  IconPlug,
  IconProject,
  IconSearch,
  IconSettingsFile,
  IconSidebar,
  IconSplit,
  IconSync,
  IconTheme,
  IconWarning,
  StatusDot,
} from "./workbench/Icons";

// The workbench, laid out like VS Code: title bar with the command centre,
// activity bar, side bar (blocks, construction, memory, project), editor
// tabs (the block graph, blocks, construction conversations, settings), the
// bottom panel (problems, output, usage) and the status bar. Ctrl+Shift+P
// opens the command palette; Ctrl+P opens a block by name.

const BlockScene = lazy(() => import("./view3d/BlockScene"));
import type { Inside, LineView } from "./view3d/BlockScene";
import type { Batch } from "./api/client";

/** How deep the 3D view opens blocks for now (spec 13.1: 1–2 levels). */
const MAX_OPEN = 2;
const SettingsPanel = lazy(() => import("./SettingsPanel"));

type Activity = "blocks" | "work" | "memory" | "project";
type PanelTab = "problems" | "output" | "usage";
type Theme = "dark" | "light";

const STATUS_TEXT: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在（虛線）" };
const LEVEL_TEXT: Record<string, string> = { strict: "嚴格", standard: "標準", trusted: "信任" };

// Per-viewer conveniences (layout, theme, last project); the app works without them.
function load<T>(key: string, fallback: T): T {
  try {
    const v = localStorage.getItem("tealprint." + key);
    return v === null ? fallback : (JSON.parse(v) as T);
  } catch {
    return fallback;
  }
}
function save(key: string, value: unknown) {
  try {
    localStorage.setItem("tealprint." + key, JSON.stringify(value));
  } catch {
    // not saved: fine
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
  const [highlight, setHighlight] = useState<string[]>([]);
  const [verified, setVerified] = useState<{ ok: boolean; text: string } | null>(null);
  const [mode, setMode] = useState<"3d" | "2d">(load("mode", "3d"));
  const [drift, setDrift] = useState<DriftReport | null>(null);
  const [driftError, setDriftError] = useState<string | null>(null);
  const [version, setVersion] = useState(0);
  const [flow, setFlow] = useState<Flow | null>(null);
  const [buildEvents, setBuildEvents] = useState<ActionEvent[]>([]);
  const [streamLog, setStreamLog] = useState<(StreamEvent & { at: string })[]>([]);
  const [handLevel, setHandLevel] = useState<string>("standard");
  const [modelLabel, setModelLabel] = useState<string>("");
  const [projectCost, setProjectCost] = useState<number | null>(null);

  // Layout (VS Code-like).
  const [theme, setTheme] = useState<Theme>(load("theme", "dark"));
  const [activity, setActivity] = useState<Activity>(load("activity", "blocks"));
  const [sidebar, setSidebar] = useState<boolean>(load("sidebar", true));
  const [sidebarWidth, setSidebarWidth] = useState<number>(load("sidebarWidth", 320));
  const [panel, setPanel] = useState<boolean>(load("panel", false));
  const [panelTab, setPanelTab] = useState<PanelTab>("problems");
  const [panelHeight, setPanelHeight] = useState<number>(load("panelHeight", 220));
  // Editor groups side by side (VS Code's split editor); see workbench/groups.ts.
  const [layout, setLayout] = useState<G.Layout>(G.single([{ kind: "graph" }]));
  // A tab being dragged, and where it would land.
  const [dragTab, setDragTab] = useState<string | null>(null);
  const [dropAt, setDropAt] = useState<{ group: number; zone: "left" | "right" | "center" } | null>(null);
  const [palette, setPalette] = useState<{ mode: PaletteMode; items?: QuickItem[] } | null>(null);
  // Blocks opened in the 3D view, outermost first, and what is inside the innermost.
  const [openPath, setOpenPath] = useState<string[]>([]);
  const [inside, setInside] = useState<Inside | "loading" | null>(null);
  // Which lines the 3D view draws (spec 13.1), and the batch shown.
  const [lineView, setLineView] = useState<LineView>("deps");
  const [batchUnit, setBatchUnit] = useState<"request" | "message">("request");
  const [batches, setBatches] = useState<Batch[]>([]);
  const [batchId, setBatchId] = useState<string | null>(null);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    save("theme", theme);
  }, [theme]);
  useEffect(() => save("activity", activity), [activity]);
  useEffect(() => save("sidebar", sidebar), [sidebar]);
  useEffect(() => save("sidebarWidth", sidebarWidth), [sidebarWidth]);
  useEffect(() => save("panel", panel), [panel]);
  useEffect(() => save("panelHeight", panelHeight), [panelHeight]);
  useEffect(() => save("mode", mode), [mode]);

  // Tabs.
  // The graph opens in the first group; a block's properties, conversations
  // and settings open beside it on the right (the user's layout, 2026-10-09).
  const openTab = useCallback((t: Tab) => setLayout((l) => G.open(l, t)), []);
  const closeTab = (key: string) => setLayout((l) => G.close(l, key));
  const openBlock = (id: string) => openTab({ kind: "block", id });
  const isOpen = (kind: Tab["kind"]) => layout.groups.some((g) => G.activeTab(g)?.kind === kind);
  // The block shown in the 3D view as selected: the focused group's, else any group's.
  const selected = (() => {
    const shown = [G.activeTab(layout.groups[layout.focus]), ...layout.groups.map(G.activeTab)];
    const b = shown.find((t) => t?.kind === "block");
    return b && b.kind === "block" ? b.id : null;
  })();

  const showActivity = (a: Activity) => {
    if (sidebar && activity === a) setSidebar(false);
    else {
      setActivity(a);
      setSidebar(true);
    }
  };

  const opened = useRef<string | null>(null);
  const loadFlow = async () => {
    if (!client) return;
    const f = await client.flow();
    setFlow(f);
    const building = f.changeSets.find((c) => c.attrs.status === "approved" || c.attrs.status === "building");
    // A construction that just started opens its conversation once.
    if (building && opened.current !== building.id) {
      opened.current = building.id;
      openTab({ kind: "session", id: building.id });
    }
    setBuildEvents(building ? await client.actions(building.id) : []);
  };

  // Dragging a block stores its position as a manual setting; layout never moves it again.
  const move = async (node: SkeletonNode, x: number, z: number) => {
    if (!client) return;
    try {
      await client.commands([{ type: "UpdateNode", expectedRevision: node.revision, payload: { id: node.id, attrs: { position: [round(x), round(z)] } } }]);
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
        const last = load<string | null>("lastProject", null);
        const pick = list.find((p) => p.id === last) ?? list.find((p) => p.selfHost) ?? list[0];
        if (pick) setProjectId(pick.id);
        else setLayout(G.single([{ kind: "welcome" }]));
      })
      .catch((e) => setError(String(e)));
  }, []);

  const selectProject = (id: string) => {
    save("lastProject", id);
    setProjectId(id);
    setSkeleton(null);
    setDrift(null);
    setVerified(null);
    setFlow(null);
    setBuildEvents([]);
    setStreamLog([]);
    setLayout(G.single([{ kind: "graph" }]));
  };

  const addProject = async () => {
    if (!session) return;
    try {
      const folder = await PickFolder();
      if (!folder) return;
      const name = folder.split(/[\\/]/).filter(Boolean).pop() ?? folder;
      const created = await session.createProject(name, folder);
      setProjects(await session.projects());
      selectProject(created.id);
      setActivity("project"); // check Git, tests and the blueprint first
      setSidebar(true);
    } catch (e) {
      setError(String(e));
    }
  };

  // Load the skeleton first, then follow the stream; refetch (debounced) on change.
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
    client.verify().then((v) => setVerified({ ok: v.ok, text: v.ok ? `${v.verified} 筆事件驗證通過` : `驗證失敗：${v.error}` }));
    const stop = client.stream(
      0,
      (e) => {
        const at = new Date().toLocaleTimeString("zh-TW", { hour12: false });
        setStreamLog((log) => (log.length > 2000 ? [...log.slice(-1500), { ...e, at }] : [...log, { ...e, at }]));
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

  // Status bar facts: the builder's permission level, the model, the cost so far.
  useEffect(() => {
    client
      ?.setup()
      .then((s) => setHandLevel(s.project.handLevel || "standard"))
      .catch(() => {});
    client
      ?.usage()
      .then((u) => setProjectCost(u.cost))
      .catch(() => {});
  }, [client, version]);
  useEffect(() => {
    session
      ?.llmSettings()
      .then((s) => {
        const provider = s.routes.build?.provider || s.default;
        const p = s.providers.find((x) => x.name === provider);
        const preset = s.presets.find((x) => x.service === provider && x.model === p?.model);
        setModelLabel(preset?.label ?? p?.model ?? (provider ? provider : "還沒設定模型"));
      })
      .catch(() => {});
  }, [session, version]);

  // Feature areas under construction glow with their progress (spec 13.1).
  const buildingCS = flow?.changeSets.find((c) => c.attrs.status === "approved" || c.attrs.status === "building") ?? null;
  const { value: buildProgress } = latestProgress(buildEvents);
  const building = useMemo(() => {
    const out = new Map<string, number>();
    if (!buildingCS || !skeleton) return out;
    const parent = new Map(skeleton.nodes.map((n) => [n.id, n.parent]));
    const area = (id: string) => {
      for (let i = 0; i < 32 && parent.get(id); i++) id = parent.get(id)!;
      return id;
    };
    for (const it of buildingCS.attrs.items ?? []) out.set(area(it.block), buildProgress);
    for (const id of buildingCS.attrs.createdBlocks ?? []) out.set(area(id), buildProgress);
    return out;
  }, [buildingCS, buildProgress, skeleton]);
  const waiting = waitingOnUser(flow);

  // Drift findings you can handle, per block (spec 9).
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
  const names = useMemo(() => new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []), [skeleton]);
  const [docNames, setDocNames] = useState<Map<string, string>>(new Map());
  useEffect(() => {
    client
      ?.docs()
      .then((d) => setDocNames(new Map(d.documents.map((x) => [x.id, x.name]))))
      .catch(() => {});
  }, [client, version]);

  // Opening a block loads its inside on demand (the third loading layer):
  // nothing inside is drawn until its detail has arrived.
  useEffect(() => {
    const id = openPath[openPath.length - 1];
    if (!id || !client) {
      setInside(null);
      return;
    }
    setInside("loading");
    const abort = new AbortController();
    client
      .node(id, abort.signal)
      .then((d) => {
        const kids = new Set(d.outgoing.filter((e) => e.type === "contains").map((e) => e.to));
        const nodes = skeleton?.nodes.filter((n) => kids.has(n.id)) ?? [];
        const hasKids = new Set(skeleton?.nodes.filter((n) => n.parent).map((n) => n.parent!) ?? []);
        setInside({
          id,
          nodes,
          edges: skeleton?.edges.filter((e) => kids.has(e.from) && kids.has(e.to)) ?? [],
          openable: new Set(openPath.length < MAX_OPEN ? nodes.filter((n) => hasKids.has(n.id)).map((n) => n.id) : []),
        });
      })
      .catch(() => !abort.signal.aborted && setOpenPath((p) => p.slice(0, -1)));
    return () => abort.abort();
  }, [openPath, client, skeleton?.seq]);
  useEffect(() => {
    if (lineView !== "batch" || !client) return;
    client
      .batches(batchUnit)
      .then((b) => {
        setBatches(b);
        setBatchId((cur) => (cur && b.some((x) => x.id === cur) ? cur : (b[0]?.id ?? null)));
      })
      .catch(() => setBatches([]));
  }, [lineView, batchUnit, client, version]);
  const mismatched = useMemo(() => skeleton?.nodes.filter((n) => n.docMismatch) ?? [], [skeleton]);
  // Focus (spec 5.4): the blocks just built and the ones you pointed at; temporary.
  const [focus, setFocus] = useState<string[]>([]);
  useEffect(() => {
    if (!client) return setFocus([]);
    client
      .focus()
      .then(setFocus)
      .catch(() => setFocus([]));
  }, [client, flow, version]);
  const focused = useMemo(() => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    const out = new Set<string>();
    for (let id of focus) {
      out.add(id);
      for (let i = 0; i < 32 && parent.get(id); i++) out.add((id = parent.get(id)!));
    }
    return out;
  }, [focus, skeleton]);
  const openInScene = (id: string) => setOpenPath((p) => (p.length < MAX_OPEN && !p.includes(id) ? [...p, id] : p));
  const closeInScene = () => setOpenPath((p) => p.slice(0, -1));
  const issueCounts = useMemo(() => new Map([...issues.entries()].map(([id, f]) => [id, Math.max(1, f.length)])), [issues]);

  // A removed block's tab closes.
  useEffect(() => {
    if (!skeleton) return;
    const ids = new Set(skeleton.nodes.map((n) => n.id));
    setLayout((l) => G.retain(l, (t) => (t.kind !== "block" && t.kind !== "chat") || ids.has(t.id)));
  }, [skeleton]);

  const sendRequest = async (text: string, scope?: string[]) => {
    if (!client) return;
    try {
      await client.request(text, scope);
      setActivity("work");
      setSidebar(true);
      await loadFlow();
    } catch (e) {
      setError(String(e));
    }
  };
  // 施工 on a dashed block (spec 13.1): the click is the approval.
  const buildBlock = async (id: string) => {
    if (!client) return;
    const name = names.get(id) ?? id;
    try {
      await client.buildBlock(`施工「${name}」：把這個還不存在的功能做出來。`, id);
      setActivity("work");
      setSidebar(true);
      await loadFlow();
    } catch (e) {
      setError(String(e));
    }
  };
  const buildBlueprint = () => sendRequest("請掃描這個專案的程式碼，依功能建立積木圖：功能區與裡面的功能，並把每個檔案歸屬到對應的功能。");

  const blocks = useMemo(() => skeleton?.nodes.filter((n) => n.type === "Block" && !n.parent) ?? [], [skeleton]);
  const layers = useMemo(() => {
    const byLayer = new Map<number, SkeletonNode[]>();
    for (const b of blocks) byLayer.set(b.layer, [...(byLayer.get(b.layer) ?? []), b]);
    return [...byLayer.entries()].sort((a, b) => b[0] - a[0]);
  }, [blocks]);
  const project = projects.find((p) => p.id === projectId);

  // The palette: blocks by name, and commands.
  const blockItems: QuickItem[] = useMemo(() => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    return (skeleton?.nodes ?? [])
      .filter((n) => n.type === "Block")
      .map((n) => ({
        id: n.id,
        label: n.name ?? n.id,
        detail: [parent.get(n.id) ? names.get(parent.get(n.id)!) : "功能區", n.status ? STATUS_TEXT[n.status] : ""].filter(Boolean).join(" · "),
        run: () => openBlock(n.id),
      }));
  }, [skeleton, names]);
  const projectItems: QuickItem[] = projects.map((p) => ({ id: p.id, label: p.name, detail: p.root, run: () => selectProject(p.id) }));
  const ask = (prompt: string, placeholder: string, onSubmit: (t: string) => void) => setPalette({ mode: { kind: "input", prompt, placeholder, onSubmit } });

  const commands: Command[] = [
    { id: "graph", category: "檢視", label: "開啟積木圖", run: () => openTab({ kind: "graph" }) },
    { id: "mode", category: "檢視", label: mode === "3d" ? "切換成平面積木圖" : "切換成立體積木圖", run: () => setMode(mode === "3d" ? "2d" : "3d") },
    { id: "sidebar", category: "檢視", label: "顯示或隱藏側邊欄", keys: "Ctrl+B", run: () => setSidebar((v) => !v) },
    { id: "panel", category: "檢視", label: "顯示或隱藏面板", keys: "Ctrl+J", run: () => setPanel((v) => !v) },
    { id: "problems", category: "檢視", label: "顯示問題（積木與程式碼比對）", run: () => (setPanel(true), setPanelTab("problems")) },
    { id: "output", category: "檢視", label: "顯示輸出（事件）", run: () => (setPanel(true), setPanelTab("output")) },
    { id: "usage", category: "檢視", label: "顯示用量與花費", run: () => (setPanel(true), setPanelTab("usage")) },
    { id: "explorer", category: "檢視", label: "顯示積木", run: () => (setActivity("blocks"), setSidebar(true)) },
    { id: "work", category: "檢視", label: "顯示施工", run: () => (setActivity("work"), setSidebar(true)) },
    { id: "memory", category: "檢視", label: "顯示工程記憶", run: () => (setActivity("memory"), setSidebar(true)) },
    { id: "welcome", category: "說明", label: "歡迎與快捷鍵", run: () => openTab({ kind: "welcome" }) },
    {
      id: "doc",
      category: "專案",
      label: "開啟工作文檔",
      run: () =>
        client?.docs().then((d) => {
          const p = d.documents.find((x) => x.kind === "project");
          if (p) openTab({ kind: "doc", id: p.id });
          else (setActivity("project"), setSidebar(true));
        }),
    },
    { id: "settings", category: "偏好", label: "開啟設定（AI 模型與 API key）", keys: "Ctrl+,", run: () => openTab({ kind: "settings" }) },
    { id: "dark", category: "偏好", label: "色彩主題：深色（Dark Modern）", run: () => setTheme("dark") },
    { id: "light", category: "偏好", label: "色彩主題：淺色（Light Modern）", run: () => setTheme("light") },
    { id: "add", category: "專案", label: "新增專案…", run: addProject },
    { id: "switch", category: "專案", label: "切換專案…", run: () => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectItems }) },
    { id: "projectSettings", category: "專案", label: "專案設定（Git、測試、施工者權限、版本）", run: () => (setActivity("project"), setSidebar(true)) },
    { id: "open", category: "積木", label: "開啟積木…", keys: "Ctrl+P", run: () => setPalette({ mode: { kind: "quick", prefix: "" } }) },
    { id: "adopt", category: "積木", label: "把沒有歸屬的檔案標成暫定積木", run: () => client?.adopt().then(() => setVersion((v) => v + 1)) },
    { id: "request", category: "施工", label: "送出需求…", run: () => ask("送出需求：TealPrint 會先整理成提案，你批准後才施工", "說明你想做什麼", (t) => sendRequest(t)) },
    { id: "blueprint", category: "施工", label: "建立積木圖", run: buildBlueprint },
    ...(buildingCS
      ? [
          { id: "stop", category: "施工", label: "停止施工", run: () => client?.stop(buildingCS.id) },
          { id: "conversation", category: "施工", label: "開啟目前施工的對話", run: () => openTab({ kind: "session", id: buildingCS.id }) },
        ]
      : []),
    {
      id: "constraint",
      category: "記憶",
      label: "記下一個限制…",
      run: () => ask("工程限制：之後每次提案與施工都會遵守", "例如：核心資料不能依賴網路", (t) => client?.addMemory("Constraint", t, []).then(() => setVersion((v) => v + 1))),
    },
    {
      id: "future",
      category: "記憶",
      label: "記下一個未來方向…",
      run: () => ask("未來方向：做架構決策時會提醒", "例如：未來要支援多人連線", (t) => client?.addMemory("FutureDirection", t, []).then(() => setVersion((v) => v + 1))),
    },
  ];

  // Keyboard shortcuts, like VS Code's.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const ctrl = e.ctrlKey || e.metaKey;
      if ((ctrl && e.shiftKey && e.key.toLowerCase() === "p") || e.key === "F1") {
        e.preventDefault();
        setPalette({ mode: { kind: "quick", prefix: ">" } });
      } else if (ctrl && !e.shiftKey && e.key.toLowerCase() === "p") {
        e.preventDefault();
        setPalette({ mode: { kind: "quick", prefix: "" } });
      } else if (ctrl && e.key.toLowerCase() === "b") {
        e.preventDefault();
        setSidebar((v) => !v);
      } else if (ctrl && e.key.toLowerCase() === "j") {
        e.preventDefault();
        setPanel((v) => !v);
      } else if (ctrl && e.key.toLowerCase() === "w") {
        e.preventDefault();
        const g = layout.groups[layout.focus];
        if (g?.active) closeTab(g.active);
      } else if (ctrl && e.key === "Tab") {
        e.preventDefault();
        setLayout((l) => G.cycle(l, e.shiftKey ? -1 : 1));
      } else if (ctrl && e.key === "\\") {
        // Split: the active tab moves to a new group on the right.
        e.preventDefault();
        const g = layout.groups[layout.focus];
        if (g?.active) setLayout((l) => G.split(l, g.active, l.focus, "right"));
      } else if (ctrl && !e.shiftKey && /^[1-4]$/.test(e.key)) {
        const i = Number(e.key) - 1;
        if (layout.groups[i]) {
          e.preventDefault();
          setLayout((l) => ({ ...l, focus: i }));
        }
      } else if (e.key === "Escape" && openPath.length > 0 && !palette && !(e.target instanceof HTMLTextAreaElement) && !(e.target instanceof HTMLInputElement)) {
        closeInScene();
      } else if (ctrl && e.key === ",") {
        e.preventDefault();
        openTab({ kind: "settings" });
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [layout, openPath, palette]);

  // Sash dragging for the side bar width and the panel height.
  const drag = (axis: "x" | "y") => (e: React.MouseEvent) => {
    e.preventDefault();
    const start = axis === "x" ? e.clientX : e.clientY;
    const from = axis === "x" ? sidebarWidth : panelHeight;
    const onMove = (m: MouseEvent) => {
      const d = (axis === "x" ? m.clientX : m.clientY) - start;
      if (axis === "x") setSidebarWidth(Math.max(200, Math.min(640, from + d)));
      else setPanelHeight(Math.max(100, Math.min(window.innerHeight - 200, from - d)));
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      document.body.classList.remove("dragging");
    };
    document.body.classList.add("dragging");
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const tabTitle = (t: Tab) => {
    switch (t.kind) {
      case "graph":
        return { icon: mode === "3d" ? <IconCube size={14} /> : <IconLayers size={14} />, title: "積木圖" };
      case "welcome":
        return { icon: <IconBlocks size={14} />, title: "歡迎" };
      case "settings":
        return { icon: <IconSettingsFile size={14} />, title: "設定" };
      case "block": {
        const n = skeleton?.nodes.find((x) => x.id === t.id);
        return { icon: <StatusDot status={n?.status} provisional={n?.provisional} />, title: n?.name ?? "積木" };
      }
      case "session": {
        const cs = flow?.changeSets.find((c) => c.id === t.id);
        return { icon: <IconChat size={14} />, title: cs ? `對話：${cs.attrs.goal}` : "對話" };
      }
      case "doc":
        return { icon: <IconSettingsFile size={14} />, title: docNames.get(t.id) ?? "工作文檔" };
      case "chat": {
        const n = skeleton?.nodes.find((x) => x.id === t.id);
        return { icon: <IconChat size={14} />, title: `積木對話：${n?.name ?? "積木"}` };
      }
    }
  };

  // Breadcrumbs for a block: project › area › feature.
  const crumbsOf = (tab: Tab | null) => {
    if (tab?.kind !== "block") return null;
    const chain: SkeletonNode[] = [];
    const byId = new Map(skeleton?.nodes.map((n) => [n.id, n]) ?? []);
    for (let cur = byId.get(tab.id), i = 0; cur && i < 32; cur = cur.parent ? byId.get(cur.parent) : undefined, i++) chain.unshift(cur);
    return chain;
  };

  // Dragging tabs between groups (drop on a tab, a tab bar, or an editor's
  // edge to split it).
  const endDrag = () => {
    setDragTab(null);
    setDropAt(null);
  };
  // The sash between groups i and i+1.
  const groupsRef = useRef<HTMLDivElement>(null);
  const resizeGroups = (i: number) => (e: React.MouseEvent) => {
    e.preventDefault();
    let last = e.clientX;
    const width = groupsRef.current?.getBoundingClientRect().width || window.innerWidth;
    const onMove = (m: MouseEvent) => {
      const dx = m.clientX - last;
      last = m.clientX;
      setLayout((l) => G.resize(l, i, dx / width));
    };
    const onUp = () => {
      window.removeEventListener("mousemove", onMove);
      window.removeEventListener("mouseup", onUp);
      document.body.classList.remove("dragging");
    };
    document.body.classList.add("dragging");
    window.addEventListener("mousemove", onMove);
    window.addEventListener("mouseup", onUp);
  };

  const hasBlocks = !!skeleton?.nodes.some((n) => n.type === "Block");
  const graphGroup = layout.groups.findIndex((g) => g.tabs.some((t) => t.kind === "graph"));
  const sceneKept = hasBlocks && graphGroup >= 0;
  const sceneShown = sceneKept && mode === "3d" && G.activeTab(layout.groups[graphGroup])?.kind === "graph";

  const editor = (tab: Tab | null) => {
    if (!tab) return <div className="editor-empty"><IconBlocks size={96} /><div>Ctrl+P 開啟積木 · Ctrl+Shift+P 命令選單</div></div>;
    switch (tab.kind) {
      case "welcome":
        return (
          <Welcome
            projects={projects}
            onAdd={addProject}
            onOpen={selectProject}
            onPalette={() => setPalette({ mode: { kind: "quick", prefix: ">" } })}
            onSettings={() => openTab({ kind: "settings" })}
          />
        );
      case "settings":
        return session ? (
          <div className="editor-page">
            <Suspense fallback={<div className="editor-message">載入設定…</div>}>
              <SettingsPanel session={session} />
            </Suspense>
          </div>
        ) : null;
      case "block":
        return client ? (
          <div className="editor-page wide" key={tab.id}>
            <BlockEditor
              id={tab.id}
              client={client}
              skeleton={skeleton}
              issues={issues}
              onRequest={sendRequest}
              onHighlight={setHighlight}
              onSelectBlock={openBlock}
              onBuild={buildBlock}
              onOpenDoc={(doc) => openTab({ kind: "doc", id: doc })}
              onOpenChat={() => openTab({ kind: "chat", id: tab.id })}
              onOpenWork={() => {
                setActivity("work");
                setSidebar(true);
                loadFlow().catch(() => {});
              }}
            />
          </div>
        ) : null;
      case "chat": {
        const n = skeleton?.nodes.find((x) => x.id === tab.id);
        return client ? (
          <BlockChat
            key={tab.id}
            blockId={tab.id}
            name={n?.name ?? tab.id}
            client={client}
            flow={flow}
            version={version}
            onOpenSession={(id) => openTab({ kind: "session", id })}
            onOpenWork={() => {
              setActivity("work");
              setSidebar(true);
              loadFlow().catch(() => {});
            }}
          />
        ) : null;
      }
      case "doc":
        return client ? (
          <div className="editor-page wide" key={tab.id}>
            <DocEditor id={tab.id} client={client} skeleton={skeleton} version={version} onSelectBlock={openBlock} onHighlight={setHighlight} />
          </div>
        ) : null;
      case "session": {
        const cs = flow?.changeSets.find((c) => c.id === tab.id);
        return client && session && flow && cs ? (
          <SessionView
            client={client}
            session={session}
            cs={cs}
            flow={flow}
            names={names}
            version={version}
            onClose={() => closeTab(tabKey(tab))}
            onOpenBlock={openBlock}
            onHighlight={setHighlight}
            onChanged={loadFlow}
          />
        ) : (
          <div className="editor-message">載入對話…</div>
        );
      }
      case "graph":
        if (projects.length === 0 && session) return <Welcome projects={projects} onAdd={addProject} onOpen={selectProject} onPalette={() => setPalette({ mode: { kind: "quick", prefix: ">" } })} onSettings={() => openTab({ kind: "settings" })} />;
        if (skeleton && skeleton.nodes.every((n) => n.type !== "Block"))
          return (
            <div className="editor-empty">
              <IconBlocks size={96} />
              <div>這個專案還沒有積木圖。</div>
              <button className="vsc-button" onClick={buildBlueprint}>
                建立積木圖
              </button>
              <div className="hint">AI 會掃描程式碼提出積木圖，你批准後才建立。</div>
            </div>
          );
        if (!skeleton) return <div className="editor-message">{error ? "" : "載入積木圖…"}</div>;
        // The 3D view stays mounted behind other tabs (see sceneKept below).
        return mode === "3d" ? null : (
          <section className="stack" aria-label="積木圖（依依賴層級堆疊）">
            {layers.map(([layer, nodes]) => (
              <div className="layer" key={layer}>
                <span className="layer-label">L{layer}</span>
                <div className="layer-blocks">
                  {nodes.map((n) => (
                    <button
                      key={n.id}
                      className={`block ${n.provisional ? "provisional" : "confirmed"} ${n.status ?? ""} ${building.has(n.id) ? "building" : ""} ${highlight.map(areaOf).includes(n.id) ? "lit" : ""}`}
                      onClick={() => openBlock(n.id)}
                    >
                      <span className="block-name">{n.name ?? n.id.slice(0, 8)}</span>
                      <span className="block-meta">
                        {n.status ? STATUS_TEXT[n.status] : ""}
                        {warnings.get(n.id) ? ` · ⚠ ${warnings.get(n.id)}` : ""}
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            ))}
          </section>
        );
    }
  };

  const sidebarView = () => {
    if (!client)
      return (
        <div className="view">
          <div className="view-header">TealPrint</div>
          <div className="view-empty">
            還沒有開啟專案。
            <button className="vsc-button" onClick={addProject}>
              新增專案
            </button>
          </div>
        </div>
      );
    switch (activity) {
      case "blocks":
        return (
          <Explorer
            projectName={project?.name ?? ""}
            skeleton={skeleton}
            issues={issues}
            building={building}
            activeBlock={selected}
            focused={focused}
            onOpen={openBlock}
            onHighlight={setHighlight}
            onBuildBlueprint={buildBlueprint}
          />
        );
      case "work":
        return (
          <div className="view">
            <div className="view-header">施工</div>
            <div className="view-body">
              <FlowPanel
                client={client}
                skeleton={skeleton}
                flow={flow}
                buildEvents={buildEvents}
                reload={loadFlow}
                onHighlight={setHighlight}
                onOpenSession={(id) => openTab({ kind: "session", id })}
              />
            </div>
          </div>
        );
      case "memory":
        return (
          <div className="view">
            <div className="view-header">工程記憶</div>
            <div className="view-body">
              <MemoryPanel client={client} skeleton={skeleton} selected={selected} version={version} />
            </div>
          </div>
        );
      case "project":
        return (
          <div className="view">
            <div className="view-header">專案</div>
            <div className="view-body">
              <ProjectPanel
                client={client}
                session={session!}
                skeleton={skeleton}
                onChanged={() => session?.projects().then(setProjects)}
                onRemoved={async () => {
                  if (!session) return;
                  const list = await session.projects();
                  setProjects(list);
                  const next = list.find((p) => p.selfHost) ?? list[0];
                  if (next) selectProject(next.id);
                  else setProjectId(null);
                }}
                onBuildBlueprint={() => (setActivity("work"), buildBlueprint())}
                onOpenDoc={(id) => openTab({ kind: "doc", id })}
                version={version}
              />
            </div>
          </div>
        );
    }
  };

  const activities: [Activity, string, ReactNode, number?][] = [
    ["blocks", "積木（Ctrl+P 開啟積木）", <IconBlocks size={24} />, issues.size || undefined],
    ["work", "施工", <IconBuild size={24} />, waiting || undefined],
    ["memory", "工程記憶", <IconMemory size={24} />],
    ["project", "專案", <IconProject size={24} />],
  ];

  return (
    <div className={`workbench ${buildingCS ? "busy" : ""}`}>
      <div className="titlebar">
        <span className="title-mark" title="TealPrint">
          <IconCube size={16} />
        </span>
        {client && <AskLevel client={client} version={flow} onOpenSettings={() => showActivity("memory")} />}
        <span className="title-menu">
          <button onClick={() => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectItems })}>專案</button>
          <button onClick={() => setPalette({ mode: { kind: "quick", prefix: "> 檢視" } })}>檢視</button>
          <button onClick={() => setPalette({ mode: { kind: "quick", prefix: "> 施工" } })}>施工</button>
          <button onClick={() => openTab({ kind: "welcome" })}>說明</button>
        </span>
        <button className="command-center" onClick={() => setPalette({ mode: { kind: "quick", prefix: "" } })} title="搜尋積木（Ctrl+P），輸入 > 執行指令（Ctrl+Shift+P）">
          <IconSearch size={14} />
          <span>{project ? `TealPrint — ${project.name}` : "TealPrint"}</span>
        </button>
        <span className="title-actions">
          <button className={sidebar ? "on" : ""} onClick={() => setSidebar((v) => !v)} title="切換側邊欄（Ctrl+B）">
            <IconSidebar size={16} />
          </button>
          <button className={panel ? "on" : ""} onClick={() => setPanel((v) => !v)} title="切換面板（Ctrl+J）">
            <IconPanel size={16} />
          </button>
        </span>
      </div>

      <div className="workbench-main">
        <nav className="activitybar">
          {activities.map(([key, label, icon, badge]) => (
            <button key={key} className={sidebar && activity === key ? "active" : ""} title={label} onClick={() => showActivity(key)}>
              {icon}
              {badge ? <span className="activity-badge">{badge}</span> : null}
            </button>
          ))}
          <span className="activity-spacer" />
          <button title="色彩主題" onClick={() => setTheme(theme === "dark" ? "light" : "dark")}>
            <IconTheme size={22} />
          </button>
          <button className={isOpen("settings") ? "active" : ""} title="設定（Ctrl+,）" onClick={() => openTab({ kind: "settings" })}>
            <IconGear size={24} />
          </button>
        </nav>

        {sidebar && (
          <>
            <aside className="sidebar" style={{ width: sidebarWidth }}>
              {sidebarView()}
            </aside>
            <div className="sash vertical" onMouseDown={drag("x")} />
          </>
        )}

        <div className="editor-column">
          {error && (
            <div className="notification error">
              <IconError size={14} /> {error}
              <button onClick={() => setError(null)}>
                <IconClose size={12} />
              </button>
            </div>
          )}
          <div className="editor-groups" ref={groupsRef}>
            {layout.groups.map((g, gi) => {
              const current = G.activeTab(g);
              const crumbs = crumbsOf(current);
              return (
                <Fragment key={gi}>
                  {gi > 0 && <div className="sash vertical" onMouseDown={resizeGroups(gi - 1)} />}
                  <div
                    className={`editor-group ${gi === layout.focus ? "focused" : ""}`}
                    style={{ flex: `${layout.sizes[gi] ?? 1} 1 0` }}
                    onMouseDownCapture={() => layout.focus !== gi && setLayout((l) => ({ ...l, focus: gi }))}
                  >
                    <div
                      className="tabs-bar"
                      onDragOver={(e) => dragTab && e.preventDefault()}
                      onDrop={(e) => {
                        e.preventDefault();
                        if (dragTab) setLayout((l) => G.move(l, dragTab, gi));
                        endDrag();
                      }}
                    >
                      <div className="tabs-scroll">
                        {g.tabs.map((t) => {
                          const key = tabKey(t);
                          const { icon, title } = tabTitle(t);
                          return (
                            <div
                              key={key}
                              className={`tab ${key === g.active ? "active" : ""} ${key === dragTab ? "dragging" : ""}`}
                              draggable
                              onDragStart={(e) => {
                                e.dataTransfer.setData("text/plain", title);
                                e.dataTransfer.effectAllowed = "move";
                                setDragTab(key);
                              }}
                              onDragEnd={endDrag}
                              onDragOver={(e) => dragTab && e.preventDefault()}
                              onDrop={(e) => {
                                e.preventDefault();
                                e.stopPropagation();
                                if (dragTab) setLayout((l) => G.move(l, dragTab, gi, key));
                                endDrag();
                              }}
                              onClick={() => setLayout((l) => G.activate(l, gi, key))}
                              onMouseDown={(e) => e.button === 1 && (e.preventDefault(), closeTab(key))}
                              title={title}
                            >
                              <span className="tab-icon">{icon}</span>
                              <span className="tab-title">{title}</span>
                              <button
                                className="tab-close"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  closeTab(key);
                                }}
                                title="關閉（Ctrl+W）"
                              >
                                <IconClose size={14} />
                              </button>
                            </div>
                          );
                        })}
                      </div>
                      <div className="tabs-actions">
                        {current?.kind === "graph" && (
                          <>
                            <button className={mode === "3d" ? "on" : ""} onClick={() => setMode("3d")} title="立體">
                              <IconCube size={16} />
                            </button>
                            <button className={mode === "2d" ? "on" : ""} onClick={() => setMode("2d")} title="平面（依依賴層級）">
                              <IconLayers size={16} />
                            </button>
                          </>
                        )}
                        {g.tabs.length > 1 && layout.groups.length < G.MAX_GROUPS && (
                          <button onClick={() => setLayout((l) => G.split(l, g.active, gi, "right"))} title="向右分割（Ctrl+\）：把這個分頁移到右邊的新群組">
                            <IconSplit size={16} />
                          </button>
                        )}
                      </div>
                    </div>
                    {crumbs && crumbs.length > 0 && (
                      <div className="breadcrumbs">
                        <span>{project?.name}</span>
                        {crumbs.map((n) => (
                          <span key={n.id}>
                            <span className="crumb-sep">›</span>
                            <button onClick={() => openBlock(n.id)} onMouseEnter={() => setHighlight([n.id])} onMouseLeave={() => setHighlight([])}>
                              {n.name}
                            </button>
                          </span>
                        ))}
                      </div>
                    )}
                    <div
                      className="editor-content"
                      onDragOver={(e) => {
                        if (!dragTab) return;
                        e.preventDefault();
                        const r = e.currentTarget.getBoundingClientRect();
                        const x = (e.clientX - r.left) / r.width;
                        const zone = x < 0.3 ? "left" : x > 0.7 ? "right" : "center";
                        if (dropAt?.group !== gi || dropAt.zone !== zone) setDropAt({ group: gi, zone });
                      }}
                      onDragLeave={(e) => {
                        if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropAt(null);
                      }}
                      onDrop={(e) => {
                        e.preventDefault();
                        const zone = dropAt?.group === gi ? dropAt.zone : "center";
                        if (dragTab) setLayout((l) => (zone === "center" ? G.move(l, dragTab, gi) : G.split(l, dragTab, gi, zone)));
                        endDrag();
                      }}
                    >
                      {gi === graphGroup && sceneKept && skeleton && (
                        // Kept mounted while its tab is open, like an editor that keeps
                        // its view state: the camera stays where you left it.
                        <section className="scene" aria-label="立體積木圖" hidden={!sceneShown}>
                          <Suspense fallback={<div className="editor-message">載入立體畫面…</div>}>
                            <BlockScene
                              skeleton={skeleton}
                              selected={selected}
                              building={building}
                              warnings={warnings}
                              highlight={new Set(highlight.map(areaOf))}
                              paused={!sceneShown}
                              onSelect={(id) => id && openBlock(id)}
                              onMove={move}
                              openPath={openPath}
                              inside={inside}
                              issueCounts={issueCounts}
                              onOpen={openInScene}
                              lineView={lineView}
                              batch={batches.find((b) => b.id === batchId)?.blocks}
                              focus={focus}
                            />
                          </Suspense>
                          {openPath.length === 0 && (
                            <div className="scene-lines">
                              <div className="seg">
                                {(
                                  [
                                    ["deps", "依賴（電流）"],
                                    ["batch", "同批次"],
                                    ["docs", `不符文檔${mismatched.length ? `（${mismatched.length}）` : ""}`],
                                  ] as [LineView, string][]
                                ).map(([k, label]) => (
                                  <button key={k} className={lineView === k ? "on" : ""} onClick={() => setLineView(k)}>
                                    {label}
                                  </button>
                                ))}
                              </div>
                              {lineView === "batch" && (
                                <div className="lines-panel">
                                  <div className="seg small">
                                    <button className={batchUnit === "request" ? "on" : ""} onClick={() => setBatchUnit("request")}>
                                      依需求
                                    </button>
                                    <button className={batchUnit === "message" ? "on" : ""} onClick={() => setBatchUnit("message")}>
                                      依每一則訊息
                                    </button>
                                  </div>
                                  {batches.length === 0 && <div className="hint">還沒有施工標記，所以沒有批次。</div>}
                                  <ul>
                                    {batches.slice(0, 12).map((b) => (
                                      <li key={b.id}>
                                        <button
                                          className={b.id === batchId ? "on" : ""}
                                          onClick={() => setBatchId(b.id)}
                                          onMouseEnter={() => setHighlight(b.blocks)}
                                          onMouseLeave={() => setHighlight([])}
                                          title={b.label}
                                        >
                                          <span className="lines-label">{b.label || "（沒有文字）"}</span>
                                          <span className="hint">{b.blocks.length} 個積木</span>
                                        </button>
                                      </li>
                                    ))}
                                  </ul>
                                </div>
                              )}
                              {lineView === "docs" && (
                                <div className="lines-panel">
                                  {mismatched.length === 0 && <div className="hint">沒有標記為不符文檔的功能。</div>}
                                  <ul>
                                    {mismatched.map((n) => (
                                      <li key={n.id}>
                                        <button onClick={() => openBlock(n.id)} onMouseEnter={() => setHighlight([n.id])} onMouseLeave={() => setHighlight([])} title={n.docMismatch}>
                                          <span className="lines-label">{n.name}</span>
                                          <span className="hint">{n.docMismatch}</span>
                                        </button>
                                      </li>
                                    ))}
                                  </ul>
                                </div>
                              )}
                            </div>
                          )}
                          {openPath.length > 0 && (
                            <div className="scene-path">
                              <button onClick={() => setOpenPath([])}>積木圖</button>
                              {openPath.map((id, i) => (
                                <span key={id}>
                                  <span className="crumb-sep">›</span>
                                  <button onClick={() => setOpenPath(openPath.slice(0, i + 1))}>{names.get(id) ?? id}</button>
                                </span>
                              ))}
                              <button className="scene-up" onClick={closeInScene} title="回到上一層（Esc）">
                                上一層
                              </button>
                            </div>
                          )}
                          <div className="scene-hint">
                            {openPath.length > 0
                              ? "點積木開啟屬性 · 點兩下再往內看 · Esc 回到上一層"
                              : "拖曳積木移動 · 拖曳空白處旋轉 · 滾輪縮放 · 右鍵平移 · 點積木開啟 · 點兩下看內部"}
                          </div>
                        </section>
                      )}
                      {editor(current)}
                      {dragTab && dropAt?.group === gi && <div className={`drop-overlay ${dropAt.zone}`} />}
                    </div>
                  </div>
                </Fragment>
              );
            })}
          </div>

          {panel && (
            <>
              <div className="sash horizontal" onMouseDown={drag("y")} />
              <div className="panel" style={{ height: panelHeight }}>
                <div className="panel-tabs">
                  {(
                    [
                      ["problems", "問題", drift ? drift.errors + drift.warnings : 0],
                      ["output", "輸出", 0],
                      ["usage", "用量", 0],
                    ] as [PanelTab, string, number][]
                  ).map(([key, label, count]) => (
                    <button key={key} className={panelTab === key ? "active" : ""} onClick={() => setPanelTab(key)}>
                      {label}
                      {count > 0 && <span className="panel-count">{count}</span>}
                    </button>
                  ))}
                  <span className="panel-spacer" />
                  <button className="panel-close" onClick={() => setPanel(false)} title="關閉面板（Ctrl+J）">
                    <IconClose size={14} />
                  </button>
                </div>
                <div className="panel-body">
                  {panelTab === "problems" && <ProblemsPanel report={drift} error={driftError} client={client} names={names} onOpen={(id) => openBlock(id)} />}
                  {panelTab === "output" && <OutputPanel events={streamLog} />}
                  {panelTab === "usage" && <UsagePanel client={client} version={version} />}
                </div>
              </div>
            </>
          )}
        </div>
      </div>

      <footer className="statusbar">
        <button className="status-remote" onClick={() => setPalette({ mode: { kind: "quick", prefix: ">" } })} title="命令選單（Ctrl+Shift+P）">
          <IconCube size={13} /> TealPrint
        </button>
        <button onClick={() => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectItems })} title={project?.root ?? "切換專案"}>
          <IconProject size={13} /> {project?.name ?? "沒有專案"}
          {project?.selfHost ? "（自我託管）" : ""}
        </button>
        <span className={`status-item ${connected ? "" : "warn"}`} title={connected ? "已連上核心" : "正在連線到核心"}>
          <IconPlug size={13} /> {connected ? "已連線" : "連線中…"}
        </span>
        <button onClick={() => (setPanel(true), setPanelTab("problems"))} title="積木與程式碼比對">
          <IconError size={13} /> {drift?.errors ?? 0} <IconWarning size={13} /> {drift?.warnings ?? 0}
        </button>
        {waiting > 0 && (
          <button className="status-attention" onClick={() => (setActivity("work"), setSidebar(true))} title="等你處理的提案與問題">
            <IconBell size={13} /> {waiting} 等你處理
          </button>
        )}
        {buildingCS && (
          <button onClick={() => openTab({ kind: "session", id: buildingCS.id })} title="打開施工對話">
            <IconSync size={13} /> 施工中 {Math.round(buildProgress * 100)}%：{buildingCS.attrs.goal}
          </button>
        )}
        <span className="status-spacer" />
        {verified && (
          <span className={`status-item ${verified.ok ? "" : "warn"}`} title={verified.text}>
            {verified.ok ? "✓" : "⚠"} 事件 #{skeleton?.seq ?? 0}
          </span>
        )}
        {client && (
          <button onClick={() => (setActivity("project"), setSidebar(true))} title="施工者的手：每個指令先經過 TealPrint">
            <IconHand size={13} /> 施工者權限：{LEVEL_TEXT[handLevel] ?? handLevel}
          </button>
        )}
        <button onClick={() => openTab({ kind: "settings" })} title="施工用的模型">
          {modelLabel || "模型"}
        </button>
        {projectCost !== null && (
          <button onClick={() => (setPanel(true), setPanelTab("usage"))} title="這個專案的估計花費">
            US${projectCost.toFixed(2)}
          </button>
        )}
        <button onClick={() => setTheme(theme === "dark" ? "light" : "dark")} title="切換深色／淺色">
          <IconTheme size={13} />
        </button>
      </footer>

      {palette && <CommandPalette mode={palette.mode} commands={commands} items={palette.items ?? blockItems} onClose={() => setPalette(null)} />}
    </div>
  );
}

function round(v: number) {
  return Math.round(v * 100) / 100;
}
