// The single client the UI uses to reach the core (spec 3.4: transport changes
// stay inside this file). Everything goes through the /v1 HTTP API.

export interface Reminder extends MemoryItem {
  block: string;
}

/** Something the AI or TealPrint made or changed, waiting for calibration (spec 5.5). */
export interface ProvisionalItem {
  kind: "node" | "edge";
  id: string;
  type: string;
  name: string;
  actor: string;
  revision?: number;
  /** New: rolling back removes it. Otherwise rolling back restores `changed`. */
  new: boolean;
  changed?: string[];
  from?: string;
  to?: string;
  fromName?: string;
  toName?: string;
  /** Where modifying it happens. */
  block?: string;
}

export interface Term {
  id: string;
  name: string;
  meaning: string;
  aliases: string[];
  provisional: boolean;
  revision: number;
}

export interface SearchHit {
  id: string;
  kind: "block" | "definition" | "memory" | "mark" | "doc" | "code";
  title: string;
  ref: string;
  excerpt: string;
  score: number;
}

export interface CoreSettings {
  resident: boolean;
}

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
  kind: "project" | "request" | "block" | "inferred" | "detail" | "actions";
  path: string;
  /** new: only the title TealPrint wrote when the project was opened; nothing asked yet. */
  status: "new" | "asking" | "writing" | "written" | "failed";
  version: number;
  summary?: string;
  error?: string;
  changeSet?: string;
  blocks: string[];
  /** What TealPrint keeps: only from doc(id), or docs({ content: true }). */
  content?: string;
  /** The file as it is in the folder now (what tig's line numbers count): only from doc(id). */
  text?: string;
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
  /** What kind of block tig made (spec 32): bound, no-sentence, baseline, open, rest. */
  origin?: string;
}

