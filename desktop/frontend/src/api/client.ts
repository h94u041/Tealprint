// The single client the UI uses to reach the core (spec 3.4: transport changes
// stay inside this file). Everything goes through the /v1 HTTP API.

export interface RollbackMark {
  seq: number;
  label: string;
  op: string;
  path?: string;
  blocks: string[];
  shared: boolean;
  automatic: boolean;
}

export interface RollbackPlan {
  block: string;
  name: string;
  marks: RollbackMark[];
  batchMarks: RollbackMark[];
  dependents: string[];
}

export interface RollbackResult {
  reverted: number;
  conflicts: { seq: number; label: string; path?: string; reason: string }[];
}

/** Blocks built from the same words of the user (spec 13.1). */
export interface Batch {
  id: string;
  label: string;
  changeSet: string;
  at: string;
  blocks: string[];
}

/** A working document (spec 7). */
export interface DocView {
  id: string;
  name: string;
  kind: "project" | "request" | "block";
  path: string;
  status: "asking" | "writing" | "written" | "failed";
  version: number;
  summary?: string;
  error?: string;
  changeSet?: string;
  blocks: string[];
  content: string;
}

export interface DocVersion {
  version: number;
  object: string;
  actor: string;
  reason: string;
  at: string;
  seq: number;
}

export interface SkeletonNode {
  id: string;
  type: string;
  name?: string;
  layer: number;
  revision: number;
  provisional: boolean;
  actor: string;
  status?: "constructed" | "partial" | "planned";
  missing?: string[];
  parent?: string;
  position?: [number, number];
  /** "unowned" / "unowned-area": code that is not on the blueprint (spec 9). */
  origin?: string;
  /** How the feature does not conform to the working document yet. */
  docMismatch?: string;
}

export interface DriftFinding {
  kind: string;
  severity: "error" | "warning";
  message: string;
  block?: string;
  path?: string;
}

export interface DriftReport {
  findings: DriftFinding[];
  errors: number;
  warnings: number;
  files: number;
}

export interface SkeletonEdge {
  id: string;
  type: string;
  from: string;
  to: string;
}

export interface Skeleton {
  seq: number;
  nodes: SkeletonNode[];
  edges: SkeletonEdge[];
  cyclic?: string[];
}

export interface GraphEdge extends SkeletonEdge {
  attrs?: Record<string, unknown>;
}

export interface NodeDetail {
  seq: number;
  node: SkeletonNode & { attrs: Record<string, unknown> };
  outgoing: GraphEdge[];
  incoming: GraphEdge[];
}

export interface StreamEvent {
  seq: number;
  type: string;
  stream: string;
  actor: string;
}

export interface Connection {
  baseURL: string;
  token: string;
}

export interface ProjectInfo {
  id: string;
  name: string;
  root: string;
  selfHost?: boolean;
}

export interface ProviderView {
  name: string;
  kind: string;
  baseURL?: string;
  model?: string;
  hasKey: boolean;
}

export interface LLMRoute {
  provider: string;
  model?: string;
}

export interface LLMService {
  name: string;
  label: string;
  kind: string;
  baseURL?: string;
  keyURL: string;
  billingURL: string;
}

export interface LLMPreset {
  id: string;
  label: string;
  service: string;
  model: string;
  note: string;
}

export interface LLMSettings {
  services: LLMService[];
  presets: LLMPreset[];
  providers: ProviderView[];
  default?: string;
  routes: Record<string, LLMRoute>;
  kinds: string[];
  tasks: string[];
}

export interface FlowNode {
  id: string;
  type: "Request" | "ChangeSet" | "Question";
  attrs: Record<string, any>;
  revision: number;
  actor: string;
  provisional: boolean;
}

export interface Flow {
  requests: FlowNode[];
  changeSets: FlowNode[];
  questions: FlowNode[];
}

export interface MemoryItem {
  id: string;
  type: string;
  text: string;
  tier: "long-term" | "pending";
  feedback: number;
  objected?: boolean;
  blocks: string[];
  global?: boolean;
}

export interface ActionEvent {
  seq: number;
  type: string;
  actor: string;
  at: string;
  payload: Record<string, any>;
}

export interface Readiness {
  gitInstalled: boolean;
  gitRepo: boolean;
  hasCommits: boolean;
  changed: number;
  languages: string[];
  testCommand: string[];
  ignored: string[];
  ready: boolean;
}

