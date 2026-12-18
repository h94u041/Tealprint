// Editor groups, like VS Code's split editor: side-by-side groups of tabs.
// Tabs can be dragged within a group, to another group, or to a group's edge
// to split. The block graph opens in the first group; everything else (a
// block's properties, a conversation, settings) opens beside it on the right.
// Pure functions over the layout so the rules are easy to test.

export type Tab =
  | { kind: "graph" }
  | { kind: "welcome" }
  | { kind: "start" }
  | { kind: "settings" }
  | { kind: "block"; id: string }
  | { kind: "session"; id: string }
  | { kind: "doc"; id: string }
  | { kind: "chat"; id: string }
  /** A proposal's questions (spec 27); id "" for the questions of no proposal. */
  | { kind: "answer"; id: string }
  /** The blocks a construction touches and the ones next to them (spec 28). */
  | { kind: "related"; id: string }
  /** A project file to read and mark (spec 28); id is its path. */
  | { kind: "file"; id: string }
  /** The stages and their verifications (spec 28). */
  | { kind: "verify" }
  /** 母層 (item 6): the project itself, above the first level. */
  | { kind: "root" }
  /** A verification's conversation (spec 28). */
  | { kind: "vchat"; id: string }
  /** A tig commit (spec 31); id "" for the list of them. */
  | { kind: "commit"; id: string }
  /** An intent and its history; id "" for the list of them. */
  | { kind: "intent"; id: string }
  /** What the documents have to do with each other. */
  | { kind: "docgraph" }
  /** A construction laid out as its own page (W4): the proposal and its conversation. */
  | { kind: "work"; id: string };

export interface Group {
  tabs: Tab[];
  active: string;
}

export interface Layout {
  groups: Group[];
  /** The group last used; Ctrl+W, Ctrl+Tab and new tabs act on it. */
  focus: number;
  /** Relative widths, one per group. */
  sizes: number[];
}

export const MAX_GROUPS = 4;

export const tabKey = (t: Tab) => ("id" in t ? `${t.kind}:${t.id}` : t.kind);

export const single = (tabs: Tab[]): Layout => ({ groups: [{ tabs, active: tabs[0] ? tabKey(tabs[0]) : "" }], focus: 0, sizes: [1] });

/** Where a tab lives, or -1. */
export function groupOf(l: Layout, key: string): number {
  return l.groups.findIndex((g) => g.tabs.some((t) => tabKey(t) === key));
}

export function activeTab(g: Group | undefined): Tab | null {
  return g?.tabs.find((t) => tabKey(t) === g.active) ?? null;
}

const equal = (n: number) => Array.from({ length: n }, () => 1);

/** Drops empty groups (keeping at least one) and keeps focus in range. */
function tidy(l: Layout): Layout {
  const keep = l.groups.map((g, i) => ({ g, i })).filter(({ g }) => g.tabs.length > 0);
  if (keep.length === 0) return { groups: [{ tabs: [], active: "" }], focus: 0, sizes: [1] };
  if (keep.length === l.groups.length) return { ...l, focus: Math.min(l.focus, l.groups.length - 1) };
  const before = keep.filter(({ i }) => i < l.focus).length;
  const focusKept = keep.some(({ i }) => i === l.focus);
  return {
    groups: keep.map(({ g }) => g),
    focus: Math.min(focusKept ? before : Math.max(0, before - 1), keep.length - 1),
    sizes: keep.length === 1 ? [1] : keep.map(({ i }) => l.sizes[i] ?? 1),
  };
}

const MAIN = new Set<Tab["kind"]>(["graph", "doc", "welcome", "start", "answer", "related", "file", "verify", "root", "docgraph"]);

/** The group a new tab of this kind opens in, splitting off a right group when needed. */
function placement(l: Layout, t: Tab): { layout: Layout; group: number } {
  // The main screen's own pages (spec 24: the steps before construction too;
  // spec 27: a proposal's questions; spec 28: related blocks, files, verifications).
  if (MAIN.has(t.kind)) return { layout: l, group: 0 };
  if (l.groups.length > 1) return { layout: l, group: l.groups.length - 1 };
  const hasGraph = l.groups[0].tabs.some((x) => x.kind === "graph");
  if (!hasGraph) return { layout: l, group: 0 };
  // The graph stays the main view; properties take the narrower right side.
  return { layout: { groups: [...l.groups, { tabs: [], active: "" }], focus: l.focus, sizes: [1.6, 1] }, group: 1 };
}

