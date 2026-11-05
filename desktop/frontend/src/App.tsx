import { Fragment, type ReactNode, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Connection as getConnection, PickFolder } from "../bindings/tealprint/desktop/core";
import { ActionEvent, CoreSession, detailKey, Flow, ProjectInfo, Skeleton, SkeletonNode, StreamEvent, TigReport } from "./api/client";
import FlowPanel, { latestProgress, waitingOnUser } from "./FlowPanel";
import MemoryPanel from "./MemoryPanel";
import ProjectPanel, { openFold } from "./ProjectPanel";
import SessionView from "./SessionView";
import AnswerPage from "./workbench/AnswerPage";
import AskLevel from "./workbench/AskLevel";
import ActionMenu, { type MenuGroup } from "./workbench/ActionMenu";
import Voice from "./workbench/Voice";
import RainbowBlock from "./workbench/RainbowBlock";
import BlockEditor from "./workbench/BlockEditor";
import BlockChat from "./workbench/BlockChat";
import DocEditor from "./workbench/DocEditor";
import { DocRefProvider } from "./workbench/DocRefs";
import CommitPage, { TigRefProvider } from "./workbench/Commit";
import { BlockRefProvider } from "./workbench/BlockRefs";
import { AgentProvider, RemoteButton, type Agent } from "./workbench/AgentCommands";
import Explorer from "./workbench/Explorer";
import RootView from "./workbench/RootView";
import FilesPanel from "./workbench/FilesPanel";
import FileView from "./workbench/FileView";
import RelatedView from "./workbench/RelatedView";
import VerifyPage from "./workbench/VerifyPage";
import DocsPanel from "./workbench/DocsPanel";
import StartGuide from "./workbench/StartGuide";
import CommandPalette, { Command, PaletteMode, QuickItem } from "./workbench/CommandPalette";
import { OutputPanel, ProblemsPanel, UsagePanel, Welcome } from "./workbench/Panels";
import * as G from "./workbench/groups";
import { Tab, tabKey } from "./workbench/groups";
import {
  IconBell,
  IconBlocks,
  IconBuild,
  IconChat,
  IconCheck,
  IconClose,
  IconCube,
  IconError,
  IconFile,
  IconFiles,
  IconFlag,
  IconGear,
  IconLayers,
  IconPanel,
  IconPlug,
  IconProject,
  IconQuestion,
  IconSearch,
  IconSettingsFile,
  IconSidebar,
  IconSplit,
  IconSync,
  IconTheme,
  IconVerify,
  IconList,
  IconWarning,
  StatusDot,
} from "./workbench/Icons";

// The workbench, laid out like VS Code: title bar with the command centre,
// activity bar, side bar (blocks, construction, memory, project), editor
// tabs (the block graph, blocks, construction conversations, settings), the
// bottom panel (problems, output, usage) and the status bar. Ctrl+Shift+P
// opens the command palette; Ctrl+P opens a block by name.

const BlockScene = lazy(() => import("./view3d/BlockScene"));
import type { Inside } from "./view3d/BlockScene";
import type { TigSentence } from "./api/client";
import ModelMenu, { OPEN_SETTINGS } from "./workbench/ModelMenu";
import { PermissionModeButton, PermissionPrompt } from "./workbench/Permission";
import { takeEvents } from "./workbench/floats";
import { tigProblems } from "./workbench/Commit";

const SettingsPanel = lazy(() => import("./SettingsPanel"));

type Activity = "docs" | "blocks" | "files" | "work" | "project";
type PanelTab = "problems" | "output" | "usage";
type Theme = "dark" | "light";

const STATUS_TEXT: Record<string, string> = { constructed: "已施工", partial: "部分施工", planned: "還不存在（虛線）" };
// 修改程度 colours (spec 13.1), the same as the 3D lines.
const DEGREE_CSS: Record<string, string> = { small: "#4da3ff", notable: "#ffd166", major: "#ff5c7a" };
const DEGREE_TEXT: Record<string, string> = { small: "小幅", notable: "明顯", major: "重構或高風險" };
// No blocks yet: one empty list, so the block links are not rebuilt each render.
const NO_NODES: SkeletonNode[] = [];
// The 2D stack's layers, as the core places blocks (spec 32).
const LAYER_TEXT: Record<number, string> = { 3: "設計", 2: "已施工", 1: "基準", 0: "舊程式" };
const LEVEL_TEXT: Record<string, string> = { strict: "嚴格", standard: "標準", trusted: "信任" };

