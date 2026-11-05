import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import type { CommitBlock, CommitRef, CoreClient, TigCommit, TigFinding, TigReport } from "../api/client";
import { IconChevron } from "./Icons";

// tig (spec 31): a sentence of the design names commits by their hashids, and
// a commit names the changes that carried it out. A commit is never one line
// of code, so where it leads is shown as blocks: several, or one with the
// small ones inside it.

const Ctx = createContext<((ref: string) => void) | null>(null);

export function TigRefProvider(props: { onOpen: (ref: string) => void; children: ReactNode }) {
  return <Ctx.Provider value={props.onOpen}>{props.children}</Ctx.Provider>;
}

/** A hashid: opens its commit. */
export function HashChip({ id }: { id: string }) {
  const open = useContext(Ctx);
  if (!open) return <code className="hash-chip">{id}</code>;
  return (
    <button
      className="hash-chip"
      title="打開這個 commit"
      onClick={(e) => {
        e.stopPropagation();
        open(id);
      }}
    >
      {id}
    </button>
  );
}

const RESULT: Record<string, string> = { done: "完成", passed: "通過", failed: "失敗", "rolled-back": "已撤回", abandoned: "放棄", folded: "折疊", baseline: "舊程式" };
const OP: Record<string, string> = { add: "新增", modify: "修改", delete: "刪除" };
const ACTOR: Record<string, string> = { user: "你", "tealprint-agent": "施工者", "claude-code": "Claude Code", "tealprint-ai": "TealPrint AI" };

/** A file an edit changed, its diff shown on demand. */
function ChangedFile(props: { client: CoreClient; path: string; op: string; before?: string; after?: string; onOpenFile: (path: string) => void }) {
  const [diff, setDiff] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const toggle = () => {
    setOpen((v) => !v);
    if (diff === null) {
      props.client
        .historyDiff({ path: props.path, op: props.op as "add" | "modify" | "delete", before: props.before, after: props.after })
        .then((r) => setDiff(r.diff))
        .catch((e) => setDiff(`@@ ${String(e)} @@`));
    }
  };
  return (
    <div className="commit-file">
      <div className="commit-file-row">
        <button className="commit-file-toggle" onClick={toggle}>
          <IconChevron open={open} size={12} />
          <span className="tag">{OP[props.op] ?? props.op}</span>
          <span className="mono">{props.path}</span>
        </button>
        <button className="link" onClick={() => props.onOpenFile(props.path)}>
          打開檔案
        </button>
      </div>
      {open && (
        <pre className="md-code diff">
          {(diff ?? "載入中…").split("\n").map((l, i) => (
            <span key={i} className={l.startsWith("+") ? "plus" : l.startsWith("-") ? "minus" : ""}>
              {l + "\n"}
            </span>
          ))}
        </pre>
      )}
    </div>
  );
}

/** The blocks a commit reached: a block with the small ones inside it, or several. */
function CommitBlocks(props: { blocks: CommitBlock[]; onOpenBlock: (id: string) => void }) {
  const inSet = new Set(props.blocks.map((b) => b.id));
  const tops = props.blocks.filter((b) => !b.parent || !inSet.has(b.parent));
  const row = (b: CommitBlock): ReactNode => {
    const kids = props.blocks.filter((k) => k.parent === b.id);
    return (
      <li key={b.id}>
        <button className="link" onClick={() => props.onOpenBlock(b.id)}>
          {b.name || b.id}
        </button>
        {kids.length > 0 && <ul className="commit-blocks">{kids.map(row)}</ul>}
      </li>
    );
  };
  if (props.blocks.length === 0) return <div className="hint">還沒有對到積木</div>;
  return <ul className="commit-blocks">{tops.map(row)}</ul>;
}

