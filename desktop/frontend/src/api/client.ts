// The single client the UI uses to reach the core (spec 3.4: transport changes
// stay inside this file). Everything goes through the /v1 HTTP API.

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
  project: ProjectInfo & { testCommand?: string; noTests?: boolean; ignore?: string[] };
  readiness: Readiness;
  tests: string[];
}

export interface PolicyPoint {
  key: string;
  name: string;
  default: string;
  effective: string;
  tightened?: string;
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
  updateProject(patch: { name?: string; root?: string; testCommand?: string; noTests?: boolean; ignore?: string[] }) {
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
  resolve(blockId: string, r: { action: "keep" | "merge" | "planned" | "bind"; name?: string; into?: string; path?: string }) {
    return this.post(`/blocks/${encodeURIComponent(blockId)}/resolve`, r);
  }

  flow() {
    return this.get<Flow>("/flow");
  }

  request(text: string) {
    return this.post<{ request: string }>("/requests", { text });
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

  undo(id: string) {
    return this.post(`/changesets/${id}/undo`);
  }

  replan(id: string) {
    return this.post(`/changesets/${id}/replan`);
  }

  answer(questionId: string, answer: string) {
    return this.post(`/questions/${questionId}/answer`, { answer });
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
    return this.get<{ points: PolicyPoint[]; majorBlockCount: number; feedbackThreshold: number }>("/policy");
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
