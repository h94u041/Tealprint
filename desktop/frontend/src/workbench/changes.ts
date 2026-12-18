// What an event changes (P1 of the 2026-11-20 optimisation plan). A screen
// reads again only when an event touches what it shows, instead of every
// screen reading everything on every event. An event this table does not know
// changes everything: better read too much than show something stale.

/** The kinds of data the screens read from the core. */
export const TOPICS = ["blocks", "flow", "docs", "tig", "files", "buttons", "hands", "usage", "setup", "chat", "memory"] as const;
export type Topic = (typeof TOPICS)[number];

/** Node types (the core's type registry) and what else changes with them; every node is in the skeleton (blocks). */
export const NODE_TOPICS: Record<string, readonly Topic[]> = {
  Block: ["blocks", "tig", "flow"],
  Contract: ["blocks", "tig", "flow"],
  Constraint: ["blocks", "tig", "flow"],
  Artifact: ["blocks", "tig", "flow"],
  FutureDirection: ["blocks", "tig", "flow"],
  Document: ["blocks", "docs", "tig"],
  Request: ["blocks", "flow"],
  ChangeSet: ["blocks", "flow", "tig", "files"],
  Question: ["blocks", "flow"],
  Decision: ["blocks", "flow"],
  Verification: ["blocks", "flow", "buttons"],
  Note: ["blocks", "memory"],
  Definition: ["blocks", "memory"],
  Parameter: ["blocks", "memory", "setup"],
};

/** Events on the action stream (and the few domain events that are not about one node). */
export const EVENT_TOPICS: Record<string, readonly Topic[]> = {
  // Buttons and services (spec 5.13, 5.14).
  ActionStarted: ["buttons"],
  ActionEnded: ["buttons"],
  ActionStopped: ["buttons"],
  PortReplaced: ["buttons"],
  TroubleFixed: ["buttons"],
  FocusTouched: ["buttons"],
  // The hands' rules: a button waiting for you, a construction's asks.
  HandGate: ["hands", "buttons", "flow"],
  PolicyChanged: ["setup", "hands"],
  PolicyFeedback: ["setup", "hands"],
  SessionTuned: ["setup", "hands"],
  // Documents, the folder, tig.
  DocumentWritten: ["docs", "tig", "files"],
  BaselineTaken: ["files", "tig"],
  ChangeMarked: ["tig", "files", "flow"],
  ChangeLabeled: ["tig", "files", "flow"],
  ChangeReverted: ["tig", "files", "flow", "blocks"],
  // Construction.
  BuildProgress: ["flow"],
  BuilderReported: ["flow"],
  ToolActionRecorded: ["flow"],
  ChainWaiting: ["flow"],
  AIDecided: ["flow"],
  // The AI: cost and conversations.
  LLMCalled: ["usage"],
  LLMUsage: ["usage"],
  LLMTranscript: ["chat"],
  AIConversation: ["chat"],
  BlockChat: ["chat"],
  UserSaid: ["chat"],
  // Memory.
  ReminderIgnored: ["memory"],
  // The model behind a capability.
  CapabilitySwitched: ["blocks", "setup"],
};

/** The node events: what they change depends on the node's type. */
const NODE_EVENTS = new Set(["NodeCreated", "NodeUpdated", "NodeConfirmed", "NodeRemoved"]);
const EDGE_EVENTS = new Set(["EdgeCreated", "EdgeConfirmed", "EdgeRemoved"]);

export interface ChangeEvent {
  type: string;
  stream: string;
  payload?: unknown;
}

/**
 * Remembers each node's type from the events that create nodes, so later
 * events about the node (they carry only its id) know what they change.
 */
export class NodeKinds {
  private kinds = new Map<string, string>();
  learn(e: ChangeEvent) {
    if (e.type !== "NodeCreated") return;
    const p = e.payload as { id?: unknown; type?: unknown } | undefined;
    if (typeof p?.id === "string" && typeof p.type === "string") this.kinds.set(p.id, p.type);
  }
  of(id: string) {
    return this.kinds.get(id);
  }
}

/** What an event changes. Unknown: everything. */
export function topicsOf(e: ChangeEvent, kinds?: NodeKinds): readonly Topic[] {
  if (NODE_EVENTS.has(e.type)) {
    const p = e.payload as { id?: unknown; type?: unknown } | undefined;
    const type = typeof p?.type === "string" ? p.type : typeof p?.id === "string" ? kinds?.of(p.id) : undefined;
    return (type && NODE_TOPICS[type]) || TOPICS;
  }
  if (EDGE_EVENTS.has(e.type)) return ["blocks", "flow", "tig"];
  return EVENT_TOPICS[e.type] ?? TOPICS;
}

export type Counts = Record<Topic, number>;

export const noCounts = (): Counts => Object.fromEntries(TOPICS.map((t) => [t, 0])) as Counts;

/** Counts after these topics changed once each. */
export function bump(c: Counts, topics: Iterable<Topic>): Counts {
  const next = { ...c };
  for (const t of new Set(topics)) next[t] += 1;
  return next;
}

/** One number for a set of topics: it changes whenever any of them changes (for effect dependencies). */
export function sumOf(c: Counts, topics: readonly Topic[]): number {
  let n = 0;
  for (const t of topics) n += c[t];
  return n;
}
