// What a result looks like, whatever the project makes and whoever offered it to be
// looked at. This is all the verification page knows about a result: to show a new
// kind of thing, add a view here and draw it in Results.tsx; nothing else changes.
// Pure, so the rules are easy to test.

import type { FlowNode, RunStatus, Stage, Verification } from "../api/client";

/** What a file is, as far as showing it goes. */
export type Media = "markdown" | "text" | "image" | "pdf" | "html" | "other";

const IMAGE = new Set(["png", "jpg", "jpeg", "gif", "webp", "bmp", "svg", "ico", "avif"]);
const TEXT = new Set([
  "txt", "log", "csv", "tsv", "json", "jsonl", "yaml", "yml", "toml", "ini", "cfg", "conf", "env.example", "xml", "sql",
  "js", "mjs", "cjs", "jsx", "ts", "tsx", "go", "py", "rb", "rs", "java", "kt", "c", "h", "cpp", "hpp", "cs", "php", "swift",
  "sh", "bash", "ps1", "bat", "cmd", "css", "scss", "vue", "svelte", "gitignore", "mod", "sum", "lock", "out",
]);

function extension(path: string): string {
  const name = path.replace(/\\/g, "/").split("/").pop() ?? "";
  const at = name.lastIndexOf(".");
  return at < 0 ? name.toLowerCase() : name.slice(at + 1).toLowerCase();
}

export function mediaOf(path: string): Media {
  const ext = extension(path);
  if (ext === "md" || ext === "markdown") return "markdown";
  if (ext === "html" || ext === "htm") return "html";
  if (ext === "pdf") return "pdf";
  if (IMAGE.has(ext)) return "image";
  if (TEXT.has(ext) || /^(readme|license|makefile|dockerfile|procfile)$/i.test(ext)) return "text";
  return "other";
}

/** The type a file is given to be drawn. It comes from the file's name, never from what it says it is. */
export function mimeOf(path: string): string {
  const ext = extension(path);
  if (ext === "svg") return "image/svg+xml";
  if (ext === "jpg") return "image/jpeg";
  if (ext === "ico") return "image/x-icon";
  if (IMAGE.has(ext)) return `image/${ext}`;
  if (ext === "pdf") return "application/pdf";
  return "application/octet-stream";
}

/** One way of looking at a result. */
export type View =
  | { kind: "web"; url: string }
  | { kind: "file"; path: string; media: Media; produced?: boolean }
  | { kind: "output" }
  | { kind: "window" }
  | { kind: "console" };

export const isWeb = (s: string) => /^https?:\/\//i.test(s);
const live = (r?: Pick<RunStatus, "state">) => r?.state === "running" || r?.state === "ready";

function target(open: string): View {
  return isWeb(open) ? { kind: "web", url: open } : { kind: "file", path: open, media: mediaOf(open) };
}

type Item = Pick<Verification, "kind" | "open" | "interactive" | "run">;

/**
 * The views something has right now. shown says it was pressed: nothing that loads
 * from an address or starts anything comes up by itself just because you looked at
 * the page.
 */
export function viewsOf(v: Item, shown = false): View[] {
  const run = v.run;
  const open = (live(run) && run?.open) || v.open;
  const views: View[] = [];
  switch (v.kind) {
    case "service":
      // Only once its address answers: a page asked for too early stays an error page.
      if (open && isWeb(open) && run?.state === "ready") views.push({ kind: "web", url: open });
      if (run) views.push({ kind: "output" });
      break;
    case "app":
      views.push({ kind: "window" });
      if (run) views.push({ kind: "output" });
      break;
    case "command":
      if (v.interactive && run?.console) {
        views.push({ kind: "console" });
        break;
      }
      if (run) views.push({ kind: "output" });
      if (run && !live(run)) {
        if (open) views.push(target(open));
        for (const path of run.produced ?? []) {
          if (path !== open) views.push({ kind: "file", path, media: mediaOf(path), produced: true });
        }
      }
      break;
    case "open":
    case "steps":
      if (open && shown) views.push(target(open));
      break;
  }
  return views;
}