export interface ProjectSetup {
  project: ProjectInfo & { testCommand?: string; noTests?: boolean; ignore?: string[]; handLevel?: string; allowedCommands?: string[]; builder?: string };
  readiness: Readiness;
  tests: string[];
}

export interface PolicyPoint {
  key: string;
  name: string;
  default: string;
  effective: string;
  tightened?: string;
  /** The flow reads this level: you and your answers can move it. */
  adjustable?: boolean;
  /** Otherwise: what decides it. */
  governed?: string;
}

/** One message of a block conversation (積木對話). */
export interface ChatMessage {
  seq: number;
  role: "user" | "assistant" | "proposal" | "sent" | "error";
  text: string;
  /** A proposal to build right away (the click approves). */
  build?: boolean;
  /** The request a sent proposal became. */
  request?: string;
  proposal?: number;
  at: string;
}

/** A piece of document a 比對文檔 reads. */
export interface DocSource {
  document?: string;
  name: string;
  path: string;
  kind: "block" | "request" | "project-section";
  excerpt?: string;
}

/** The result of 比對文檔, kept on the block. */
export interface DocCheck {
  at: string;
  conforms: boolean;
  summary: string;
  mismatches: { text: string; source: string }[];
  sources: DocSource[];
  blockDoc?: string;
  wrote?: boolean;
}

/** One change of a confirmation point's level: by you, or learned from your answers. */
export interface PolicyChange {
  seq: number;
  point: string;
  level: string;
  by: "user" | "memory";
  reason: string;
  at: string;
}

export interface PolicyState {
  points: PolicyPoint[];
  changes: PolicyChange[];
  majorBlockCount: number;
  feedbackThreshold: number;
  relaxAfter: number;
}

export interface Version {
  id: string;
  createdAt: string;
  commit?: string;
  dirty?: boolean;
  status: "building" | "ready" | "failed";
  step?: string;
  error?: string;
  log?: string;
}

export interface Versions {
  running: string;
  state: { repo?: string; installed?: string; current?: string; versions: Version[] };
}

/** One actual result of construction, tied to a block. */
export interface BlockMark {
  seq: number;
  at: string;
  actor: string;
  /** Every block that contains this change (marked more than once when shared). */
  blocks: string[];
  changeSet?: string;
  goal: string;
  mark: {
    op: "add" | "modify" | "delete" | "command" | "install" | "uninstall" | "baseline";
    path?: string;
    command?: string;
    exitCode?: number;
    note?: string;
    detail?: string;
    preview?: string;
    of?: number;
    /** A few words for people; empty: made from the change. */
    label?: string;
    /** Features outside the construction's locked scope this change reached. */
    outside?: string[];
    reverted?: boolean;
    relabeled?: boolean;
    /** A parameter change: taking it back sets the old value. */
    parameter?: string;
    from?: string;
    to?: string;
  };
}

/** An adjustable setting of a feature, tied to a value in the code. */
export interface Parameter {
  id: string;
  block: string;
  feature: string;
  attrs: {
    name: string;
    key?: string;
    kind: "color" | "number" | "integer" | "boolean" | "choice" | "text";
    path: string;
    template: string;
    value: string;
    group?: string;
    unit?: string;
    note?: string;
    min?: number;
    max?: number;
    step?: number;
    options?: string[];
  };
  current: string;
  problem: string;
  provisional: boolean;
  revision: number;
}

export interface ParameterDecl {
  name: string;
  label: string;
  kind: string;
  path: string;
  line: string;
  value: string;
  group?: string;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  options?: string[];
}

/** A block's change history as a git-style graph. */
export interface HistoryLane {
  id: string;
  name: string;
  depth: number;
}

export interface HistoryChange {
  seq: number;
  op: string;
  path?: string;
  command?: string;
  label: string;
  blocks: string[];
  reverted?: boolean;
  preview?: string;
  detail?: string;
}

export interface HistoryEntry {
  seq: number;
  at: string;
  actor: string;
  kind: "construction" | "parameter" | "mark" | "revert" | "label" | "block";
  title: string;
  lanes: string[];
  outside?: string[];
  changeSet?: string;
  status?: string;
  counts?: Record<string, number>;
  changes?: HistoryChange[];
  reverted?: boolean;
}