// Per-viewer conveniences (layout, theme, last project); the app works without them.
/** A token count, short: 1.2M, 34.5k. */
function tokenText(n: number) {
  return n >= 1e6 ? `${(n / 1e6).toFixed(1)}M` : n >= 1000 ? `${(n / 1000).toFixed(1)}k` : String(n);
}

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
  // The quote of a document last clicked: its document opens there (DocRefs).
  const [docFocus, setDocFocus] = useState<{ doc: string; quote: string; n: number } | null>(null);
  const [verified, setVerified] = useState<{ ok: boolean; text: string } | null>(null);
  const [mode, setMode] = useState<"3d" | "2d">(load("mode", "3d"));
  const [tigReport, setTigReport] = useState<TigReport | null>(null);
  const [version, setVersion] = useState(0);
  // The project came with code and nothing is bound yet: asked once (spec 32).
  const [flow, setFlow] = useState<Flow | null>(null);
  const [buildEvents, setBuildEvents] = useState<ActionEvent[]>([]);
  const [streamLog, setStreamLog] = useState<(StreamEvent & { at: string })[]>([]);
  const [handLevel, setHandLevel] = useState<string>("standard");
  const [permMode, setPermMode] = useState("");
  const [projectTokens, setProjectTokens] = useState<number | null>(null);

  // Layout (VS Code-like).
  const [theme, setTheme] = useState<Theme>(load("theme", "dark"));
  // 工程記憶 is part of 專案 now (U7): an old remembered "memory" opens 專案.
  const [activity, setActivity] = useState<Activity>(() => { const a = load<string>("activity", "blocks"); return (a === "memory" ? "project" : a) as Activity; });
  const [sidebar, setSidebar] = useState<boolean>(load("sidebar", true));
  const [sidebarWidth, setSidebarWidth] = useState<number>(load("sidebarWidth", 320));
  const [panel, setPanel] = useState<boolean>(load("panel", false));
  const [panelTab, setPanelTab] = useState<PanelTab>("problems");
  const [panelHeight, setPanelHeight] = useState<number>(load("panelHeight", 220));
  // Editor groups side by side (VS Code's split editor); see workbench/groups.ts.
  const [layout, setLayout] = useState<G.Layout>(G.single([{ kind: "graph" }]));
  // The agent's commands (R1–R4), from the provider below.
  const [agent, setAgent] = useState<Agent | null>(null);
  // A tab being dragged, and where it would land.
  const [dragTab, setDragTab] = useState<string | null>(null);
  const [dropAt, setDropAt] = useState<{ group: number; zone: "left" | "right" | "center" } | null>(null);
  const [palette, setPalette] = useState<{ mode: PaletteMode; items?: QuickItem[] } | null>(null);
  // Counts what flew into the 施工 menu (U4), so it lights up each time.
  const [menuPulse, setMenuPulse] = useState(0);
  // Blocks opened in the 3D view, outermost first.
  const [openPath, setOpenPath] = useState<string[]>([]);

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
  // A model picker away from the status bar asks for the settings (item 1).
  useEffect(() => {
    const open = () => openTab({ kind: "settings" });
    window.addEventListener(OPEN_SETTINGS, open);
    return () => window.removeEventListener(OPEN_SETTINGS, open);
  }, [openTab]);
  const closeTab = (key: string) => setLayout((l) => G.close(l, key));
  // Opening a block is attention (spec 5.4): it goes into the Focus for a while.
  const [focusTick, setFocusTick] = useState(0);
  const touchFocus = (id: string, kind: "open" | "pin" | "remove") =>
    client
      ?.touchFocus(id, kind)
      .then(() => setFocusTick((t) => t + 1))
      .catch(() => {});
  const openBlock = (id: string) => {
    // A hashid inside a block is its commit.
    if (id.startsWith("c-")) return openTab({ kind: "commit", id: id.slice(2) });
    openTab({ kind: "block", id });
    touchFocus(id, "open");
  };
  // A feature named in what is said opens its block (item 6); stable, for the links.
  const openBlockRef = useRef(openBlock);
  openBlockRef.current = openBlock;
  const openMentioned = useCallback((id: string) => openBlockRef.current(id), []);
  const isOpen = (kind: Tab["kind"]) => layout.groups.some((g) => G.activeTab(g)?.kind === kind);
  // The block shown in the 3D view as selected: the focused group's, else any group's.
  const shownTabs = [G.activeTab(layout.groups[layout.focus]), ...layout.groups.map(G.activeTab)];
  const selected = (() => {
    const b = shownTabs.find((t) => t?.kind === "block");
    return b && b.kind === "block" ? b.id : null;
  })();
  // The file shown, lit in the 檔案 side bar.
  const shownFile = (() => {
    const f = shownTabs.find((t) => t?.kind === "file");
    return f && f.kind === "file" ? f.id : null;
  })();
  // Spec 28: a construction's blocks (相關積木), and the 驗證 page opened at a stage.
  const [verifyFocus, setVerifyFocus] = useState<string | undefined>(undefined);
  const openRelated = (cs: string) => openTab({ kind: "related", id: cs });
  const openCommit = useCallback((ref: string) => openTab({ kind: "commit", id: ref }), [openTab]);
  const openVerify = (cs?: string) => {
    setVerifyFocus(cs);
    openTab({ kind: "verify" });
  };

  // 工程記憶 lives in 專案 (U7): open it there.
  const showMemory = () => {
    openFold("memory");
    setActivity("project");
    setSidebar(true);
  };

  const showActivity = (a: Activity) => {
    if (sidebar && activity === a) setSidebar(false);
    else {
      setActivity(a);
      setSidebar(true);
    }
  };

  const loadFlow = async () => {
    if (!client) return;
    const f = await client.flow();
    setFlow(f);
    // A construction does not open its conversation by itself (spec 27): 「對話」 opens it.
    const building = f.changeSets.find((c) => c.attrs.status === "approved" || c.attrs.status === "building");
    setBuildEvents(building ? await client.actions(building.id) : []);
  };
  // What the builder just changed floats up from its blocks (item 6).
  useEffect(() => takeEvents(buildEvents, skeleton?.nodes ?? []), [buildEvents]);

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
    save("recentProjects", [id, ...load<string[]>("recentProjects", []).filter((x) => x !== id)].slice(0, 20));
    setProjectId(id);
    setSkeleton(null);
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
      // A folder that is already a project opens it; otherwise TealPrint starts
      // managing it (its .tealprint folder is made, or kept when it is there).
      const norm = (p: string) => p.replace(/[\\/]+$/, "").replace(/\\/g, "/").toLowerCase();
      const known = (await session.projects()).find((p) => norm(p.root) === norm(folder));
      if (known) {
        selectProject(known.id);
        return;
      }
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
    const checkTig = () => client.tigCheck().then(setTigReport).catch(() => setTigReport(null));
    refresh();
    checkTig();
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
            checkTig();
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
      .then((s) => {
        setHandLevel(s.project.handLevel || "standard");
        setPermMode(s.project.permissionMode ?? "");
      })
      .catch(() => {});
    client
      ?.usage()
      .then((u) => setProjectTokens(u.total))
      .catch(() => {});
  }, [client, version]);
  // A project not ready for construction shows its steps on the main screen
  // (spec 24): once per project, when it is opened.
  const startShown = useRef<string | null>(null);
  useEffect(() => {
    if (!client || !skeleton || !projectId || startShown.current === projectId) return;
    startShown.current = projectId;
    // A project with its document opens on it: the document is what everything hangs on.
    client
      .docs()
      .then((d) => {
        const main = d.documents.find((x) => x.kind === "project" && x.version > 0);
        if (main) {
          setActivity("docs");
          openTab({ kind: "doc", id: main.id });
        } else openTab({ kind: "start" });
      })
      .catch(() => {});
  }, [client, skeleton, projectId]);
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
    return out;
  }, [buildingCS, buildProgress, skeleton]);
  // 修改程度 (spec 13.1): every pending proposal and the construction colour the
  // blocks they change; the highest degree wins, and an area shows its highest.
  const degrees = useMemo(() => {
    const out = new Map<string, string>();
    if (!flow || !skeleton) return out;
    const rank: Record<string, number> = { small: 1, notable: 2, major: 3 };
    const parent = new Map(skeleton.nodes.map((n) => [n.id, n.parent]));
    const raise = (id: string, degree: string) => {
      for (let i = 0; i < 32 && id; i++, id = parent.get(id)!) {
        if ((rank[out.get(id) ?? ""] ?? 0) < rank[degree]) out.set(id, degree);
      }
    };
    for (const cs of flow.changeSets) {
      if (!["waiting_answers", "proposed", "approved", "building"].includes(cs.attrs.status)) continue;
      for (const it of cs.attrs.items ?? []) if (rank[it.degree]) raise(it.block, it.degree);
    }
    return out;
  }, [flow, skeleton]);
  const waiting = waitingOnUser(flow);

  const areaOf = (id: string) => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    for (let i = 0; i < 32 && parent.get(id); i++) id = parent.get(id)!;
    return id;
  };
  const problemCount = tigProblems(tigReport).length;
  const names = useMemo(() => new Map(skeleton?.nodes.map((n) => [n.id, n.name ?? n.id]) ?? []), [skeleton]);
  const [docNames, setDocNames] = useState<Map<string, string>>(new Map());
  const [docPaths, setDocPaths] = useState<Map<string, string>>(new Map());
  useEffect(() => {
    client
      ?.docs()
      .then((d) => {
        setDocNames(new Map(d.documents.map((x) => [x.id, x.name])));
        setDocPaths(new Map(d.documents.map((x) => [x.path, x.id])));
      })
      .catch(() => {});
  }, [client, version]);

  // What is inside the opened block: its hashids or folders, from the skeleton.
  const openId = openPath[openPath.length - 1];
  const sceneInside = useMemo((): Inside | null => {
    if (!openId) return null;
    return { id: openId, nodes: skeleton?.nodes.filter((n) => n.parent === openId) ?? [] };
  }, [openId, skeleton]);
  // Focus (spec 5.4): the blocks just built and the ones you pointed at; temporary.
  const [focus, setFocus] = useState<string[]>([]);
  useEffect(() => {
    if (!client) return setFocus([]);
    client
      .focus()
      .then(setFocus)
      .catch(() => setFocus([]));
  }, [client, flow, version, focusTick]);
  const focused = useMemo(() => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    const out = new Set<string>();
    for (let id of focus) {
      out.add(id);
      for (let i = 0; i < 32 && parent.get(id); i++) out.add((id = parent.get(id)!));
    }
    return out;
  }, [focus, skeleton]);
  // Focus is also the order of loading ahead (spec 5.4, 13.3): the blocks in
  // Focus and their neighbours have their details ready before you open them.
  useEffect(() => {
    if (!client || !skeleton || focus.length === 0) return;
    const ids = new Set(focus);
    for (const e of skeleton.edges) {
      if (e.type !== "shares_files" && e.type !== "contains") continue;
      if (focus.includes(e.from)) ids.add(e.to);
      if (focus.includes(e.to)) ids.add(e.from);
    }
    client.preload([...ids].slice(0, 40).map((id) => ({ id, key: detailKey(skeleton, id) })));
  }, [client, focus, skeleton?.seq]);
  const openInScene = (id: string) => setOpenPath((p) => (!p.includes(id) ? [...p, id] : p));
  const closeInScene = () => setOpenPath((p) => p.slice(0, -1));
  // 檢視 from anywhere: the graph goes into the block, through what contains it.
  const lookInside = (id: string) => {
    const parent = new Map(skeleton?.nodes.map((n) => [n.id, n.parent]) ?? []);
    const chain = [id];
    for (let cur = parent.get(id); cur && chain.length < 64; cur = parent.get(cur)) chain.unshift(cur);
    setOpenPath(chain);
    openTab({ kind: "graph" });
  };
  // Where you are inside (the same in 3D and 2D), and what 檢視 found there.
  const scenePath = () => (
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
  );
  // On a 2D block (itself a button): go into it.
  const lookButton = (id: string) => (
    <span
      className="block-look"
      role="button"
      title="打開：看它的 hashid 或資料夾（也可以點兩下）"
      onClick={(e) => {
        e.stopPropagation();
        openInScene(id);
      }}
    >
      打開
    </span>
  );
  // Inside a block on the 2D graph.
  const flatInside = () => (
    <section className="flat-inside" aria-label="積木內部（平面）">
      {scenePath()}
      <div className="stack">
        {sceneInside?.nodes.length === 0 && <div className="hint flat-inside-empty">裡面是空的。</div>}
        <div className="layer">
          <div className="layer-blocks">
            {sceneInside?.nodes.map((n) => (
              <button key={n.id} className={"block confirmed " + (n.status ?? "") + (highlight.includes(n.id) ? " lit" : "")} onClick={() => openBlock(n.id)}>
                <span className="block-name">{n.name ?? n.id}</span>
              </button>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
  // A sentence named elsewhere opens in the document viewer, picked.
  const openSentence = (s: TigSentence) => {
    const doc = docPaths.get(s.path);
    if (!doc) return openTab({ kind: "file", id: s.path });
    openTab({ kind: "doc", id: doc });
    setDocFocus((f) => ({ doc, quote: s.text, n: (f?.n ?? 0) + 1 }));
  };
  const analyze = async () => {
    if (!client) return;
    try {
      await client.tigAnalyze();
      setActivity("work");
      setSidebar(true);
      await loadFlow();
    } catch (e) {
      setError(String(e));
    }
  };
  // A removed block's tab closes.
  useEffect(() => {
    if (!skeleton) return;
    const ids = new Set(skeleton.nodes.map((n) => n.id));
    setLayout((l) => G.retain(l, (t) => (t.kind !== "block" && t.kind !== "chat" && t.kind !== "vchat") || ids.has(t.id)));
  }, [skeleton]);
  // A deleted construction (W3) takes its tab with it.
  useEffect(() => {
    if (!flow) return;
    const ids = new Set(flow.changeSets.map((c) => c.id));
    setLayout((l) => G.retain(l, (t) => t.kind !== "work" || ids.has(t.id)));
  }, [flow]);

  // What is being sent: a second click on it while it goes is not sent again.
  const sending = useRef(new Set<string>());
  const once = async (key: string, f: () => Promise<unknown>) => {
    if (sending.current.has(key)) return;
    sending.current.add(key);
    try {
      await f();
    } finally {
      sending.current.delete(key);
    }
  };
  const sendRequest = (text: string, scope?: string[]) =>
    once(`r:${text}:${scope?.join(",") ?? ""}`, async () => {
      if (!client) return;
      try {
        await client.request(text, scope);
        setActivity("work");
        setSidebar(true);
        await loadFlow();
      } catch (e) {
        setError(String(e));
      }
    });
  // 施工 on a dashed block (spec 13.1): 「現在施作」 is the approval;
  // 「加入佇列」 waits in the work queue for your approval.
  const buildBlock = (id: string, now: boolean) =>
    once(`b:${id}:${now}`, async () => {
      if (!client) return;
      const text = `施工「${names.get(id) ?? id}」：把這個還不存在的功能做出來。`;
      try {
        await (now ? client.buildBlock(text, id) : client.queueBlock(text, id));
        setActivity("work");
        setSidebar(true);
        await loadFlow();
      } catch (e) {
        setError(String(e));
      }
    });
  const goStart = useCallback(() => openTab({ kind: "start" }), [openTab]);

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
        detail: [parent.get(n.id) ? names.get(parent.get(n.id)!) : "積木", n.status ? STATUS_TEXT[n.status] : ""].filter(Boolean).join(" · "),
        run: () => openBlock(n.id),
      }));
  }, [skeleton, names]);
  // Full-text search ("%" in the palette): each hit opens where it belongs.
  const searchItems = useCallback(
    async (q: string): Promise<QuickItem[]> => {
      if (!client) return [];
      const hits = await client.search(q);
      const nodes = skeleton?.nodes ?? [];
      const ownerOf = (path: string) => {
        let best: { block: string; len: number } | null = null;
        for (const e of skeleton?.edges ?? []) {
          if (e.type !== "binds") continue;
          const a = nodes.find((n) => n.id === e.to)?.name ?? "";
          if (a && (path === a || path.startsWith(a.replace(/\/$/, "") + "/")) && (!best || a.length > best.len)) best = { block: e.from, len: a.length };
        }
        return best?.block;
      };
      const KIND: Record<string, string> = { block: "積木", definition: "名詞", memory: "記憶", mark: "施工標記", doc: "文件", code: "程式碼" };
      return hits.map((h) => ({
        id: h.id,
        label: h.title,
        detail: `${KIND[h.kind] ?? h.kind}${h.excerpt ? " · " + h.excerpt.replace(/\s+/g, " ").slice(0, 80) : ""}`,
        run: () => {
          if (h.kind === "block") openBlock(h.ref);
          else if (h.kind === "mark" && h.ref) openBlock(h.ref.split(",")[0]);
          else if (h.kind === "definition" || h.kind === "memory") showMemory();
          else {
            const owner = ownerOf(h.ref);
            if (owner) openBlock(owner);
          }
        },
      }));
    },
    [client, skeleton],
  );
  // Most recently opened first (remembered here); the rest after, by name.
  const recent = load<string[]>("recentProjects", []);
  const rank = (id: string) => (recent.indexOf(id) < 0 ? recent.length : recent.indexOf(id));
  const projectItems: QuickItem[] = [...projects]
    .sort((a, b) => rank(a.id) - rank(b.id) || a.name.localeCompare(b.name))
    .map((p) => ({ id: p.id, label: p.name, detail: p.root, section: "近期開啟", run: () => selectProject(p.id) }));
  // The 專案 menu: browsing for a folder always comes first.
  const projectMenu: QuickItem[] = [{ id: "open-folder", label: "開啟資料夾…", detail: "瀏覽並開啟其他專案", pinned: true, run: addProject }, ...projectItems];
  const ask = (prompt: string, placeholder: string, onSubmit: (t: string) => void) => setPalette({ mode: { kind: "input", prompt, placeholder, onSubmit } });

  // The agent's commands (R3), run on the project's conversation. One that
  // needs something asks for it; optional ones ([…]) run as they are — with
  // more, type it after "/" in a request box.
  const agentCommands: Command[] = (agent?.info?.commands ?? []).map((c) => ({
    id: `agent:${c.name}`,
    category: "agent 指令",
    label: `/${c.name}${c.description ? `　${c.description}` : ""}`,
    run: () =>
      c.args && !c.args.trim().startsWith("[")
        ? ask(`/${c.name} ${c.args}`, "輸入後按 Enter", (t) => agent?.run(`/${c.name} ${t}`))
        : agent?.run(`/${c.name}`),
  }));
  if (agent?.info?.canRemote)
    agentCommands.unshift({
      id: "agent:remote-control",
      category: "agent 指令",
      label: agent.info.remote.on ? "關閉 Remote Control" : "開啟 Remote Control（用手機或 claude.ai 接續專案的對話）",
      run: () => agent.remote(!agent.info!.remote.on),
    });

  const commands: Command[] = [
    ...agentCommands,
    { id: "analyze", category: "專案", label: "分析拆解（AI 把還沒對照的程式寫成文句並對上 hashid，會先問你花費）", run: analyze },
    { id: "graph", category: "檢視", label: "開啟積木圖", run: () => openTab({ kind: "graph" }) },
    { id: "tig-log", category: "檢視", label: "開啟 tig 紀錄（文句對照的 commit）", run: () => openTab({ kind: "commit", id: "" }) },
    {
      id: "tig-root",
      category: "專案",
      label: "改主文檔路徑（tig 標記寫在這份文檔）",
      run: () =>
        ask("主文檔路徑（專案裡的 Markdown 檔）", ".tealprint/tealprint.md", (root) => {
          client?.tigSetRoot(root).then(() => setVersion((v) => v + 1)).catch((e) => setError(String(e)));
        }),
    },
    { id: "search", category: "檢視", label: "全文檢索（積木、名詞、記憶、文件、程式碼）", run: () => setPalette({ mode: { kind: "quick", prefix: "%" } }) },
    { id: "mode", category: "檢視", label: mode === "3d" ? "切換成平面積木圖" : "切換成立體積木圖", run: () => setMode(mode === "3d" ? "2d" : "3d") },
    { id: "sidebar", category: "檢視", label: "顯示或隱藏側邊欄", keys: "Ctrl+B", run: () => setSidebar((v) => !v) },
    { id: "panel", category: "檢視", label: "顯示或隱藏面板", keys: "Ctrl+J", run: () => setPanel((v) => !v) },
    { id: "problems", category: "檢視", label: "顯示問題（文句與 tig 的對照）", run: () => (setPanel(true), setPanelTab("problems")) },
    { id: "output", category: "檢視", label: "顯示輸出（事件）", run: () => (setPanel(true), setPanelTab("output")) },
    { id: "usage", category: "檢視", label: "顯示用量與花費", run: () => (setPanel(true), setPanelTab("usage")) },
    { id: "docs", category: "檢視", label: "顯示文檔", run: () => (setActivity("docs"), setSidebar(true)) },
    { id: "explorer", category: "檢視", label: "顯示積木", run: () => (setActivity("blocks"), setSidebar(true)) },
    { id: "files", category: "檢視", label: "顯示檔案（看實際的程式碼，標記一段提出施工）", run: () => (setActivity("files"), setSidebar(true)) },
    { id: "work", category: "檢視", label: "顯示施工", run: () => (setActivity("work"), setSidebar(true)) },
    { id: "verify", category: "施工", label: "開啟驗證（一鍵執行施工完成的驗證）", run: () => openVerify() },
    { id: "memory", category: "檢視", label: "顯示工程記憶", run: showMemory },
    { id: "welcome", category: "說明", label: "歡迎與快捷鍵", run: () => openTab({ kind: "welcome" }) },
    {
      id: "doc",
      category: "專案",
      label: "開啟工作文檔",
      run: () =>
        client?.docs().then((d) => {
          const p = d.documents.find((x) => x.kind === "project");
          if (p) openTab({ kind: "doc", id: p.id });
          else openTab({ kind: "start" });
        }),
    },
    { id: "settings", category: "偏好", label: "開啟設定（AI 模型與 API key）", keys: "Ctrl+,", run: () => openTab({ kind: "settings" }) },
    { id: "dark", category: "偏好", label: "色彩主題：深色（Dark Modern）", run: () => setTheme("dark") },
    { id: "light", category: "偏好", label: "色彩主題：淺色（Light Modern）", run: () => setTheme("light") },
    { id: "add", category: "專案", label: "開啟資料夾…（開始管理，或打開已管理的專案）", run: addProject },
    { id: "switch", category: "專案", label: "切換專案…", run: () => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectItems }) },
    { id: "start", category: "專案", label: "開始施工前（工作文檔、tig、Git、測試）", run: () => openTab({ kind: "start" }) },
    { id: "projectSettings", category: "專案", label: "專案設定（資料夾、施工者權限、測試、版本）", run: () => (setActivity("project"), setSidebar(true)) },
    { id: "open", category: "積木", label: "開啟積木…", keys: "Ctrl+P", run: () => setPalette({ mode: { kind: "quick", prefix: "" } }) },
    { id: "request", category: "施工", label: "送出需求…", run: () => ask("送出需求：TealPrint 會先整理成提案，你批准後才施工", "說明你想做什麼", (t) => sendRequest(t)) },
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

  // The one menu at the top left (U1): the few things you do most; the rest
  // stays in the command palette.
  const menuGroups: MenuGroup[] = [
    {
      title: "施工",
      items: [
        { label: "開始施工前", run: () => openTab({ kind: "start" }) },
        { label: "送出需求…", run: () => ask("送出需求：TealPrint 會先整理成提案，你批准後才施工", "說明你想做什麼", (t) => sendRequest(t)) },
        { label: "開啟驗證", run: () => openVerify() },
        {
          label: agent?.info?.remote.on ? "關閉 Remote Control" : "開啟 Remote Control（手機或 claude.ai 接手）",
          run: () => agent?.remote(!agent.info?.remote.on),
        },
        { label: "agent 指令…", run: () => setPalette({ mode: { kind: "quick", prefix: ">agent " } }) },
        ...(buildingCS
          ? [
              { label: "目前施工的對話", run: () => openTab({ kind: "session", id: buildingCS.id }) },
              { label: "停止施工", run: () => client?.stop(buildingCS.id) },
            ]
          : []),
      ],
    },
    {
      title: "檢視",
      items: [
        { label: "積木圖", run: () => openTab({ kind: "graph" }) },
        { label: "全文檢索", run: () => setPalette({ mode: { kind: "quick", prefix: "%" } }) },
        { label: "問題", run: () => (setPanel(true), setPanelTab("problems")) },
      ],
    },
    {
      title: "專案",
      items: [
        { label: "開啟資料夾…", run: addProject },
        { label: "切換專案…", run: () => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectItems }) },
        { label: "專案與工程記憶", run: () => (setActivity("project"), setSidebar(true)) },
      ],
    },
    {
      title: "說明",
      items: [
        { label: "所有指令…", keys: "Ctrl+Shift+P", run: () => setPalette({ mode: { kind: "quick", prefix: ">" } }) },
        { label: "設定", keys: "Ctrl+,", run: () => openTab({ kind: "settings" }) },
        { label: "歡迎與快捷鍵", run: () => openTab({ kind: "welcome" }) },
      ],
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
      case "start":
        return { icon: <IconFlag size={14} />, title: "開始施工前" };
      case "settings":
        return { icon: <IconSettingsFile size={14} />, title: "設定" };
      case "block": {
        const n = skeleton?.nodes.find((x) => x.id === t.id);
        return { icon: <StatusDot status={n?.status} />, title: n?.name ?? "積木" };
      }
      case "session": {
        const cs = flow?.changeSets.find((c) => c.id === t.id);
        return { icon: <IconChat size={14} />, title: cs ? `對話：${cs.attrs.goal}` : "對話" };
      }
      case "doc":
        return { icon: <IconSettingsFile size={14} />, title: docNames.get(t.id) ?? "工作文檔" };
      case "answer": {
        const cs = t.id ? flow?.changeSets.find((c) => c.id === t.id) : undefined;
        return { icon: <IconQuestion size={14} />, title: t.id ? `回答：${cs?.attrs.goal ?? "提案"}` : "需要你回答的問題" };
      }
      case "chat": {
        const n = skeleton?.nodes.find((x) => x.id === t.id);
        return { icon: <IconChat size={14} />, title: `積木對話：${n?.name ?? "積木"}` };
      }
      case "related": {
        const cs = flow?.changeSets.find((c) => c.id === t.id);
        return { icon: <IconLayers size={14} />, title: `相關積木：${cs?.attrs.goal ?? "施工"}` };
      }
      case "file":
        return { icon: <IconFile size={14} />, title: t.id.split("/").pop() || t.id };
      case "commit":
        return { icon: <IconList size={14} />, title: t.id ? `commit ${t.id}` : "tig 紀錄" };
      case "verify":
        return { icon: <IconVerify size={14} />, title: "驗證" };
      case "root":
        return { icon: <IconBlocks size={14} />, title: `母層：${project?.name ?? "專案"}` };
      case "vchat":
        return { icon: <IconChat size={14} />, title: `驗證對話：${names.get(t.id) ?? "驗證"}` };
      case "work": {
        const cs = flow?.changeSets.find((c) => c.id === t.id);
        return { icon: <IconBuild size={14} />, title: `施工：${cs?.attrs.goal ?? "施工"}` };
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
    dragNew.current = null;
    setDragTab(null);
    setDropAt(null);
  };
  // W4: a construction card dragged in from the side bar becomes a tab where it is dropped.
  const dragNew = useRef<Tab | null>(null);
  const dragWork = (id: string | null) => {
    if (!id) return endDrag();
    dragNew.current = { kind: "work", id };
    setDragTab(tabKey(dragNew.current));
  };
  // The layout with the dragged-in tab opened, so it can be moved or split like any tab.
  const adopt = () => {
    const t = dragNew.current;
    return (l: G.Layout) => (t && G.groupOf(l, tabKey(t)) < 0 ? G.open(l, t) : l);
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
  // W4: while a construction tab is shown, the graph turns to its blocks.
  const workBlocks = (() => {
    const out = new Set<string>();
    for (const g of layout.groups) {
      const t = G.activeTab(g);
      if (t?.kind !== "work") continue;
      const a = flow?.changeSets.find((c) => c.id === t.id)?.attrs;
      for (const it of a?.items ?? []) if (it.block) out.add(it.block);
      for (const b of a?.scope ?? []) if (typeof b === "string") out.add(b);
    }
    return [...out].filter((id) => skeleton?.nodes.some((n) => n.id === id));
  })();
  const sceneKept = hasBlocks && graphGroup >= 0;
  const sceneShown = sceneKept && mode === "3d" && G.activeTab(layout.groups[graphGroup])?.kind === "graph";

  const editor = (tab: Tab | null) => {
    if (!tab)
      return (
        <div className="editor-empty">
          <IconBlocks size={96} />
          <div>Ctrl+P 開啟積木 · Ctrl+Shift+P 命令選單</div>
          {client && graphGroup < 0 && (
            <div className="editor-empty-actions">
              <button className="vsc-button" onClick={() => openTab({ kind: "graph" })}>
                打開積木圖
              </button>
            </div>
          )}
        </div>
      );
    const toWork = () => {
      setActivity("work");
      setSidebar(true);
      loadFlow().catch(() => {});
    };
    switch (tab.kind) {
      case "related": {
        const cs = flow?.changeSets.find((c) => c.id === tab.id);
        return cs && skeleton ? (
          <RelatedView
            key={tab.id}
            skeleton={skeleton}
            cs={cs}
            mode={mode}
            building={building}
            degrees={degrees}
            onOpenBlock={openBlock}
            onBack={() => openTab({ kind: "graph" })}
          />
        ) : (
          <div className="editor-message">載入相關積木…</div>
        );
      }
      case "commit":
        return client ? (
          <CommitPage key={tab.id} client={client} commit={tab.id} version={version} onOpen={openCommit} onOpenBlock={openBlock} onOpenFile={(path) => openTab({ kind: "file", id: path })} />
        ) : null;
      case "file":
        return client ? <FileView key={tab.id} client={client} path={tab.id} names={names} version={version} onOpenBlock={openBlock} onSent={toWork} /> : null;
      case "root":
        return (
          <RootView projectName={project?.name ?? ""} skeleton={skeleton} building={building} onOpen={openBlock} onAnalyze={analyze} onGraph={() => openTab({ kind: "graph" })} />
        );
      case "verify":
        return client ? (
          <div className="editor-page wide">
            <VerifyPage
              client={client}
              root={project?.root ?? ""}
              version={version}
              focus={verifyFocus}
              onOpenRelated={openRelated}
              onOpenChat={(id) => openTab({ kind: "vchat", id })}
              onRequested={toWork}
            />
          </div>
        ) : null;
      case "vchat":
        return client ? (
          <BlockChat
            key={tab.id}
            blockId={tab.id}
            name={names.get(tab.id) ?? "驗證"}
            about="verifications"
            client={client}
            flow={flow}
            version={version}
            onOpenSession={(id) => openTab({ kind: "session", id })}
            onOpenWork={toWork}
          />
        ) : null;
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
      case "start":
        return client ? (
          <div className="editor-page">
            <StartGuide
              client={client}
              version={version}
              onOpenDoc={(id) => openTab({ kind: "doc", id })}
              onAnalyze={analyze}
              onRequest={async (t) => {
                await client.request(t);
                await loadFlow();
              }}
              onSent={() => {
                closeTab(tabKey(tab));
                setMenuPulse((n) => n + 1);
                setActivity("work");
                setSidebar(true);
              }}
              onProjectSettings={() => {
                openFold("settings");
                setActivity("project");
                setSidebar(true);
              }}
            />
          </div>
        ) : null;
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
          <div className="be-host" key={tab.id}>
            <BlockEditor
              id={tab.id}
              client={client}
              skeleton={skeleton}
              onRequest={sendRequest}
              onHighlight={setHighlight}
              onSelectBlock={openBlock}
              onBuild={buildBlock}
              onOpenSentence={openSentence}
              onOpenFile={(path) => openTab({ kind: "file", id: path })}
              onOpenChat={() => openTab({ kind: "chat", id: tab.id })}
              onOpenMemory={() => showMemory()}
              inFocus={focus.includes(tab.id)}
              onFocus={(kind) => touchFocus(tab.id, kind)}
              onLook={() => lookInside(tab.id)}
              onOpenCommit={openCommit}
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
            <DocEditor
              id={tab.id}
              client={client}
              version={version}
              onSelectBlock={openBlock}
              onOpenFile={(path) => openTab({ kind: "file", id: path })}
              onHighlight={setHighlight}
              onRequested={toWork}
              focus={docFocus?.doc === tab.id ? docFocus : null}
            />
          </div>
        ) : null;
      case "answer":
        return client ? (
          <div className="editor-page" key={tabKey(tab)}>
            <AnswerPage
              id={tab.id}
              client={client}
              flow={flow}
              names={names}
              reload={loadFlow}
              onDone={() => {
                closeTab(tabKey(tab));
                setActivity("work");
                setSidebar(true);
              }}
            />
          </div>
        ) : null;
      case "work": {
        // W4: a construction laid out as a page: the proposal on the left, its conversation on the right.
        const cs = flow?.changeSets.find((c) => c.id === tab.id);
        return client ? (
          <div className="work-host" key={tab.id}>
          <div className="work-tab">
            <div className="work-main">
              <FlowPanel
                client={client}
                skeleton={skeleton}
                flow={flow}
                buildEvents={buildEvents}
                reload={loadFlow}
                onHighlight={setHighlight}
                onOpenSession={(id) => openTab({ kind: "session", id })}
                onOpenMemory={() => showMemory()}
                onAnswer={(id) => openTab({ kind: "answer", id })}
                onOpenRelated={openRelated}
                onOpenVerify={openVerify}
                only={tab.id}
              />
            </div>
            {session && flow && cs && (
              <div className="work-talk">
                <SessionView
                  client={client}
                  session={session}
                  cs={cs}
                  flow={flow}
                  names={names}
                  version={version}
                  onClose={() => closeTab(tabKey(tab))}
                  onOpenBlock={openBlock}
                  onOpenRelated={() => openRelated(cs.id)}
                  onHighlight={setHighlight}
                  onChanged={loadFlow}
                />
              </div>
            )}
          </div>
          </div>
        ) : null;
      }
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
            onOpenRelated={() => openRelated(cs.id)}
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
              <RainbowBlock name={project?.name} onGo={goStart} />
            </div>
          );
        if (!skeleton) return <div className="editor-message">{error ? "" : "載入積木圖…"}</div>;
        // The 3D view stays mounted behind other tabs (see sceneKept below).
        if (mode === "3d") return null;
        if (openPath.length > 0) return flatInside();
        return (
          <section className="stack" aria-label="積木圖（依依賴層級堆疊）">
            {layers.map(([layer, nodes]) => (
              <div className="layer" key={layer}>
                <span className="layer-label">{LAYER_TEXT[layer] ?? "L" + layer}</span>
                <div className="layer-blocks">
                  {nodes.map((n) => (
                    <button
                      key={n.id}
                      className={`block confirmed ${n.status ?? ""} ${building.has(n.id) ? "building" : ""} ${highlight.map(areaOf).includes(n.id) ? "lit" : ""}`}
                      style={degrees.has(n.id) ? { borderColor: DEGREE_CSS[degrees.get(n.id)!] } : undefined}
                      title={degrees.has(n.id) ? `修改程度：${DEGREE_TEXT[degrees.get(n.id)!]}` : undefined}
                      onClick={() => openBlock(n.id)}
                      onDoubleClick={() => openInScene(n.id)}
                    >
                      <span className="block-name">{n.name ?? n.id.slice(0, 8)}</span>
                      <span className="block-meta">
                        {n.status ? STATUS_TEXT[n.status] : ""}
                      </span>
                      {lookButton(n.id)}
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
              開啟資料夾
            </button>
          </div>
        </div>
      );
    switch (activity) {
      case "docs":
        return (
          <DocsPanel
            client={client}
            projectName={project?.name ?? ""}
            version={version}
            active={shownTabs.find((t) => t?.kind === "doc")?.id ?? null}
            onOpen={(id) => openTab({ kind: "doc", id })}
          />
        );
      case "blocks":
        return (
          <Explorer
            projectName={project?.name ?? ""}
            skeleton={skeleton}
            building={building}
            activeBlock={selected}
            focused={focused}
            onOpen={openBlock}
            onHighlight={setHighlight}
            onOpenRoot={() => openTab({ kind: "root" })}
            onAnalyze={analyze}
          />
        );
      case "files":
        return (
          <FilesPanel
            client={client}
            projectName={project?.name ?? ""}
            names={names}
            version={version}
            activePath={shownFile}
            onOpen={(path) => openTab({ kind: "file", id: path })}
            onHighlight={setHighlight}
          />
        );
      case "work":
        return (
          <div className="view">
            <div className="view-header">施工</div>
            {/* The queue scrolls; the box for a request stays at the bottom (spec 26). */}
            <FlowPanel
              client={client}
              skeleton={skeleton}
              flow={flow}
              buildEvents={buildEvents}
              reload={loadFlow}
              onHighlight={setHighlight}
              onOpenSession={(id) => openTab({ kind: "session", id })}
              onOpenMemory={() => showMemory()}
              onAnswer={(id) => openTab({ kind: "answer", id })}
              onOpenRelated={openRelated}
              onOpenVerify={openVerify}
              onOpenTab={(id) => openTab({ kind: "work", id })}
              onDragWork={dragWork}
            />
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
                onProjectMenu={() => setPalette({ mode: { kind: "quick", prefix: "" }, items: projectMenu })}
                onOpenStart={() => openTab({ kind: "start" })}
                version={version}
                memory={<MemoryPanel client={client} skeleton={skeleton} selected={selected} version={version} />}
              />
            </div>
          </div>
        );
    }
  };

  const activities: [Activity, string, ReactNode, number?][] = [
    ["docs", "文檔（看文句與 tig 的對照）", <IconFile size={24} />],
    ["blocks", "積木（Ctrl+P 開啟積木）", <IconBlocks size={24} />],
    ["files", "檔案（看實際的程式碼）", <IconFiles size={24} />],
    ["work", "施工", <IconBuild size={24} />, waiting || undefined],
    ["project", "專案", <IconProject size={24} />],
  ];

  return (
    <DocRefProvider
      client={client}
      version={version}
      onOpen={(hit) => {
        openTab({ kind: "doc", id: hit.doc });
        setDocFocus((f) => ({ doc: hit.doc, quote: hit.quote, n: (f?.n ?? 0) + 1 }));
      }}
    >
    <BlockRefProvider nodes={skeleton?.nodes ?? NO_NODES} onOpen={openMentioned}>
    <TigRefProvider onOpen={openCommit}>
    <AgentProvider client={client} version={version} onRan={() => setVersion((v) => v + 1)} onReady={setAgent}>
    <div className={`workbench ${buildingCS ? "busy" : ""}`}>
      <div className="titlebar">
        <span className="title-mark" title="TealPrint">
          <img src="/logo.svg" width={16} height={16} alt="TealPrint" />
        </span>
        {client && <AskLevel client={client} version={flow} onOpenSettings={() => showMemory()} />}
        <ActionMenu groups={menuGroups} pulse={menuPulse} />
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
                        if (dragTab) {
                          const a = adopt();
                          setLayout((l) => G.move(a(l), dragTab, gi));
                        }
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
                                if (dragTab) {
                                  const a = adopt();
                                  setLayout((l) => G.move(a(l), dragTab, gi, key));
                                }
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
                        if (dragTab) {
                          const a = adopt();
                          setLayout((l) => (zone === "center" ? G.move(a(l), dragTab, gi) : G.split(a(l), dragTab, gi, zone)));
                        }
                        endDrag();
                      }}
                    >
                      {gi === graphGroup && sceneKept && skeleton && (
                        // Kept mounted while its tab is open, like an editor that keeps
                        // its view state: the camera stays where you left it.
                        <section className="scene" aria-label="立體積木圖" hidden={!sceneShown}>
                          {openPath.length === 0 && (
                            <h1 className="scene-title">
                              {project?.name || "專案"} 的積木圖
                              <span>{skeleton.nodes.filter((n) => n.type === "Block").length} 個積木</span>
                            </h1>
                          )}
                          <Suspense fallback={<div className="editor-message">載入立體畫面…</div>}>
                            <BlockScene
                              skeleton={skeleton}
                              selected={selected}
                              building={building}
                              highlight={new Set([...highlight, ...workBlocks].map(areaOf))}
                              look={workBlocks}
                              paused={!sceneShown}
                              onSelect={(id) => id && openBlock(id)}
                              openPath={openPath}
                              inside={sceneInside}
                              onOpen={openInScene}
                              focus={focus}
                              degrees={degrees}
                            />
                          </Suspense>
                          {openPath.length > 0 && scenePath()}
                          <div className="scene-hint">
                            {openPath.length > 0
                              ? "點 hashid 開啟它的 commit · Esc 回到上一層"
                              : "線：改到相同檔案 · 上面虛線是還沒施工的設計，最下面是還沒對照的舊程式 · 拖曳旋轉 · 滾輪縮放 · 右鍵平移 · 點積木開啟 · 「打開」或點兩下看裡面"}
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
                      ["problems", "問題", problemCount],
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
                  {panelTab === "problems" && <ProblemsPanel tig={tigReport} onOpenFile={(path) => openTab({ kind: "file", id: path })} />}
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
        <button onClick={() => (setPanel(true), setPanelTab("problems"))} title="文句與 tig 的對照">
          <IconWarning size={13} /> {problemCount}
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
        {session && <Voice session={session} onOpenSettings={() => openTab({ kind: "settings" })} />}
        {verified && (
          <span className={`status-item ${verified.ok ? "" : "warn"}`} title={verified.text}>
            {verified.ok ? <IconCheck size={12} /> : <IconWarning size={12} />} 事件 #{skeleton?.seq ?? 0}
          </span>
        )}
        {client && <PermissionModeButton client={client} mode={permMode} level={LEVEL_TEXT[handLevel] ?? handLevel} onChanged={setPermMode} onRules={() => (setActivity("project"), setSidebar(true))} />}
        <RemoteButton />
        {session ? (
          <ModelMenu session={session} version={version} onSettings={() => openTab({ kind: "settings" })} onChanged={() => setVersion((v) => v + 1)} />
        ) : (
          <button onClick={() => openTab({ kind: "settings" })} title="施工用的模型">
            模型
          </button>
        )}
        {projectTokens !== null && (
          <button onClick={() => (setPanel(true), setPanelTab("usage"))} title="這個專案用了多少 token">
            {tokenText(projectTokens)} tokens
          </button>
        )}
        <button onClick={() => setTheme(theme === "dark" ? "light" : "dark")} title="切換深色／淺色">
          <IconTheme size={13} />
        </button>
      </footer>

      {client && <PermissionPrompt client={client} flow={flow} onMode={setPermMode} />}
      {palette && <CommandPalette mode={palette.mode} commands={commands} items={palette.items ?? blockItems} search={palette.items ? undefined : searchItems} onClose={() => setPalette(null)} />}
    </div>
    </AgentProvider>
    </TigRefProvider>
    </BlockRefProvider>
    </DocRefProvider>
  );
}