export function viewKey(view: View): string {
  switch (view.kind) {
    case "web":
      return "web:" + view.url;
    case "file":
      return "file:" + view.path;
    default:
      return view.kind;
  }
}

export function viewLabel(view: View): string {
  switch (view.kind) {
    case "web":
      return "網頁";
    case "file":
      return view.path.split("/").pop() ?? view.path;
    case "output":
      return "輸出";
    case "window":
      return "視窗";
    case "console":
      return "命令列視窗";
  }
}

const SHOWY: Media[] = ["html", "pdf", "image", "markdown"];

/**
 * What shows first: what it was meant to show. A command that worked and left a
 * report shows the report; one that failed shows why.
 */
export function firstView(views: View[], run?: Pick<RunStatus, "state">): View | undefined {
  const web = views.find((x) => x.kind === "web");
  if (web) return web;
  if (run?.state === "failed") return views.find((x) => x.kind === "output") ?? views[0];
  const asked = views.find((x) => x.kind === "file" && !x.produced);
  if (asked) return asked;
  for (const media of SHOWY) {
    const file = views.find((x) => x.kind === "file" && x.media === media);
    if (file) return file;
  }
  return views[0];
}

/** The stages about a block: all of one that is, or the items in it that are. */
export function forBlock(stages: Stage[], block: string): Stage[] {
  const out: Stage[] = [];
  for (const s of stages) {
    if (s.blocks?.includes(block)) {
      out.push(s);
      continue;
    }
    const items = s.items.filter((v) => v.blocks?.includes(block));
    if (items.length) out.push({ ...s, items });
  }
  return out;
}

/** How many things can be looked at for a block. */
export const countForBlock = (stages: Stage[], block: string) => forBlock(stages, block).reduce((n, s) => n + s.items.length, 0);

/** The stage a place on the page is in: a stage's own id, or one of its items'. */
export function stageWith(stages: Stage[], id: string): Stage | undefined {
  return stages.find((s) => s.id === id || s.items.some((v) => v.id === id));
}

/** The stages open at first: what runs, and the newest thing to look at; what is only kept if there is nothing else. */
export function openAtFirst(stages: Stage[]): string[] {
  const open = stages.filter((s) => s.source === "live").map((s) => s.id);
  const newest = stages.find((s) => s.source === "request" || s.source === "changeSet");
  if (newest) open.push(newest.id);
  else if (!open.length && stages[0]) open.push(stages[0].id);
  return open;
}

const answered = (r: FlowNode) => r.attrs.status === "answered" && (r.attrs.actions ?? []).length > 0;

/**
 * The requests that just came back with something to look at. The first look only
 * learns what is there: opening a project never jumps anywhere.
 */
export function newlyAnswered(seen: Set<string> | null, requests: FlowNode[]): { seen: Set<string>; fresh: string[] } {
  const now = requests.filter(answered).map((r) => r.id);
  if (!seen) return { seen: new Set(now), fresh: [] };
  return { seen: new Set([...seen, ...now]), fresh: now.filter((id) => !seen.has(id)) };
}

/**
 * Buttons with the same title and kind are one button written more than one
 * way (U2): the newest shows, the older ones fold under it as its earlier ways.
 * The newest is the last listed, unless an older one is running: what runs is
 * never hidden. Order follows where each group first appears.
 */
export function sameButtons<T extends Pick<Verification, "id" | "title" | "kind" | "run">>(items: T[]): { item: T; older: T[] }[] {
  const groups = new Map<string, T[]>();
  for (const v of items) {
    const key = `${v.kind}\u0000${v.title.trim()}`;
    const g = groups.get(key);
    if (g) g.push(v);
    else groups.set(key, [v]);
  }
  return [...groups.values()].map((g) => {
    const head = g.find((v) => live(v.run)) ?? g[g.length - 1];
    return { item: head, older: g.filter((v) => v !== head).reverse() };
  });
}