/** A picture the user sends (base64 data). */
export interface ImageIn {
  mediaType: string;
  data: string;
}

/** Tokens and estimated price of model calls. */
export interface UsageSum {
  calls: number;
  tokens: { inputTokens: number; outputTokens: number; cacheRead?: number; cacheWrite?: number };
  cost: number;
  unknown: number;
  byModel: Record<string, number>;
}

/** What taking a change back would involve. */
export interface RevertCheck {
  path?: string;
  later?: string[];
  shared?: string[];
  cannot?: string;
}

/** A change in a block that other features contain too. */
export interface SharedChange {
  path?: string;
  command?: string;
  others: string[];
  names: string[];
}

/** Calls that are not scoped to a project. */
export class CoreSession {
  constructor(readonly conn: Connection) {}

  private async call<T>(method: string, path: string, body?: unknown): Promise<T> {
    const resp = await fetch(this.conn.baseURL + path, {
      method,
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(data.error ?? `${resp.status}`);
    return data as T;
  }

  projects() {
    return this.call<ProjectInfo[]>("GET", "/v1/projects");
  }

  createProject(name: string, root: string) {
    return this.call<ProjectInfo>("POST", "/v1/projects", { name, root });
  }

  project(id: string) {
    return new CoreClient(this.conn, id);
  }

  llmSettings() {
    return this.call<LLMSettings>("GET", "/v1/settings/llm");
  }

  /** apiKey omitted keeps the stored key; "" removes it. */
  putProvider(name: string, body: { kind: string; baseURL: string; model: string; apiKey?: string }) {
    return this.call<LLMSettings>("PUT", `/v1/settings/llm/providers/${encodeURIComponent(name)}`, body);
  }

  deleteProvider(name: string) {
    return this.call<LLMSettings>("DELETE", `/v1/settings/llm/providers/${encodeURIComponent(name)}`);
  }

  setDefaultProvider(provider: string) {
    return this.call<LLMSettings>("PUT", "/v1/settings/llm/default", { provider });
  }

  setRoute(task: string, route: LLMRoute) {
    return this.call<LLMSettings>("PUT", `/v1/settings/llm/routes/${encodeURIComponent(task)}`, route);
  }

  /** Makes a preset the default model; apiKey omitted keeps the stored key. */
  usePreset(preset: string, apiKey?: string) {
    return this.call<LLMSettings>("PUT", "/v1/settings/llm/preset", { preset, apiKey: apiKey || undefined });
  }

  versions() {
    return this.call<Versions>("GET", "/v1/versions");
  }

  /** Builds the next version of TealPrint from its own source, in the background. */
  buildVersion() {
    return this.call<Versions>("POST", "/v1/versions/build");
  }

  /** Chooses the version that runs after a restart; "" is the installed app. */
  useVersion(id: string) {
    return this.call<Versions>("PUT", "/v1/versions/current", { id });
  }

  testProvider(name: string) {
    return this.call<{ ok: boolean; model?: string; code?: string; error?: string }>("POST", `/v1/settings/llm/providers/${encodeURIComponent(name)}/test`);
  }
}

/** Calls scoped to one project (spec 3.5). */
export class CoreClient {
  private readonly base: string;

  constructor(private readonly conn: Connection, readonly projectId: string) {
    this.base = `${conn.baseURL}/v1/projects/${encodeURIComponent(projectId)}`;
  }

  private async get<T>(path: string, signal?: AbortSignal): Promise<T> {
    const resp = await fetch(this.base + path, {
      headers: { Authorization: `Bearer ${this.conn.token}` },
      signal,
    });
    if (!resp.ok) {
      const body = await resp.json().catch(() => ({}));
      throw new Error(body.error ?? `${resp.status} ${resp.statusText}`);
    }
    return resp.json() as Promise<T>;
  }

  /** Sends commands to the core; a stale expectedRevision fails with "conflict". */
  async commands(commands: { type: string; expectedRevision?: number; payload: unknown }[]) {
    const resp = await fetch(this.base + "/commands", {
      method: "POST",
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ commands }),
    });
    const body = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(resp.status === 409 ? "conflict" : (body.error ?? `${resp.status}`));
    return body as { seq: number };
  }

  skeleton(signal?: AbortSignal) {
    return this.get<Skeleton>("/skeleton", signal);
  }