export interface SkeletonEdge {
  id: string;
  type: string;
  from: string;
  to: string;
  /** Made by the AI or TealPrint and not calibrated yet. */
  provisional?: boolean;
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

/** The cache key of a node's detail in a skeleton: its revision and its lines. */
export function detailKey(sk: Skeleton | null | undefined, id: string): string | undefined {
  const n = sk?.nodes.find((x) => x.id === id);
  if (!n) return undefined;
  const lines = sk!.edges
    .filter((e) => e.from === id || e.to === id)
    .map((e) => e.id + (e.provisional ? "~" : ""))
    .sort();
  return `${id}@${sk!.seq}@${n.revision}${n.provisional ? "~" : ""}#${lines.join(",")}`;
}

/** The same key from a loaded detail. */
export function detailKeyOf(d: NodeDetail): string {
  const lines = [...d.outgoing, ...d.incoming].map((e) => e.id + (e.provisional ? "~" : "")).sort();
  return `${d.node.id}@${d.node.revision}${d.node.provisional ? "~" : ""}#${lines.join(",")}`;
}

// Runs fn when the page is idle (or soon, where idle callbacks do not exist).
function idle(fn: () => void): () => void {
  return () => {
    const ric = (window as unknown as { requestIdleCallback?: (cb: () => void) => void }).requestIdleCallback;
    if (ric) ric(fn);
    else window.setTimeout(fn, 30);
  };
}

export interface StreamEvent {
  seq: number;
  type: string;
  stream: string;
  actor: string;
  /** What happened; a node event's says which node (and its type, when it is made). */
  payload?: unknown;
}

export interface Connection {
  baseURL: string;
  token: string;
}

/** An MCP server plugged in as reference (U8): a URL (HTTP) or a local command (stdio). */
export interface McpSource {
  name: string;
  url?: string;
  command?: string;
  args?: string[];
  off?: boolean;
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
  /** The preset service this provider stands for (a hand-added one counts too). */
  service?: string;
  /** How it is paid: none = an API key; "subscription" (a Claude subscription token) or
   * "claude_login" (the local Claude Code login) — both go through Claude Code. */
  auth?: string;
}

/** One turn of a conversation Claude Code keeps for TealPrint. */
export interface ConversationTurn {
  seq: number;
  at: string;
  object: string;
  session: string;
  label: string;
  sent?: string;
  brought?: string;
  reply?: string;
  /** What a structured reply says (the reply itself is JSON). */
  gist?: string;
  tools?: string[];
  usage: { inputTokens: number; outputTokens: number; cacheRead?: number; cacheWrite?: number };
  model?: string;
  error?: string;
}

/** Whether a provider's calls are done by the local Claude Code (a subscription). */
export const viaClaudeCode = (p?: ProviderView) => p?.auth === "subscription" || p?.auth === "claude_login";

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

/** A model account signed in on the web: Claude, ChatGPT, Google, OpenRouter. */
export interface ModelLogin {
  name: string;
  label: string;
  installed: boolean;
  loggedIn: boolean;
  added: boolean;
  running: boolean;
  install?: string;
  note?: string;
  error?: string;
}

export interface LLMSettings {
  services: LLMService[];
  presets: LLMPreset[];
  providers: ProviderView[];
  default?: string;
  routes: Record<string, LLMRoute>;
  kinds: string[];
  tasks: string[];
  /** Saved sets of routes, to switch at once. */
  combos: Record<string, Record<string, LLMRoute>>;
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
  /** The project folder is a Git repository: confirmed constructions can be exported as commits. */
  git?: boolean;
  /** Requests and ChangeSets with an interaction with the AI to read (spec 23). */
  tails?: string[];
}

/** One step of what actually happens (spec 20), in a block inside or outside. */
export interface FlowStep {
  block?: string;
  path: string;
  symbol: string;
  line: number;
  what: string;
  data: string;
  verified: boolean;
}

export interface CodeFlow {
  trigger: string;
  kind: string;
  steps: FlowStep[];
}

/** A call or a hand-over of data between blocks inside, or to one outside (spec 30). */
export interface InsideLink {
  id: string;
  from: string;
  to: string;
  fromName?: string;
  toName?: string;
  /** call · event · data */
  via?: string;
  data?: string;
  /** The end that is outside the block, if any. */
  outside?: string;
  provisional?: boolean;
}

/** A smallest block's code. */
export interface CodePart {
  path: string;
  symbol?: string;
  from: number;
  lines: string[];
  more?: boolean;
  /** The part is no longer in the file. */
  missing?: boolean;
}

export type InsideState = "unbuilt" | "none" | "asking" | "unfolding" | "failed" | "unfolded" | "minimal";

/** 檢視 of a block (spec 30): what is inside it, one level down. */
export interface BlockInside {
  block: string;
  name: string;
  state: InsideState;
  unbuilt?: boolean;
  unfolded?: boolean;
  at?: string;
  summary?: string;
  minimal?: boolean;
  reason?: string;
  /** The code changed since it was read: what is shown is the old reading. */
  stale?: boolean;
  staleBlocks: string[];
  uncovered?: string;
  unmatched?: string[];
  truncated?: boolean;
  flows: CodeFlow[];
  links: InsideLink[];
  code?: CodePart[];
  reading: { name: string; files: number; pieces: number; estimate: number; nothing?: boolean };
  question?: string;
  questionText?: string;
  options?: string[];
  error?: string;
  started?: string;
}

/** One piece of the tail: what TealPrint sent, the model thinking, its words, tool calls. */
export interface LiveEntry {
  /** Its number in the subject; 0 for entries from the record. */
  n: number;
  at: string;
  call: string;
  /** call · sent · thinking · text · tool · result · done · error; empty: a raw line only. */
  kind?: string;
  text?: string;
  /** It continues the previous piece of the same kind (a token). */
  delta?: boolean;
  /** The service's own line. */
  raw?: string;
  subject: string;
}

export interface LiveTail {
  entries: LiveEntry[];
  cursor: string;
  /** A call is running now. */
  live: boolean;
  /** Older entries left out (too long). */
  dropped: number;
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
  /** It became long-term memory by itself (事後提示). */
  notice?: string;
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
  project: ProjectInfo & { testCommand?: string; noTests?: boolean; ignore?: string[]; handLevel?: string; permissionMode?: string; parallel?: number; allowedCommands?: string[]; builder?: string; mcpSources?: McpSource[]; smooth?: boolean; directAgentCommands?: string[] };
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

/** What a conversation is about: a block (積木對話) or a verification (驗證對話, spec 28). */
export type ChatAbout = "blocks" | "verifications";

/** A file of the project (spec 28), with the block it belongs to. */
export interface FileEntry {
  path: string;
  block?: string;
}

/** A file's text (up to 1 MB; nothing for a binary file). */
export interface FileContent {
  path: string;
  block?: string;
  size: number;
  binary: boolean;
  truncated: boolean;
  text: string;
  /** Every block the file is in: a file can be in several. */
  blocks?: string[];
}

/** A function or block marked in the code: where a request starts, not its limit. */
export interface CodeAnchor {
  intent: "change" | "request";
  path: string;
  start: number;
  end: number;
  label?: string;
}

/** A button: what an agent offers instead of doing it, run by TealPrint when you press it. */
export interface ButtonSpec {
  kind: "service" | "command" | "app" | "open" | "steps";
  title: string;
  command?: string;
  open?: string;
  dir?: string;
  where?: string;
  steps?: { do: string; expect: string }[];
}

/** Troubleshooting (spec 5.14): one shape for every place that can fail. */
export type TroubleKind = "button" | "request" | "build" | "tig" | "ai";
export type TroubleStatus = "ok" | "bad" | "warn" | "info";

/** Something you can press; says is what pressing it changes. */
export interface TroubleFix {
  id: string;
  label: string;
  says: string;
  kind: "edit" | "stop" | "holder" | "login" | "ask" | "go" | "retry" | "copy";
  args?: Record<string, string>;
}

export interface TroubleFinding {
  check: string;
  title: string;
  status: TroubleStatus;
  seen?: string;
  cause?: string;
  lines?: string[];
  fixes?: TroubleFix[];
}

export interface TroubleReport {
  kind: TroubleKind;
  subject: string;
  title: string;
  at: string;
  findings: TroubleFinding[];
  summary: string;
  worst: TroubleStatus;
}

export interface ButtonItem extends ButtonSpec {
  id: string;
  /** It is in the buttons' document. */
  kept: boolean;
  run?: RunStatus;
}

export interface ButtonList {
  items: ButtonItem[];
  /** A taken port is moved without asking. */
  autoPort: boolean;
  /** The buttons' document. */
  doc: string;
}

/** The question about a port that is taken. */
export interface PortBusy {
  port: number;
  address: string;
  holder?: { pid: number; name: string };
  /** TealPrint itself runs what is on it. */
  managed?: string;
  /** Why it cannot be replaced. */
  why?: string;
  /** A port nothing is on (0: none nearby). */
  free: number;
}

export interface PortChoice {
  choice: "replace" | "other" | "free";
  pid?: number;
  number?: number;
  /** 之後不需詢問. */
  always?: boolean;
}

/** A verification's last run. */
export interface RunStatus {
  state: "running" | "ready" | "passed" | "failed" | "stopped" | "closed";
  exit: number;
  error?: string;
  /** The last line of output (in the list). */
  last?: string;
  /** The output's tail (one verification's run). */
  output?: string;
  started: string;
  ended?: string;
  /** It runs in a console window of its own; its output is there. */
  console?: boolean;
  /** What it actually runs and where it is: a port may have been moved. */
  command?: string;
  open?: string;
  /** Something done about this run you should know of. */
  note?: string;
  /** What a command left behind: the files it changed. */
  produced?: string[];
  /** The AI's reading of the run when it failed (spec 29). */
  diagnosis?: Diagnosis;
}

/** One thing a verification needs: how to tell it is there, how to get it. */
export interface Require {
  what: string;
  check?: string;
  install?: string;
  how?: string;
}

/** One thing a verification needs, as checked now. */
export interface CheckOut extends Require {
  index: number;
  /** Suggested by the AI from a failed run's output. */
  ai?: boolean;
  state: "ok" | "missing" | "ask" | "denied" | "unchecked";
  reason?: string;
  exit?: number;
  output?: string;
}

/** Why the AI thinks a run failed. */
export interface Diagnosis {
  looking?: boolean;
  cause?: "missing" | "bug" | "unknown";
  summary?: string;
  missing?: Require[];
  error?: string;
}

/** A question of the hands rules about a command. */
export interface HandAsk {
  command: string;
  reason: string;
  class: string;
}

/** One thing the independent review judged (spec 35). */
export interface ReviewItem {
  kind: "new" | "related" | "done";
  ref?: string;
  text: string;
  verdict: "conformant" | "partial" | "divergent" | "unknown";
  why?: string;
  evidence?: { source: string; quote: string }[];
}

export interface Review {
  status: "running" | "done" | "failed";
  stage?: string;
  at?: string;
  model?: string;
  error?: string;
  items?: ReviewItem[];
  unexplained?: { file: string; what: string }[];
  checks?: { command: string; ran: boolean; ok: boolean; exit?: number; output?: string; reason?: string }[];
  notShown?: string[];
  testsChanged?: string[];
  relatedLeftOut?: number;
  dropped?: number;
}

/** A planned check the rules ask about before it runs. */
export interface ReviewAsk {
  command: string;
  decision: string;
  class?: string;
  reason?: string;
}

/** A way to verify a construction yourself (spec 28). */
export interface Verification {
  id: string;
  /** Who offered it, for how it is run: none a construction's verification, button a button, live something running with nowhere else to be. */
  source?: "button" | "live";
  /** It is in the buttons' document. */
  kept?: boolean;
  dir?: string;
  title: string;
  kind: "command" | "service" | "app" | "open" | "steps";
  command?: string;
  /** A command you type into: it runs in a console window of its own. */
  interactive?: boolean;
  open?: string;
  where: string;
  requires?: Require[];
  steps?: { do: string; expect: string }[];
  blocks?: string[];
  principle?: string;
  run?: RunStatus;
  /** The installs of what it needs, by index. */
  installs?: Record<string, RunStatus>;
}

/** Something that can be verified, whatever offered it: a stage. */
export interface Stage {
  id: string;
  /** What a construction left, what you asked to see, the buttons you kept, or what else runs. */
  source: "changeSet" | "request" | "kept" | "live";
  /** The blocks it is about. */
  blocks?: string[];
  /** What the planner said, for a request. */
  reply?: string;
  changeSet?: string;
  goal: string;
  status: string;
  /** Still out of the project: it is tried in a copy of what it left. */
  candidate?: boolean;
  /** It left something to take. */
  hasResult?: boolean;
  /** The independent reading of it, and what that runs. */
  review?: Review;
  checks?: string[];
  verifyHow: string[];
  items: Verification[];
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

/** Where a project stands with tig (spec 31). */
export interface TigStatus {
  /** Correspondences written down that nobody has agreed with: they match nothing yet. */
  unconfirmed?: number;
  joined: boolean;
  root: string;
  hasFiles: boolean;
  commits: number;
  baseline?: string;
  /** It came with code and nothing is bound yet: asked once whether to group that code. */
}

/** A sentence of a document, as tig reads it, with the blocks it is in. */
export interface TigSentence {
  path: string;
  block: string;
  heading: string[];
  line: number;
  text: string;
  ids?: string[];
  blocks?: string[];
  hash?: string;
  marked?: string;
  n?: number;
  unsynced?: boolean;
  /** It is in the inferred document: nobody has agreed with it yet. */
  inferred?: boolean;
  intents?: TigSentenceIntent[];
  /** In a set: how it got there. */
  why?: string;
}

/** An intent on a line. Any number of them may cover the same text. */
export interface TigSentenceIntent {
  ref: string;
  short: string;
  text: string;
  state: string;
  revision: number;
  review?: boolean;
  by?: string;
  via?: string;
  from: number;
  to: number;
  commits?: string[];
  /** All that is said about code going with it, decided or not. */
  links?: TigSentenceLink[];
  /** What is said about it and other intents, decided or not. */
  relations?: TigIntentRelation[];
  /** Decisions on it were taken apart and nobody has settled them. */
  disputed?: boolean;
}

/** What is said about an intent and another one. */
export interface TigIntentRelation {
  kind: string;
  /** The other intent's short ID. */
  with: string;
  /** It was said of this intent, from the other one. */
  incoming?: boolean;
  state: string;
  by?: string;
  via?: string;
  actor?: string;
  reason?: string;
  at?: string;
}

/** One thing that happened to an intent. */
export interface TigIntentEvent {
  id: string;
  parent?: string;
  kind: string;
  revision: number;
  text?: string;
  by?: string;
  via?: string;
  actor?: string;
  reason?: string;
  source?: string;
  at: string;
}

/** Decisions on the same state of an intent, taken by people who had not seen each other's. */
export interface TigIntentFork {
  after: string;
  events: TigIntentEvent[];
}

/** An intent as a list shows it. */
export interface TigIntentRow {
  short: string;
  text: string;
  state: string;
  revision: number;
  review?: boolean;
  disputed?: boolean;
  by?: string;
  via?: string;
}

/** An intent with everything that happened to it. */
export interface TigIntentHistory extends TigIntentRow {
  id: string;
  actor?: string;
  log?: TigIntentEvent[];
  forks?: TigIntentFork[];
}

/** Where an intent is in the documents. */
export interface TigPlace {
  path: string;
  line: number;
  ref: string;
}

/** A commit on an intent. */
export interface TigWorkOfIntent {
  short: string;
  kind: string;
  revision: number;
  acceptance: string;
  state: string;
  by?: string;
  via?: string;
  reason?: string;
}

/** One commit said to go with an intent. */
export interface TigSentenceLink {
  commit: string;
  kind: string;
  /** proposed: someone says so, nobody has agreed. confirmed: it stands. */
  state: string;
  acceptance: string;
  by?: string;
  via?: string;
  reason?: string;
  files?: string[];
}

/** What tig answers about an intent's reference. */
export interface TigIntentView {
  short: string;
  state: string;
  revision: number;
  current: number;
  text: string;
  sync: string;
  previous?: { ref: string; text: string; reason?: string };
  by?: string;
  via?: string;
  actor?: string;
  places?: TigPlace[];
  works?: TigWorkOfIntent[];
  from?: string[];
  relations?: TigIntentRelation[];
  rejected?: TigIntentRelation[];
  forks?: TigIntentFork[];
}

/** What tig answers about a commit's reference. */
export interface TigWorkView {
  short: string;
  acceptance: string;
  decision?: { state: string; by?: string; via?: string; actor?: string; reason?: string; at?: string };
  /** The intents it goes with, each with its revision: i7f3a#2. */
  intents?: string[];
}

/** What the documents say about each other. */
export interface TigDocGraph {
  docs: { path: string; title: string; main?: boolean; inferred?: boolean; orphan?: boolean; files?: number }[];
  links: { from: string; to: string; under?: string[] }[];
  missing?: { path: string; line?: number; message: string }[];
}

export interface TigCommitLink {
  id: string;
  short: string;
  intent: string;
  result: string;
  files?: string[];
  gone?: string[];
  sentences?: number[];
  children?: string[];
  foldedIn?: string;
  undone?: boolean;
  /** candidate, accepted or rejected. */
  acceptance?: string;
}

/** Everything the document viewer shows (spec 32). */
export interface TigRelations {
  root: string;
  sentences: TigSentence[];
  commits: TigCommitLink[];
  blocks: { id: string; name: string; kind: string; dashed: boolean; commits?: string[] }[];
}

/** Where a set starts from. */
export interface TigSeeds {
  sentences?: string[];
  commits?: string[];
  files?: string[];
  intents?: string[];
}

/** What a selection leads to: what a construction is handed. */
export interface TigSet {
  sentences?: TigSentence[];
  commits?: { short: string; intent: string; files?: string[]; why?: string }[];
  files?: string[];
  fileWhy?: Record<string, string>;
  baseline?: boolean;
  missing?: string[];
}

export interface CommitBlock {
  id: string;
  name: string;
  parent?: string;
}

/** A tig commit: one intent carried out. */
export interface TigCommit {
  id: string;
  short: string;
  intent: string;
  result: string;
  /** candidate, accepted or rejected. */
  acceptance?: string;
  actor?: string;
  at: string;
  files?: string[];
  marks?: { path: string; line: number; text: string; ids: string[] }[];
  blocks?: CommitBlock[];
  steps?: { kind: string; note?: string; command?: string; exit?: number; before?: string; after?: string; changes?: { path: string; op: string }[] }[];
  children?: TigCommit[];
}

/** A commit a construction wrote. */
export interface CommitRef {
  id: string;
  short: string;
  intent: string;
  bound: boolean;
}

export interface TigFinding {
  /** The text block of the document it is about. */
  block?: string;
  path?: string;
  title?: string;
  line?: number;
  message: string;
  code?: string;
}

export interface TigReport {
  closed?: boolean;
  marks?: number;
  broken?: TigFinding[];
  stale?: TigFinding[];
  undesigned?: string[];
  unbound?: string[];
}

/** One file a history entry changed, and where its diff comes from. */
export interface HistoryFile {
  path: string;
  op: "add" | "modify" | "delete";
  before?: string; // tig trees
  after?: string;
  commit?: string; // a Git commit
  steps?: number[]; // the marks that made it, in order
}

export interface HistoryEntry {
  id: string;
  seq: number;
  at: string;
  time: string;
  actor: string;
  kind: "construction" | "parameter" | "mark" | "external" | "git" | "tig" | "revert" | "label" | "block";
  title: string;
  lanes: string[];
  outside?: string[];
  changeSet?: string;
  status?: string;
  counts?: Record<string, number>;
  changes?: HistoryChange[];
  files?: HistoryFile[];
  reverted?: boolean;
}

/** What documents a block: its own document, and the parts of tealprint.md about it. */
export interface BlockDocView {
  document: DocView | null;
  project?: string;
  sections: { name: string; excerpt: string }[];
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
  /** Every token: input, output and cache. */
  total: number;
  byModelTokens: Record<string, number>;
}

/** One decision the AI made in your place (暢通, W1). */
/** One command of the agent (R1). */
export interface AgentCommand {
  name: string;
  description: string;
  /** builtin, project, user or skill. */
  source: string;
  args?: string;
}

/** A tool Remote Control's agent wants to use: allowed here or on the phone. */
export interface RemoteAsk {
  id: string;
  tool: string;
  description?: string;
  detail?: string;
  at: string;
}

export interface RemoteState {
  on: boolean;
  /** Asked for; the agent has not given the link yet. */
  starting?: boolean;
  name?: string;
  agent?: string;
  session?: string;
  /** Opens the conversation on claude.ai and in the Claude app. */
  url?: string;
  /** How the link to claude.ai stands: ready, connected, reconnecting, failed… */
  bridge?: string;
  since?: string;
  asks?: RemoteAsk[];
  ended?: string;
}

export interface AgentInfo {
  /** The agent in use ("" when none is installed). */
  agent: string;
  commands: AgentCommand[];
  direct: string[];
  remote: RemoteState;
  canRemote: boolean;
  session?: string;
}

export interface AgentRun {
  needsConfirm?: boolean;
  command?: string;
  agent?: string;
  target?: string;
  text?: string;
  error?: string;
  warning?: string;
}

/** A block in the trash (W5): how it went decides how it comes back. */
export interface TrashItem {
  seq: number;
  at: string;
  block: string;
  name: string;
  /** dashed: never built; graph: taken off the graph only; code: a construction removed its code. */
  kind: "dashed" | "graph" | "code";
  changeSet?: string;
  nodes: { id: string; type: string; attrs: Record<string, any> }[];
}

export interface AIDecision {
  seq: number;
  at: string;
  point: "plan" | "approve" | "ask" | "command" | "result" | string;
  changeSet?: string;
  question?: string;
  text: string;
  options?: string[];
  answer: string;
  reason: string;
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
  putProvider(name: string, body: { kind: string; baseURL: string; model: string; apiKey?: string; auth?: string }) {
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

  /** Keeps the routes as they are now under a name. */
  saveCombo(name: string) {
    return this.call<LLMSettings>("PUT", `/v1/settings/llm/combos/${encodeURIComponent(name)}`);
  }

  useCombo(name: string) {
    return this.call<LLMSettings>("POST", `/v1/settings/llm/combos/${encodeURIComponent(name)}/use`);
  }

  deleteCombo(name: string) {
    return this.call<LLMSettings>("DELETE", `/v1/settings/llm/combos/${encodeURIComponent(name)}`);
  }

  /** The model accounts and where each stands (item 1b). */
  logins() {
    return this.call<ModelLogin[]>("GET", "/v1/settings/llm/logins");
  }

  /** Starts a service's own login; url is the page to open, if any. */
  startLogin(name: string) {
    return this.call<{ url?: string; message: string }>("POST", `/v1/settings/llm/logins/${encodeURIComponent(name)}`);
  }

  /** Makes a preset the default model; apiKey omitted keeps the stored key. */
  usePreset(preset: string, apiKey?: string) {
    return this.call<LLMSettings>("PUT", "/v1/settings/llm/preset", { preset, apiKey: apiKey || undefined });
  }

  versions() {
    return this.call<Versions>("GET", "/v1/versions");
  }

  /** The core's own settings: resident keeps it in the tray after the app closes. */
  coreSettings() {
    return this.call<CoreSettings>("GET", "/v1/core/settings");
  }

  putCoreSettings(settings: CoreSettings) {
    return this.call<CoreSettings>("PUT", "/v1/core/settings", settings);
  }

  /** Builds the next version of TealPrint from its own source, in the background. */
  buildVersion() {
    return this.call<Versions>("POST", "/v1/versions/build");
  }

  /** Chooses the version that runs after a restart; "" is the installed app. */
  useVersion(id: string) {
    return this.call<Versions>("PUT", "/v1/versions/current", { id });
  }

  /** What calling an AI needs on this computer; nothing is sent to the service. */
  diagnoseAI() {
    return this.call<TroubleReport>("POST", "/v1/diagnose/ai");
  }

  testProvider(name: string) {
    return this.call<{ ok: boolean; model?: string; code?: string; error?: string }>("POST", `/v1/settings/llm/providers/${encodeURIComponent(name)}/test`);
  }

  /** Whether F9 has a provider (with an API key) to turn speech into text. */
  speechReady() {
    return this.call<{ ready: boolean }>("GET", "/v1/speech");
  }

  /** What was said in a recording (U3); needKey when no provider can transcribe. */
  async transcribe(audio: Blob): Promise<{ ok: boolean; text?: string; needKey?: boolean; error?: string }> {
    const resp = await fetch(this.conn.baseURL + "/v1/speech", {
      method: "POST",
      headers: { Authorization: `Bearer ${this.conn.token}`, "Content-Type": audio.type || "audio/webm" },
      body: audio,
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) throw new Error(data.error ?? `${resp.status}`);
    return data;
  }
}

/** GETs started in this task, by URL: shared by whoever asks for the same one now. */
const sameMoment = new Map<string, Promise<unknown>>();

/** Calls scoped to one project (spec 3.5). */
export class CoreClient {
  private readonly base: string;

  constructor(private readonly conn: Connection, readonly projectId: string) {
    this.base = `${conn.baseURL}/v1/projects/${encodeURIComponent(projectId)}`;
  }

  /** The calls that are not about one project (settings, models). */
  session() {
    return new CoreSession(this.conn);
  }

  /**
   * The same GET asked for by several screens at the same moment (one render's
   * effects) goes out once and they share the answer (2026-11-20 P1). Only within
   * the same task: a later ask, after something changed, always gets its own.
   */
  private get<T>(path: string, signal?: AbortSignal): Promise<T> {
    if (signal) return this.fetchJSON<T>(path, signal);
    const key = this.base + path;
    const was = sameMoment.get(key);
    if (was) return was as Promise<T>;
    const p = this.fetchJSON<T>(path);
    sameMoment.set(key, p);
    setTimeout(() => sameMoment.delete(key), 0);
    return p;
  }

  private async fetchJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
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

  // Details are cached by (node, revision, its lines) (spec 13.3): the same
  // key is never fetched twice, and a detail that does not match the key it
  // was asked for is used once but not kept, so versions are never mixed.
  private details = new Map<string, NodeDetail>();
  private pending = new Map<string, Promise<NodeDetail>>();

  /** A node's detail through the cache; key comes from detailKey. */
  cachedNode(id: string, key: string | undefined, signal?: AbortSignal): Promise<NodeDetail> {
    if (!key) return this.node(id, signal);
    const hit = this.details.get(key);
    if (hit) {
      // Most recently used last, so the oldest go first.
      this.details.delete(key);
      this.details.set(key, hit);
      return Promise.resolve(hit);
    }
    let p = this.pending.get(key);
    if (!p) {
      p = this.node(id).then((d) => {
        if (key === detailKeyOf(d)) {
          this.details.set(key, d);
          if (this.details.size > 400) this.details.delete(this.details.keys().next().value!);
        }
        return d;
      });
      p.finally(() => this.pending.delete(key)).catch(() => {});
      this.pending.set(key, p);
    }
    if (!signal) return p;
    return new Promise((resolve, reject) => {
      signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true });
      p!.then(resolve, reject);
    });
  }