function Steps(props: { client: CoreClient; commit: TigCommit; onOpenFile: (path: string) => void }) {
  const { commit } = props;
  const edits = (commit.steps ?? []).filter((s) => s.kind === "edit");
  const others = (commit.steps ?? []).filter((s) => s.kind !== "edit");
  return (
    <>
      {edits.flatMap((s, i) =>
        (s.changes ?? []).map((c) => <ChangedFile key={`${i}-${c.path}`} client={props.client} path={c.path} op={c.op} before={s.before} after={s.after} onOpenFile={props.onOpenFile} />),
      )}
      {others.length > 0 && (
        <ul className="commit-steps">
          {others.map((s, i) => (
            <li key={i}>
              {s.command ? (
                <>
                  <code>{s.command}</code>
                  {s.exit !== undefined && s.exit !== 0 && <span className="error-text">（結束碼 {s.exit}）</span>}
                </>
              ) : (
                s.note
              )}
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

function CommitBody(props: { client: CoreClient; commit: TigCommit; onOpenBlock: (id: string) => void; onOpenFile: (path: string) => void; onOpen: (ref: string) => void }) {
  const { commit } = props;
  return (
    <>
      <h3>對到的文句</h3>
      {commit.marks?.length ? (
        <ul className="commit-marks">
          {[...new Map(commit.marks.map((m) => [`${m.path}:${m.line}:${m.text}`, m])).values()].map((m, i) => (
            <li key={i}>
              {m.text}
              <span className="hint mono">
                {m.path}:{m.line}
              </span>
            </li>
          ))}
        </ul>
      ) : (
        <div className="hint">{commit.result === "baseline" ? "文檔寫到加入 tig 之前就有的功能時，可以對到這個 hashid" : "還沒有文句對到它：設計還沒跟上這批改動"}</div>
      )}
      <h3>積木</h3>
      <CommitBlocks blocks={commit.blocks ?? []} onOpenBlock={props.onOpenBlock} />
      {commit.children?.length ? (
        <>
          <h3>收起的 commit（{commit.children.length}）</h3>
          {commit.children.map((c) => (
            <Child key={c.id} {...props} commit={c} />
          ))}
        </>
      ) : (
        <>
          <h3>改動</h3>
          <Steps client={props.client} commit={commit} onOpenFile={props.onOpenFile} />
        </>
      )}
    </>
  );
}

function Child(props: { client: CoreClient; commit: TigCommit; onOpenBlock: (id: string) => void; onOpenFile: (path: string) => void; onOpen: (ref: string) => void }) {
  const [open, setOpen] = useState(false);
  const { commit } = props;
  return (
    <div className="commit-child">
      <button className="commit-file-toggle" onClick={() => setOpen((v) => !v)}>
        <IconChevron open={open} size={12} />
        <code className="hash-chip">{commit.short}</code>
        <span>{commit.intent}</span>
      </button>
      {open && <CommitBody {...props} />}
    </div>
  );
}

/** A row of the list of commits. */
function CommitRow(props: { commit: TigCommit; onOpen: (ref: string) => void }) {
  const { commit } = props;
  return (
    <button className="commit-row" onClick={() => props.onOpen(commit.short)}>
      <code className="hash-chip">{commit.short}</code>
      <span className="commit-row-intent">{commit.intent}</span>
      {commit.result !== "done" && <span className="tag">{RESULT[commit.result] ?? commit.result}</span>}
      {!commit.marks?.length && commit.result === "done" && <span className="tag">沒有對到文句</span>}
      <span className="hint">{commit.at}</span>
    </button>
  );
}

/** The commit tab: one commit, or (no ref) all of them. */
export default function CommitPage(props: {
  client: CoreClient;
  commit: string;
  version: number;
  onOpen: (ref: string) => void;
  onOpenBlock: (id: string) => void;
  onOpenFile: (path: string) => void;
}) {
  const { client, commit: ref, version } = props;
  const [one, setOne] = useState<TigCommit | null>(null);
  const [all, setAll] = useState<TigCommit[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let alive = true;
    setError(null);
    const fail = (e: unknown) => alive && setError(String(e));
    if (ref) client.tigCommit(ref).then((c) => alive && setOne(c)).catch(fail);
    else client.tigCommits().then((c) => alive && setAll(c)).catch(fail);
    return () => {
      alive = false;
    };
  }, [client, ref, version]);
  if (error) return <div className="editor-message error-text">{error}</div>;
  if (!ref) {
    if (!all) return <div className="editor-message">載入 tig 紀錄…</div>;
    return (
      <div className="editor-page commit-page">
        <h2>tig 紀錄</h2>
        {all.length === 0 && <div className="hint">還沒有 commit。專案加入 tig 之後，每次施工結束都會寫。</div>}
        <div className="commit-list">
          {all.map((c) => (
            <CommitRow key={c.id} commit={c} onOpen={props.onOpen} />
          ))}
        </div>
      </div>
    );
  }
  if (!one) return <div className="editor-message">載入 commit…</div>;
  return (
    <div className="editor-page commit-page">
      <h2>
        <code className="hash-chip">{one.short}</code> {one.intent}
      </h2>
      <div className="hint">
        {RESULT[one.result] ?? one.result} · {ACTOR[one.actor ?? ""] ?? one.actor ?? ""} · {one.at} · <span className="mono">{one.id}</span>
      </div>
      <CommitBody client={client} commit={one} onOpen={props.onOpen} onOpenBlock={props.onOpenBlock} onOpenFile={props.onOpenFile} />
    </div>
  );
}

/** A block's line of commits, in its tab. */
export function BlockCommits(props: { client: CoreClient; blockId: string; revision?: number; onOpen: (ref: string) => void }) {
  const { client, blockId, revision } = props;
  const [commits, setCommits] = useState<TigCommit[] | null>(null);
  const [open, setOpen] = useState(true);
  useEffect(() => {
    let alive = true;
    client
      .tigBlockCommits(blockId)
      .then((c) => alive && setCommits(c))
      .catch(() => alive && setCommits([]));
    return () => {
      alive = false;
    };
  }, [client, blockId, revision]);
  if (!commits?.length) return null;
  return (
    <section className="be-section">
      <button className="be-section-head" onClick={() => setOpen((v) => !v)}>
        <IconChevron open={open} size={14} /> tig commit（{commits.length}）
      </button>
      {open && (
        <div className="be-section-body commit-list">
          {commits.map((c) => (
            <div key={c.id}>
              <CommitRow commit={c} onOpen={props.onOpen} />
              {[...new Set((c.marks ?? []).map((m) => m.text))].map((t) => (
                <div key={t} className="commit-row-sentence">
                  {t}
                </div>
              ))}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

/** What a construction wrote, where it is confirmed. */
export function ConstructionCommits(props: { commits?: CommitRef[]; docs?: string[]; error?: string }) {
  if (!props.commits?.length && !props.error) return null;
  return (
    <div className="construction-commits">
      {(props.commits ?? []).map((c) => (
        <div key={c.id} className="commit-row-static">
          <HashChip id={c.short} />
          <span>{c.intent}</span>
          {!c.bound && <span className="tag">沒有對到文句</span>}
        </div>
      ))}
      {!!props.docs?.length && (
        <div className="hint">
          已寫進文檔：<span className="mono">{props.docs.join("、")}</span>
        </div>
      )}
      {props.error && <div className="error-text">文句沒有全部綁好：{props.error}</div>}
    </div>
  );
}

/** What tig says about the design and the code, in words for people. */
export function tigProblems(report: TigReport | null): { key: string; severity: "error" | "warning"; message: string; path?: string; line?: number }[] {
  if (!report) return [];
  const text = (f: TigFinding) => {
    switch (f.code) {
      case "broken-mark":
        return "這句話指向的 hashid 找不到 commit";
      case "intent-changed":
        return `這句話改過了，但之後沒有新的改動跟上：${f.title ?? ""}`;
      case "code-away":
        return f.message.includes("is gone") ? "這句話對應的 commit 做出的檔案不見了" : "這句話對應的 commit 做出的檔案，之後在 commit 之外又被改了";
    }
    return null;
  };
  const out: ReturnType<typeof tigProblems> = [];
  for (const [list, severity] of [
    [report.broken ?? [], "error"],
    [report.stale ?? [], "warning"],
  ] as const) {
    list.forEach((f, i) => {
      const message = text(f);
      if (message) out.push({ key: `${severity}${i}`, severity, message, path: f.path, line: f.line });
    });
  }
  if (report.unbound?.length) out.push({ key: "unbound", severity: "warning", message: `有 ${report.unbound.length} 個 commit 還沒有文句對到它們：${report.unbound.join(" ")}` });
  return out;
}