/** Opens a tab (or shows it where it already is). */
export function open(l: Layout, t: Tab): Layout {
  const key = tabKey(t);
  const at = groupOf(l, key);
  if (at >= 0) return { ...l, groups: l.groups.map((g, i) => (i === at ? { ...g, active: key } : g)), focus: at };
  const { layout, group } = placement(l, t);
  return {
    ...layout,
    groups: layout.groups.map((g, i) => (i === group ? { tabs: [...g.tabs, t], active: key } : g)),
    focus: group,
  };
}

/** Closes a tab; the tab to its left becomes active, and an emptied group goes away. */
export function close(l: Layout, key: string): Layout {
  const at = groupOf(l, key);
  if (at < 0) return l;
  const groups = l.groups.map((g, i) => {
    if (i !== at) return g;
    const idx = g.tabs.findIndex((t) => tabKey(t) === key);
    const tabs = g.tabs.filter((t) => tabKey(t) !== key);
    const active = g.active === key ? (tabs.length ? tabKey(tabs[Math.max(0, idx - 1)]) : "") : g.active;
    return { tabs, active };
  });
  return tidy({ ...l, groups });
}

/** Keeps only the tabs that pass (for example, blocks that still exist). */
export function retain(l: Layout, keep: (t: Tab) => boolean): Layout {
  let next = l;
  for (const g of l.groups) for (const t of g.tabs) if (!keep(t)) next = close(next, tabKey(t));
  return next;
}

export function activate(l: Layout, group: number, key: string): Layout {
  if (!l.groups[group]) return l;
  return { ...l, groups: l.groups.map((g, i) => (i === group ? { ...g, active: key } : g)), focus: group };
}

/** Moves a tab into a group, before another tab or at the end. */
export function move(l: Layout, key: string, to: number, before?: string): Layout {
  const from = groupOf(l, key);
  if (from < 0 || !l.groups[to] || key === before) return l;
  const tab = l.groups[from].tabs.find((t) => tabKey(t) === key)!;
  const groups = l.groups.map((g, i) => {
    let tabs = i === from ? g.tabs.filter((t) => tabKey(t) !== key) : g.tabs;
    let active = g.active;
    if (i === from && i !== to && g.active === key) active = tabs.length ? tabKey(tabs[tabs.length - 1]) : "";
    if (i === to) {
      const at = before ? tabs.findIndex((t) => tabKey(t) === before) : -1;
      tabs = at >= 0 ? [...tabs.slice(0, at), tab, ...tabs.slice(at)] : [...tabs, tab];
      active = key;
    }
    return { tabs, active };
  });
  return tidy({ ...l, groups, focus: to });
}

/** Moves a tab into a new group beside group `target` (VS Code's drop on an editor edge). */
export function split(l: Layout, key: string, target: number, side: "left" | "right"): Layout {
  const from = groupOf(l, key);
  if (from < 0 || !l.groups[target]) return l;
  // Splitting a group's only tab off itself would leave it where it is.
  if (from === target && l.groups[from].tabs.length === 1) return l;
  if (l.groups.length >= MAX_GROUPS) return move(l, key, side === "left" ? Math.max(0, target - 1) : Math.min(l.groups.length - 1, target + 1));
  const tab = l.groups[from].tabs.find((t) => tabKey(t) === key)!;
  const emptied = l.groups.map((g, i) => {
    if (i !== from) return g;
    const tabs = g.tabs.filter((t) => tabKey(t) !== key);
    return { tabs, active: g.active === key ? (tabs.length ? tabKey(tabs[tabs.length - 1]) : "") : g.active };
  });
  const at = side === "left" ? target : target + 1;
  const groups = [...emptied.slice(0, at), { tabs: [tab], active: key }, ...emptied.slice(at)];
  return tidy({ groups, focus: at, sizes: equal(groups.length) });
}

/** Next or previous tab in the focused group (Ctrl+Tab). */
export function cycle(l: Layout, step: 1 | -1): Layout {
  const g = l.groups[l.focus];
  if (!g || g.tabs.length === 0) return l;
  const i = g.tabs.findIndex((t) => tabKey(t) === g.active);
  const next = g.tabs[(i + step + g.tabs.length) % g.tabs.length];
  return activate(l, l.focus, tabKey(next));
}

/** Resizes the two groups on either side of sash `i` by `delta` (a fraction of the total width). */
export function resize(l: Layout, i: number, delta: number): Layout {
  const total = l.sizes.reduce((a, b) => a + b, 0);
  const a = l.sizes[i] + delta * total;
  const b = l.sizes[i + 1] - delta * total;
  const min = 0.12 * total;
  if (a < min || b < min) return l;
  const sizes = [...l.sizes];
  sizes[i] = a;
  sizes[i + 1] = b;
  return { ...l, sizes };
}