  /** Loads details ahead, one after another while the page is idle (Focus and its neighbours). */
  preload(items: { id: string; key: string | undefined }[]) {
    const todo = items.filter((it) => it.key && !this.details.has(it.key) && !this.pending.has(it.key));
    const next = () => {
      const it = todo.shift();
      if (!it) return;
      this.cachedNode(it.id, it.key).then(idle(next), idle(next));
    };
    idle(next)();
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
    /** The permission mode (item 2): "", acceptEdits, plan or bypass. */
    permissionMode?: string;
    /** A taken port is moved without asking. */
    autoPort?: boolean;
    /** How many constructions build at once (並行施工, 1–4). */
    parallel?: number;
    builder?: string;
    allowedCommands?: string[];
    mcpSources?: McpSource[];
    /** 暢通 (W1): the AI decides in your place. */
    smooth?: boolean;
    /** Agent commands that run without asking (R4). */
    directAgentCommands?: string[];
  }) {
    return this.send<ProjectSetup>("PATCH", "", patch);
  }

  /** The agent, its commands, which run without asking, and Remote Control (R1–R4). */
  agentInfo() {
    return this.get<AgentInfo>("/agent");
  }

  /** Runs an agent command on the project's conversation; not on the list, it answers needsConfirm first. */
  runAgent(line: string, confirm = false, always = false) {
    return this.post<AgentRun>("/agent/run", { line, confirm, always });
  }