  node(id: string, signal?: AbortSignal) {
    return this.get<NodeDetail>(`/nodes/${encodeURIComponent(id)}`, signal);
  }

  /** Compares the blueprint with the code; fails when the core has no source folder. */
  drift() {
    return this.get<DriftReport>("/drift");
  }

  private async post<T>(path: string, body?: unknown): Promise<T> {
    const resp = await fetch(this.base + path, {
      method: "POST",
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(data.error ?? `${resp.status}`);
    return data as T;
  }

  private async send<T>(method: string, path: string, body?: unknown): Promise<T> {
    const resp = await fetch(this.base + path, {
      method,
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(data.error ?? `${resp.status}`);
    return data as T;
  }

  setup() {
    return this.get<ProjectSetup>("/setup");
  }

  /** Changes only the given settings. */
  updateProject(patch: {
    name?: string;
    root?: string;
    testCommand?: string;
    noTests?: boolean;
    ignore?: string[];
    handLevel?: string;
    builder?: string;
    allowedCommands?: string[];
  }) {
    return this.send<ProjectSetup>("PATCH", "", patch);
  }

  /** Takes the project off the list; adding the same folder again restores it. */
  removeProject() {
    return this.send<{ ok: boolean }>("DELETE", "");
  }

  /** Makes the folder a Git repo with a first commit. */
  gitInit() {
    return this.send<ProjectSetup>("POST", "/git");
  }

  /** Gives code that no block owns provisional blocks. */
  adopt() {
    return this.post<{ adopted: number }>("/drift/adopt");
  }

  /** Applies the user's choice for a drift finding on a block. */
  resolve(blockId: string, r: { action: "keep" | "merge" | "planned" | "bind" | "accept"; name?: string; into?: string; path?: string }) {
    return this.post(`/blocks/${encodeURIComponent(blockId)}/resolve`, r);
  }

  /** What construction really did to a block and the features in it. */
  marks(blockId: string) {
    return this.get<BlockMark[]>(`/blocks/${encodeURIComponent(blockId)}/marks`);
  }

  /** Marks an existing change with more blocks (it is contained by them too). */
  markAgain(seq: number, blocks: string[]) {
    return this.post(`/marks/${seq}/blocks`, { blocks });
  }

  /** What removing a block would take from other features. */
  removalPreview(blockId: string) {
    return this.get<{ shared: SharedChange[] }>(`/blocks/${encodeURIComponent(blockId)}/removal`);
  }

  /** Removes a block, or creates a question when other features contain parts of it. */
  removeBlock(blockId: string) {
    return this.post<{ removed: boolean; question: string; shared: SharedChange[] }>(`/blocks/${encodeURIComponent(blockId)}/remove`);
  }

  history(blockId: string) {
    return this.get<{ lanes: HistoryLane[]; entries: HistoryEntry[] }>(`/blocks/${encodeURIComponent(blockId)}/history`);
  }

  parameters(blockId: string) {
    return this.get<Parameter[]>(`/blocks/${encodeURIComponent(blockId)}/parameters`);
  }

  addParameter(blockId: string, d: ParameterDecl) {
    return this.post<{ id: string }>(`/blocks/${encodeURIComponent(blockId)}/parameters`, d);
  }

  /** Changes the value in the code (recorded as a change to the block). */
  setParameter(id: string, value: string) {
    return this.send<{ value: string }>("PUT", `/parameters/${encodeURIComponent(id)}`, { value });
  }

  removeParameter(id: string) {
    return this.send("DELETE", `/parameters/${encodeURIComponent(id)}`);
  }

  /** The full text of a stored object (a mark's diff or output). */
  async objectText(hash: string) {
    const resp = await fetch(`${this.base}/objects/${encodeURIComponent(hash)}`, { headers: { Authorization: `Bearer ${this.conn.token}` } });
    if (!resp.ok) throw new Error(`${resp.status}`);
    return resp.text();
  }

  flow() {
    return this.get<Flow>("/flow");
  }

  /** A request; scope locks it to blocks (the AI works on them only); images go with it. */
  request(text: string, scope?: string[], images?: ImageIn[]) {
    return this.post<{ request: string }>("/requests", { text, ...(scope?.length ? { scope } : {}), ...(images?.length ? { images } : {}) });
  }

  /** What rolling a block back involves (spec 8). */
  rollbackPlan(blockId: string) {
    return this.get<RollbackPlan>(`/blocks/${encodeURIComponent(blockId)}/rollback`);
  }

  /** Rolls a block back: directly (segment by segment) or handed to the AI. */
  rollback(blockId: string, r: { mode: "direct" | "ai"; shared: boolean; batch: boolean }) {
    return this.post<RollbackResult | { request: string }>(`/blocks/${encodeURIComponent(blockId)}/rollback`, r);
  }

  /** Same-batch lines: blocks built from the same words, by request or by message. */
  batches(unit: "request" | "message") {
    return this.get<Batch[]>(`/batches?unit=${unit}`);
  }

  /** Marks a feature as not conforming to the working document (reason), or conforming (""). */
  setConformance(blockId: string, reason: string) {
    return this.send<{ ok: boolean }>("PUT", `/blocks/${encodeURIComponent(blockId)}/conformance`, { reason });
  }

  /** A block's conversation and whether a turn is running. */
  chat(blockId: string, signal?: AbortSignal) {
    return this.get<{ messages: ChatMessage[]; busy: boolean }>(`/blocks/${encodeURIComponent(blockId)}/chat`, signal);
  }

  chatSay(blockId: string, text: string) {
    return this.post<{ ok: boolean }>(`/blocks/${encodeURIComponent(blockId)}/chat`, { text });
  }

  chatStop(blockId: string) {
    return this.post<{ ok: boolean }>(`/blocks/${encodeURIComponent(blockId)}/chat/stop`, {});
  }

  /** Sends a proposal from the conversation: a request locked to the block. */
  chatSend(blockId: string, seq: number) {
    return this.post<{ request: string }>(`/blocks/${encodeURIComponent(blockId)}/chat/${seq}/send`, {});
  }

  /** The documents 比對文檔 reads for a block, and its last comparison. */
  blockDocs(blockId: string, signal?: AbortSignal) {
    return this.get<{ sources: DocSource[]; check?: DocCheck }>(`/blocks/${encodeURIComponent(blockId)}/docs`, signal);
  }

  /** 比對文檔: one model call; the result and a provisional 不符文檔 mark land on the block. */
  compareDoc(blockId: string) {
    return this.post<DocCheck>(`/blocks/${encodeURIComponent(blockId)}/compare-doc`, {});
  }

  /** Working documents (spec 7): the project document and request documents. */
  docs() {
    return this.get<{ documents: DocView[]; required: boolean }>("/docs");
  }

  /** Starts the project document: TealPrint reads the project and asks. */
  askProjectDoc() {
    return this.post<{ ok: boolean }>("/docs/project/ask", {});
  }

  writeDoc(id: string) {
    return this.post<{ ok: boolean }>(`/docs/${encodeURIComponent(id)}/write`, {});
  }

  saveDoc(id: string, content: string) {
    return this.send<{ version: number }>("PUT", `/docs/${encodeURIComponent(id)}`, { content });
  }

  docVersions(id: string) {
    return this.get<DocVersion[]>(`/docs/${encodeURIComponent(id)}/versions`);
  }

  /** 施工 on a block: the click is the approval; questions come first when there are any. */
  buildBlock(text: string, block: string) {
    return this.post<{ request: string }>("/requests", { text, scope: [block], build: true });
  }

  /** Talks to the builder while it works. */
  say(changeSet: string, text: string, images: ImageIn[]) {
    return this.post(`/changesets/${changeSet}/messages`, { text, images });
  }

  /** Sets how hard the builder thinks, or its model ("" leaves it). */
  tune(changeSet: string, effort: string, model: string) {
    return this.send("PUT", `/changesets/${changeSet}/session`, { effort, model });
  }

  usage(changeSet?: string) {
    return this.get<UsageSum>(changeSet ? `/changesets/${changeSet}/usage` : "/usage");
  }

  /** A stored picture as a URL the page can show. */
  async objectURL(hash: string) {
    const resp = await fetch(`${this.base}/objects/${encodeURIComponent(hash)}`, { headers: { Authorization: `Bearer ${this.conn.token}` } });
    if (!resp.ok) throw new Error(`${resp.status}`);
    return URL.createObjectURL(await resp.blob());
  }

  /** Names a change in your own words. */
  labelMark(seq: number, label: string, note: string) {
    return this.post(`/marks/${seq}/label`, { label, note });
  }

  revertCheck(seq: number) {
    return this.get<RevertCheck>(`/marks/${seq}/revert`);
  }

  /** Takes one change back; without confirm, a change that affects more answers needsConfirm. */
  async revertMark(seq: number, confirm: boolean): Promise<{ ok: boolean; needsConfirm?: boolean; check: RevertCheck }> {
    const resp = await fetch(`${this.base}/marks/${seq}/revert`, {
      method: "POST",
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ confirm }),
    });
    const data = await resp.json().catch(() => ({}));
    if (resp.status === 409 && data.check) return { ok: false, needsConfirm: true, check: data.check };
    if (!resp.ok) throw new Error(data.error ?? `${resp.status}`);
    return data;
  }

  approve(id: string) {
    return this.post<{ building: boolean }>(`/changesets/${id}/approve`);
  }

  reject(id: string) {
    return this.post(`/changesets/${id}/reject`);
  }

  confirm(id: string) {
    return this.post(`/changesets/${id}/confirm`);
  }

  /** Stops the builder now; the construction can then be undone. */
  stop(id: string) {
    return this.post(`/changesets/${id}/stop`);
  }

  undo(id: string) {
    return this.post(`/changesets/${id}/undo`);
  }

  replan(id: string) {
    return this.post(`/changesets/${id}/replan`);
  }

  answer(questionId: string, answer: string) {
    return this.post<{ ok: boolean; request?: string }>(`/questions/${questionId}/answer`, { answer });
  }

  memory() {
    return this.get<MemoryItem[]>("/memory");
  }

  addMemory(type: string, text: string, blocks: string[]) {
    return this.post("/memory", { type, text, blocks });
  }

  objectMemory(id: string) {
    return this.post(`/memory/${id}/object`);
  }

  policy() {
    return this.get<PolicyState>("/policy");
  }

  setPolicy(point: string, level: string) {
    return this.send<PolicyState>("PUT", `/policy/${point}`, { level });
  }

  resetPolicy(point: string) {
    return this.post<PolicyState>(`/policy/${point}/reset`);
  }

  /** The blocks in Focus now (spec 5.4): the last constructions and the blocks you pointed at. */
  focus() {
    return this.get<string[]>("/focus");
  }

  async actions(changeSet: string) {
    const events = await this.get<{ seq: number; type: string; actor: string; at: string; payload: any }[]>(
      `/actions?changeSet=${encodeURIComponent(changeSet)}`,
    );
    return events.map((e) => ({ ...e, payload: typeof e.payload === "string" ? JSON.parse(e.payload) : e.payload })) as ActionEvent[];
  }

  verify() {
    return this.get<{ ok: boolean; verified: number; error?: string }>("/verify");
  }

  /**
   * Follows the event stream after `after`, reconnecting with backoff.
   * EventSource cannot send an Authorization header, so this reads the SSE
   * body with fetch. Returns a function that stops the stream.
   */
  stream(after: number, onEvent: (e: StreamEvent) => void, onState: (connected: boolean) => void): () => void {
    const abort = new AbortController();
    let last = after;
    let delay = 500;

    const run = async () => {
      while (!abort.signal.aborted) {
        try {
          const resp = await fetch(`${this.base}/stream?after=${last}`, {
            headers: { Authorization: `Bearer ${this.conn.token}` },
            signal: abort.signal,
          });
          if (!resp.ok || !resp.body) throw new Error(`stream ${resp.status}`);
          onState(true);
          delay = 500;
          const reader = resp.body.pipeThrough(new TextDecoderStream()).getReader();
          let buf = "";
          for (;;) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += value;
            let cut: number;
            while ((cut = buf.indexOf("\n\n")) >= 0) {
              const block = buf.slice(0, cut);
              buf = buf.slice(cut + 2);
              const data = block.split("\n").find((l) => l.startsWith("data: "));
              if (!data) continue; // keep-alive comment
              const e = JSON.parse(data.slice(6)) as StreamEvent;
              last = e.seq;
              onEvent(e);
            }
          }
        } catch {
          if (abort.signal.aborted) return;
        }
        onState(false);
        await new Promise((r) => setTimeout(r, delay));
        delay = Math.min(delay * 2, 8000);
      }
    };
    run();
    return () => abort.abort();
  }
}