  /** Turns Remote Control on (asks first like a command) or off. */
  remoteControl(on: boolean, confirm = false, always = false) {
    return this.post<RemoteState & { needsConfirm?: boolean; target?: string; agent?: string }>("/agent/remote", { on, confirm, always });
  }

  /** Allows, or not, what Remote Control's agent asked. */
  answerRemote(id: string, allow: boolean) {
    return this.post<RemoteState>("/agent/remote/answer", { id, allow });
  }

  /** What the AI decided in your place (暢通), newest first. */
  decisions() {
    return this.get<AIDecision[]>("/decisions");
  }

  /** Takes the project off the list; adding the same folder again restores it. */
  removeProject() {
    return this.send<{ ok: boolean }>("DELETE", "");
  }

  /** Makes the folder a Git repo with a first commit. */
  gitInit() {
    return this.send<ProjectSetup>("POST", "/git");
  }

  /** Future directions to bring up for these blocks (spec 6). */
  reminders(blocks: string[]) {
    return this.get<Reminder[]>(`/reminders?blocks=${blocks.map(encodeURIComponent).join(",")}`);
  }

  ignoreReminder(memory: string, block: string) {
    return this.post<{ ok: boolean }>("/reminders/ignore", { memory, block });
  }

  /** Makes a pending memory long-term memory. */
  acceptMemory(id: string) {
    return this.post<{ ok: boolean }>(`/memory/${encodeURIComponent(id)}/accept`);
  }

  /** The glossary: terms with their meaning and aliases. */
  glossary() {
    return this.get<Term[]>("/glossary");
  }

  addTerm(t: { name: string; meaning: string; aliases: string[] }) {
    return this.post<Term[]>("/glossary", t);
  }

  putTerm(id: string, t: { name: string; meaning: string; aliases: string[]; revision: number }) {
    return this.send<Term[]>("PUT", `/glossary/${encodeURIComponent(id)}`, t);
  }

  /** Full-text search over blocks, terms, memory, marks, documents and code. */
  search(q: string, kinds?: string[]) {
    const k = kinds?.length ? `&kinds=${kinds.join(",")}` : "";
    return this.get<SearchHit[]>(`/search?q=${encodeURIComponent(q)}${k}`);
  }

  /** What construction really did to a block and the features in it. */
  marks(blockId: string) {
    return this.get<BlockMark[]>(`/blocks/${encodeURIComponent(blockId)}/marks`);
  }

  /** One file's diff in a block's history (long unchanged stretches folded). */
  historyDiff(f: HistoryFile, steps?: number[]) {
    const q = new URLSearchParams({ path: f.path });
    if (steps) q.set("marks", steps.join(","));
    else if (f.commit) q.set("commit", f.commit);
    else if (f.before || f.after) {
      if (f.before) q.set("before", f.before);
      if (f.after) q.set("after", f.after);
    } else if (f.steps?.length) q.set("marks", f.steps.join(","));
    return this.get<{ diff: string }>(`/history/diff?${q}`);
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

  tigStatus() {
    return this.get<TigStatus>("/tig");
  }

  /** Your answer: group the code the project came with as one hashid, or not. */

  tigRelations() {
    return this.get<TigRelations>("/tig/relations");
  }

  tigSet(seeds: TigSeeds) {
    return this.post<TigSet>("/tig/set", seeds);
  }

  /** What an intent says, and its revision before. */
  tigShowIntent(ref: string) {
    return this.get<{ intent?: TigIntentView }>(`/tig/show?ref=${encodeURIComponent(ref)}`);
  }

  /** What a reference means: an intent, a line, a commit or an event. */
  tigShow(ref: string) {
    return this.get<{ ref: string; kind: string; intent?: TigIntentView; work?: TigWorkView; line?: { hash: string; text: string; places?: TigPlace[]; intents?: string[] }; event?: TigIntentEvent & { short: string } }>(`/tig/show?ref=${encodeURIComponent(ref)}`);
  }

  /** Every intent, whatever became of it. */
  tigIntents() {
    return this.get<TigIntentRow[]>("/tig/intents");
  }

  /** An intent and everything that happened to it. */
  tigIntentLog(ref: string) {
    return this.get<TigIntentHistory>(`/tig/intents/${encodeURIComponent(ref)}/log`);
  }

  /** What the documents say about each other: only what is written down. */
  tigDocGraph() {
    return this.get<TigDocGraph>("/tig/docgraph");
  }

  /** Your decision on what two intents have to do with each other. */
  tigRelate(from: string, to: string, kind: string, state: "confirmed" | "rejected", reason?: string) {
    return this.post<unknown>("/tig/relate", { from, to, kind, state, reason });
  }

  /** Your decision on what a sentence means. */
  tigDecideIntent(intent: string, action: "confirm" | "reject" | "retire", reason?: string) {
    return this.post<unknown>("/tig/intent", { intent, action, reason });
  }

  /** Your decision on a commit that is a candidate. Rejecting only records it. */
  tigDecideWork(work: string, state: "accepted" | "rejected", reason?: string) {
    return this.post<unknown>("/tig/accept", { work, state, reason });
  }

  /** Your decision on whether some code goes with a sentence. */
  tigDecideLink(intent: string, work: string, state: "confirmed" | "rejected", reason?: string) {
    return this.post<unknown>("/tig/link", { intent, work, state, reason });
  }

  /** 逆向標記: the program proposes what the lines point at; the AI's part asks first. */
  tigAnalyze() {
    return this.post<{ question?: string; started: boolean; proposed: number; openLines: number; openFiles: number }>("/tig/analyze");
  }

  /** All the code as one hashid and every line goes with it; asks first. */
  tigForceInit() {
    return this.post<{ question: string }>("/tig/force-init");
  }

  /** A construction from what you picked in the document viewer: now, or into the queue. */
  requestSet(text: string, seeds: TigSeeds, now: boolean) {
    return this.post<{ request: string }>("/requests", { text, seeds, ...(now ? { build: true } : { queue: true }) });
  }

  tigSetRoot(root: string) {
    return this.send<TigStatus>("PATCH", "/tig", { root });
  }

  tigCommits() {
    return this.get<TigCommit[]>("/tig/commits");
  }

  tigCommit(ref: string) {
    return this.get<TigCommit>(`/tig/commits/${encodeURIComponent(ref)}`);
  }

  tigBlockCommits(id: string) {
    return this.get<TigCommit[]>(`/tig/blocks/${encodeURIComponent(id)}/commits`);
  }

  tigCheck() {
    return this.get<TigReport>("/tig/check");
  }

  tigLog() {
    return this.get<unknown>("/tig/log");
  }

  tigScan() {
    return this.post<unknown>("/tig/scan");
  }

  /** A request; scope locks it to blocks (the AI works on them only); images go with it. */
  request(text: string, scope?: string[], images?: ImageIn[]) {
    return this.post<{ request: string }>("/requests", { text, ...(scope?.length ? { scope } : {}), ...(images?.length ? { images } : {}) });
  }

  /** Asking to see a result: what becomes of it shows on the verification page. */
  requestVerify(text: string, scope?: string[]) {
    return this.post<{ request: string }>("/requests", { text, verify: true, ...(scope?.length ? { scope } : {}) });
  }

  /** A request that starts from a function or block marked in the code (spec 28). */
  requestFrom(text: string, anchor: CodeAnchor) {
    return this.post<{ request: string }>("/requests", { text, anchor });
  }

  /** The project's files (what Git sees), each with its block. */
  files() {
    return this.get<{ files: FileEntry[]; truncated: boolean }>("/files");
  }

  fileContent(path: string, signal?: AbortSignal) {
    return this.get<FileContent>(`/files/content?path=${encodeURIComponent(path)}`, signal);
  }

  /** The buttons this project keeps, and whatever else is running. */
  buttons(signal?: AbortSignal) {
    return this.get<ButtonList>("/buttons", signal);
  }

  /** How a button is doing: what it is called here, and its last run. */
  buttonStatus(spec: ButtonSpec) {
    return this.post<ButtonItem>("/buttons/status", spec);
  }

  /** Pressing a button: the hands rules may ask, a taken port is asked about; otherwise TealPrint runs it. */
  /** A file of the project as bytes, for a result to draw; a verification looks where it runs. */
  async resultFile(path: string, verification?: string) {
    const query = `path=${encodeURIComponent(path)}${verification ? `&verification=${encodeURIComponent(verification)}` : ""}`;
    const resp = await fetch(`${this.base}/results/file?${query}`, { headers: { Authorization: `Bearer ${this.conn.token}` } });
    if (!resp.ok) {
      const body = await resp.json().catch(() => null);
      throw new Error(body?.error ?? `${resp.status}`);
    }
    return resp.blob();
  }

  /** Why a web address will not show inside a page ("": nothing says so). */
  frameRefusal(url: string) {
    return this.post<{ refusal: string }>("/frame", { url }).then((r) => r.refusal);
  }

  /** Brings the window of what a button runs forward. */
  focusButton(id: string) {
    return this.post<{ focused: boolean }>(`/buttons/${encodeURIComponent(id)}/focus`, {}).then((r) => r.focused);
  }

  /** Brings the window of what a verification runs forward. */
  focusVerification(id: string) {
    return this.post<{ focused: boolean }>(`/verifications/${encodeURIComponent(id)}/focus`, {}).then((r) => r.focused);
  }

  pressButton(spec: ButtonSpec, more: { allow?: "once" | "always"; port?: PortChoice; restart?: boolean } = {}) {
    return this.post<{ id?: string; started?: boolean; shown?: boolean; ask?: HandAsk; busy?: PortBusy; address?: string; note?: string }>("/buttons/run", { ...spec, ...more });
  }

  addButton(spec: ButtonSpec) {
    return this.post<ButtonItem>("/buttons", spec);
  }

  removeButton(id: string) {
    return this.post<{ ok: boolean }>("/buttons/remove", { id });
  }

  stopButton(id: string) {
    return this.post<{ stopped: boolean }>(`/buttons/${encodeURIComponent(id)}/stop`, {});
  }

  /** Looks into why something does not work; changes nothing. */
  diagnose(kind: TroubleKind, id = "") {
    return this.post<TroubleReport>("/diagnose", { kind, id });
  }

  /** Presses a fix the last report offered (edit, stop, holder). An edit answers with the rewritten button. */
  diagnoseFix(kind: TroubleKind, id: string, fix: string) {
    return this.post<{ done: boolean; id?: string; button?: ButtonSpec }>("/diagnose/fix", { kind, id, fix });
  }

  /** A run with its output ({} when it never ran). */
  buttonOutput(id: string) {
    return this.get<Partial<RunStatus>>(`/buttons/${encodeURIComponent(id)}/run`);
  }

  /** Stages and their verifications, newest first (spec 28). */
  verifications(signal?: AbortSignal) {
    return this.get<Stage[]>("/verifications", signal);
  }

  /** A verification's last run with its output ({} when it has not run). */
  verificationRun(id: string, signal?: AbortSignal) {
    return this.get<Partial<RunStatus>>(`/verifications/${encodeURIComponent(id)}/run`, signal);
  }

  /**
   * Runs a verification under the hands rules: an asked command comes back as
   * ask until allowed. What it needs is checked first; when something is
   * missing the checks come back (prepare) instead. One that opens something
   * comes back as open: opening is the app's.
   */
  runVerification(id: string, allow?: "once" | "always", skipChecks?: boolean, port?: PortChoice, restart?: boolean) {
    return this.post<{ started?: boolean; ask?: HandAsk; prepare?: CheckOut[]; open?: boolean; busy?: PortBusy }>(`/verifications/${encodeURIComponent(id)}/run`, {
      ...(allow ? { allow } : {}),
      ...(skipChecks ? { skipChecks } : {}),
      ...(port ? { port } : {}),
      ...(restart ? { restart } : {}),
    });
  }

  /** Checks one thing a verification needs again (allow: once you said the check may run). */
  checkRequire(id: string, index: number, allow?: "once" | "always") {
    return this.post<{ check?: CheckOut; ask?: HandAsk }>(`/verifications/${encodeURIComponent(id)}/requires/${index}/check`, allow ? { allow } : {});
  }

  /** Installs one thing a verification needs with its command, under the hands rules. */
  installRequire(id: string, index: number, allow?: "once" | "always") {
    return this.post<{ started?: boolean; ask?: HandAsk }>(`/verifications/${encodeURIComponent(id)}/requires/${index}/install`, allow ? { allow } : {});
  }

  stopVerification(id: string) {
    return this.post<{ stopped: boolean }>(`/verifications/${encodeURIComponent(id)}/stop`, {});
  }

  /** 變成修正需求: a request that starts from the verification (the steps that did not pass, 0-based). */
  failVerification(id: string, note: string, steps: number[]) {
    return this.post<{ request: string }>(`/verifications/${encodeURIComponent(id)}/fail`, { note, steps });
  }

  /** What rolling a block back involves (spec 8). */
  rollbackPlan(blockId: string) {
    return this.get<RollbackPlan>(`/blocks/${encodeURIComponent(blockId)}/rollback`);
  }

  /** Rolls a block back: directly (segment by segment) or handed to the AI. */
  rollback(blockId: string, r: { mode: "direct" | "ai"; shared: boolean; batch: boolean }) {
    return this.post<RollbackResult | { request: string }>(`/blocks/${encodeURIComponent(blockId)}/rollback`, r);
  }

  /** Marks a feature as not conforming to the working document (reason), or conforming (""). */
  setConformance(blockId: string, reason: string) {
    return this.send<{ ok: boolean }>("PUT", `/blocks/${encodeURIComponent(blockId)}/conformance`, { reason });
  }

  /** The conversation Claude Code keeps for an object (a block; "" the project). */
  conversation(object: string) {
    return this.get<{ dir: string; turns: ConversationTurn[] }>(`/conversations?object=${encodeURIComponent(object)}`);
  }

  /** A block's (or a verification's) conversation and whether a turn is running. */
  chat(id: string, signal?: AbortSignal, about: ChatAbout = "blocks") {
    return this.get<{ messages: ChatMessage[]; busy: boolean }>(`/${about}/${encodeURIComponent(id)}/chat`, signal);
  }

  chatSay(id: string, text: string, about: ChatAbout = "blocks") {
    return this.post<{ ok: boolean }>(`/${about}/${encodeURIComponent(id)}/chat`, { text });
  }

  chatStop(id: string, about: ChatAbout = "blocks") {
    return this.post<{ ok: boolean }>(`/${about}/${encodeURIComponent(id)}/chat/stop`, {});
  }

  /** Sends a proposal from the conversation: a request locked to the block (or starting from the verification). */
  chatSend(id: string, seq: number, about: ChatAbout = "blocks") {
    return this.post<{ request: string }>(`/${about}/${encodeURIComponent(id)}/chat/${seq}/send`, {});
  }

  /** Working documents (spec 7): the project document and request documents. Without their texts unless asked. */
  docs(o?: { content?: boolean }) {
    return this.get<{ documents: DocView[]; required: boolean }>(o?.content ? "/docs?content=1" : "/docs");
  }

  /** One working document with its texts: what TealPrint keeps (content) and the file now (text). */
  doc(id: string) {
    return this.get<DocView>(`/docs/${encodeURIComponent(id)}`);
  }

  /** Starts the project document: TealPrint reads the project and asks. */
  askProjectDoc() {
    return this.post<{ ok: boolean; document: string }>("/docs/project/ask", {});
  }

  /** Something added while waiting on a document (spec 25): used this time. */
  supplementDoc(id: string, text: string) {
    return this.post<{ ok: boolean }>(`/docs/${encodeURIComponent(id)}/supplement`, { text });
  }

  /** Something added while a request is planned (spec 25): planned again with it. */
  supplementRequest(id: string, text: string) {
    return this.post<{ ok: boolean }>(`/requests/${id}/supplement`, { text });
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

  /** 「加入佇列」 on a block: planned into a proposal that waits for your approval. */
  queueBlock(text: string, block: string) {
    return this.post<{ request: string }>("/requests", { text, scope: [block], queue: true });
  }

  /** Stops a planning; what it would have proposed is not used. */
  cancelRequest(id: string) {
    return this.post(`/requests/${id}/cancel`);
  }

  /**
   * Removes a construction from the list (W3). One that changed files answers
   * needsConfirm with them first; confirmed, a request takes its changes out.
   */
  removeChangeSet(id: string, confirm = false) {
    return this.post<{ removed?: boolean; request?: string; needsConfirm?: boolean; files?: string[] }>(`/changesets/${id}/remove`, { confirm });
  }

  /** Plans a failed request again, as it was sent. */
  retryRequest(id: string) {
    return this.post(`/requests/${id}/retry`);
  }

  /** Removes a failed request from the work list. */
  dropRequest(id: string) {
    return this.post(`/requests/${id}/drop`);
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

  /**
   * The tail of a queue item's interaction with the AI (spec 23): a request's
   * planning, or a ChangeSet's (its request's planning, then its construction).
   * Without a cursor it includes the record; pass the returned cursor for what is new.
   */
  live(id: string, cursor = "") {
    return this.get<LiveTail>(`/live/${id}?cursor=${encodeURIComponent(cursor)}`);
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

  /** Accepts a construction. A clash with the project comes back as a question. */
  confirm(id: string) {
    return this.post(`/changesets/${id}/confirm`);
  }

  /** Reads a finished construction independently. What the rules ask about comes back first. */
  review(id: string, allow?: "once" | "skip") {
    return this.post<{ started?: boolean; ask?: ReviewAsk[] }>(`/changesets/${id}/review`, allow ? { allow } : {});
  }

  stopReview(id: string) {
    return this.post<{ stopped: boolean }>(`/changesets/${id}/review/stop`);
  }

  /** Changes what a proposal stands on. */
  setBase(id: string, base: { kind: string; on?: string }) {
    return this.post(`/changesets/${id}/base`, base);
  }

  /** Exports a confirmed construction to Git as one commit. */
  commit(id: string) {
    return this.post<{ commit: string }>(`/changesets/${id}/commit`);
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

  /** The blocks in Focus now (spec 5.4): what you keep paying attention to, highest score first. */
  focus() {
    return this.get<{ blocks: { block: string; score: number }[]; threshold: number }>("/focus").then((r) => r.blocks.map((b) => b.block));
  }

  /** Attention: you opened a block, or put it in or out of Focus yourself. */
  touchFocus(block: string, kind: "open" | "pin" | "remove") {
    return this.post<unknown>(`/focus/${encodeURIComponent(block)}`, { kind });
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
