import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import type { CoreClient, DocView, Flow, ProjectSetup, TigStatus } from "../api/client";
import { IconCheck, IconFlag } from "./Icons";
import { QuestionSteps, WaitingAI } from "./Questions";
import { Shut } from "./Shut";
import { MENU_ANCHOR } from "./ActionMenu";
import { flyInto } from "./fly";
import { composing } from "./ime";
import { errorWords } from "./errors";
import ErrorLine from "./ErrorLine";

// The steps before construction (spec 3.5), on the main screen: what is done,
// and the next thing to press, lit up with one line saying why (spec 24).

/** Text kept to one line; when it does not fit, a click shows all of it, starting with the mark to fold it back (spec 27). */
export function OneLine({ text, className }: { text: ReactNode; className?: string }) {
  const ref = useRef<HTMLSpanElement>(null);
  const [open, setOpen] = useState(false);
  const [long, setLong] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const check = () => setLong(el.scrollWidth > el.clientWidth + 1);
    check();
    const ro = new ResizeObserver(check);
    ro.observe(el);
    return () => ro.disconnect();
  }, [text]);
  return (
    <span
      ref={ref}
      className={`one-line ${open ? "open" : ""} ${long || open ? "more" : ""} ${className ?? ""}`}
      onClick={() => (long || open) && setOpen((v) => !v)}
      title={long && !open ? "點一下看全部" : undefined}
    >
      {open && <Shut onClick={() => setOpen(false)} />}
      {text}
    </span>
  );
}

function loadIntent(): string {
  try {
    return localStorage.getItem("tealprint.intent") ?? "";
  } catch {
    return "";
  }
}

function saveIntent(text: string) {
  try {
    if (text) localStorage.setItem("tealprint.intent", text);
    else localStorage.removeItem("tealprint.intent");
  } catch {}
}

type State = "done" | "todo" | "optional";

interface Step {
  key: string;
  name: string;
  state: State;
  line: ReactNode;
  /** What the lit-up hint says when this is the next step. */
  next?: string;
  actions?: ReactNode;
  below?: ReactNode;
}

export default function StartGuide(props: {
  client: CoreClient;
  version: number;
  onOpenDoc: (id: string) => void;
  onAnalyze: () => void;
  /** Sends what you want built; throws when it did not go through. */
  onRequest: (text: string) => Promise<void>;
  /** After sending, once the page has flown into the 施工 menu: close it. */
  onSent: () => void;
  onProjectSettings: () => void;
}) {
  const { client } = props;
  const page = useRef<HTMLDivElement>(null);
  // What you want built, kept while you write it (a draft survives closing).
  const [intent, setIntent] = useState(() => loadIntent());
  const [sending, setSending] = useState(false);
  // Before the questions: what you want made, in your own words (optional).
  const [brief, setBrief] = useState("");
  const [setup, setSetup] = useState<ProjectSetup | null>(null);
  const [tig, setTig] = useState<TigStatus | null>(null);
  const [editRoot, setEditRoot] = useState<string | null>(null);
  const [doc, setDoc] = useState<DocView | null>(null);
  const [questions, setQuestions] = useState<Flow["questions"]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // The wait for the AI (spec 25): when it began, the document asked for
  // before the list has it, and answers sent before the writing shows.
  const [waitAfter, setWaitAfter] = useState(0);
  const [asked, setAsked] = useState("");
  const [sent, setSent] = useState(false);
  useEffect(() => {
    if (doc && doc.status !== "asking") setSent(false);
  }, [doc?.status]);

  useEffect(() => {
    let alive = true;
    Promise.all([client.setup(), client.docs(), client.flow()])
      .then(([s, d, f]) => {
        if (!alive) return;
        const project = d.documents.find((x) => x.kind === "project") ?? null;
        setSetup(s);
        setDoc(project);
        setQuestions(project ? f.questions.filter((q) => q.attrs.document === project.id && q.attrs.kind === "doc" && q.attrs.status === "open") : []);
      })
      .catch((e) => alive && setError(errorWords(e)));
    return () => {
      alive = false;
    };
  }, [client, props.version]);

  useEffect(() => {
    let alive = true;
    client.tigStatus().then((t) => alive && setTig(t)).catch(() => {});
    return () => {
      alive = false;
    };
  }, [client, props.version]);

  const act = async (fn: () => Promise<ProjectSetup | void>) => {
    setBusy(true);
    setError(null);
    try {
      const next = await fn();
      if (next) setSetup(next);
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setBusy(false);
    }
  };

  if (!setup) return <div className="editor-message">{error ?? "檢查專案資料夾…"}</div>;
  const { project, readiness: r, tests } = setup;
  const analyzed = (tig?.commits ?? 0) - (tig?.unconfirmed ?? 0) > (tig?.baseline ? 1 : 0);
  // An empty folder has nothing to draw yet: the first proposal draws its blocks.
  const docID = doc?.id ?? asked;
  const writing = doc?.status === "writing" || sent;
  // Asked for, before the list shows it: no document yet, or only the title TealPrint wrote.
  const asking = !writing && ((!!asked && (!doc || doc.status === "new")) || (doc?.status === "asking" && questions.length === 0));
  const answering = !writing && doc?.status === "asking" && questions.length > 0;
  const docDone = !!doc && doc.version > 0 && !writing && !asking && !answering;
  const askDoc = () =>
    act(async () => {
      setWaitAfter(Date.now());
      const id = (await client.askProjectDoc()).document;
      setAsked(id);
      // What you wrote first goes along with the questions and the writing.
      const said = brief.trim();
      if (said) {
        await client.supplementDoc(id, said);
        setBrief("");
      }
    });
  // Not asked yet: no document, only the title TealPrint wrote (new), or asking failed.
  const notStarted = !asking && ((!doc && !asked) || doc?.status === "failed" || doc?.status === "new");
  const failed = doc?.status === "failed" && !asking;

  const docLine = failed
    ? "沒有寫成：原因和修法在下面，處理好再按「開始問答」"
    : writing
        ? "TealPrint 正在依你的回答寫工作文檔…"
        : asking
          ? "TealPrint 正在讀專案、準備問題…"
          : answering
            ? `請一題一題回答 ${questions.length} 個問題，最後一起送出`
            : docDone
              ? `已寫好（第 ${doc!.version} 版）`
              : "還沒有。TealPrint 先問你幾個問題，再寫出這個專案的工作文檔";

  const steps: Step[] = [
    {
      key: "tig",
      name: "tig",
      state: "done",
      line: !tig ? "檢查中…" : <>文檔和程式碼綁在一起：主文檔 <code>{tig.root}</code>，{tig.commits} 個 commit{tig.baseline ? <>（基準 <code>{tig.baseline}</code>）</> : null}</>,
      actions: tig && editRoot === null && <button onClick={() => setEditRoot(tig.root)}>改主文檔路徑</button>,
      below: editRoot !== null && (
        <div className="start-root">
          <input className="vsc-input small" value={editRoot} onChange={(e) => setEditRoot(e.target.value)} />
          <button
            disabled={busy || !editRoot.trim()}
            onClick={() =>
              act(async () => {
                setTig(await client.tigSetRoot(editRoot));
                setEditRoot(null);
              })
            }
          >
            儲存
          </button>
          <button onClick={() => setEditRoot(null)}>取消</button>
        </div>
      ),
    },
    {
      key: "doc",
      name: "工作文檔",
      state: docDone ? "done" : "todo",
      line: docLine,
      next: notStarted
        ? "按「開始問答」：TealPrint 先問你幾個關於這個專案的問題"
          : answering
            ? "一題一題回答：選一個選項或自己輸入，最後一頁一起送出"
            : undefined,
      actions: (
        <>
          {notStarted && (
            <button className="primary" disabled={busy} onClick={askDoc}>
              開始問答
            </button>
          )}
          {docDone && (
            <>
              <button onClick={() => props.onOpenDoc(doc!.id)}>開啟</button>
              <button disabled={busy} onClick={askDoc} title="TealPrint 再問一次並更新文檔">
                重新釐清
              </button>
            </>
          )}
        </>
      ),
      below: notStarted ? (
        <>
          {failed && <ErrorLine text={errorWords(doc!.error ?? "")} />}
          <div className="start-intent">
            <textarea
              value={brief}
              rows={3}
              placeholder="先說說你想做什麼（可以不填，也可以換行寫長一點）：要做出什麼、給誰用、做到什麼程度算完成…"
              onChange={(e) => setBrief(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !composing(e) && !busy) {
                  e.preventDefault();
                  askDoc();
                }
              }}
            />
            <span className="start-intent-keys">Enter 換行 · Ctrl+Enter 開始問答 · 按住 F9 說話輸入</span>
          </div>
        </>
      ) : asking ? (
        <WaitingAI
          key="ask"
          client={client}
          subject={docID}
          kind="ask"
          after={waitAfter}
          onSupplement={(t) => client.supplementDoc(docID, t)}
          supplementHint="寫工作文檔時一起用"
        />
      ) : answering ? (
        <>
          {doc?.summary && <OneLine className="hint" text={`TealPrint 的理解：${doc.summary}`} />}
          <QuestionSteps
            questions={questions}
            autoFocus
            submitHint="送出後 TealPrint 就依你的回答寫工作文檔"
            onSubmit={async (answers) => {
              setWaitAfter(Date.now());
              setSent(true);
              try {
                for (const a of answers) await client.answer(a.id, a.answer);
              } catch (e) {
                setSent(false);
                throw e;
              }
            }}
          />
        </>
      ) : writing ? (
        <WaitingAI
          key="write"
          client={client}
          subject={docID}
          kind="write"
          after={waitAfter}
          onSupplement={(t) => client.supplementDoc(docID, t)}
          supplementHint="寫完後會帶著補充再更新一次"
        />
      ) : null,
    },
    {
      key: "analyze",
      name: "逆向標記（可選）",
      state: analyzed ? "done" : "optional",
      line: analyzed
        ? "文句已經對到程式；積木由對照算出來"
        : !tig?.hasFiles
          ? "資料夾還沒有程式碼：寫下文句、施工之後，積木就會長出來"
          : "舊程式現在是一整塊。按下去先由程式找出文句和程式的對應，不花 token；找不到的要不要讓 AI 讀，會先問你。結果都要你確認才算數",
      actions: !analyzed && !!tig?.hasFiles && <button onClick={props.onAnalyze}>逆向標記</button>,
    },
    {
      key: "git",
      name: "Git（可選）",
      state: r.gitRepo && r.hasCommits ? "done" : "optional",
      line: !r.gitInstalled
        ? "這台電腦沒有安裝 Git；要把施工輸出成 commit 時再安裝（git-scm.com）"
        : r.gitRepo && r.hasCommits
          ? "是 Git repo：確認過的施工可以在「施工」裡輸出成 commit"
          : r.gitRepo
            ? "是 Git repo，但還沒有任何 commit；不會改寫已有的歷史"
            : "不是 Git repo；想把施工輸出成 commit 時再初始化（會自動略過 node_modules、dist 等資料夾）",
      actions: r.gitInstalled && !(r.gitRepo && r.hasCommits) && (
        <button disabled={busy} onClick={() => act(() => client.gitInit())}>
          {r.gitRepo ? "建立第一次 commit" : "初始化 Git"}
        </button>
      ),
    },
    {
      key: "test",
      name: "測試（可選）",
      state: tests.length || project.noTests ? "done" : "optional",
      line: project.noTests ? (
        "不執行測試"
      ) : tests.length ? (
        <>
          <code>{tests.join(" ")}</code>
          {!project.testCommand && "（自動偵測）"}
        </>
      ) : (
        "找不到測試指令：施工後不會自動測試"
      ),
      actions: <button onClick={props.onProjectSettings}>設定</button>,
    },
  ];

  const ready = docDone;
  const send = async () => {
    const text = intent.trim();
    if (!text || sending) return;
    setSending(true);
    setError(null);
    try {
      await props.onRequest(text);
      setIntent("");
      saveIntent("");
      await flyInto(page.current, MENU_ANCHOR);
      props.onSent();
    } catch (e) {
      setError(errorWords(e));
    } finally {
      setSending(false);
    }
  };
  steps.push({
    key: "request",
    name: "送出需求",
    state: "todo",
    line: ready ? "說你想做什麼；TealPrint 先整理成提案，你批准後才施工" : "工作文檔寫好就可以開始",
    next: "寫下你想做什麼，按「送出需求」：TealPrint 會先整理成提案給你批准",
    actions: (
      <button className={ready && intent.trim() ? "primary" : ""} disabled={!ready || !intent.trim() || sending} onClick={send}>
        {sending ? "送出中…" : "送出需求"}
      </button>
    ),
    below: ready && (
      <div className="start-intent">
        <textarea
          value={intent}
          rows={3}
          placeholder="想做什麼、為什麼、做到什麼程度算完成…（可以換行）"
          onChange={(e) => {
            setIntent(e.target.value);
            saveIntent(e.target.value);
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.ctrlKey || e.metaKey) && !composing(e)) {
              e.preventDefault();
              send();
            }
          }}
        />
        <span className="start-intent-keys">Enter 換行 · Ctrl+Enter 送出 · 按住 F9 說話輸入</span>
      </div>
    ),
  });

  // The next step: the first one still to do (optional steps are never next).
  const next = steps.find((s) => s.state === "todo")?.key;
  const required = steps.filter((s) => s.key === "doc");
  const left = required.filter((s) => s.state !== "done").length;

  return (
    <div className="start-guide" ref={page}>
      <h1>
        <IconFlag size={20} /> 開始施工前
      </h1>
      <OneLine
        className="hint lead"
        text={left ? `還差 ${left} 步才能施工。照順序做，發亮的是下一步。` : `${project.name} 準備好了：送出需求就開始。`}
      />
      {error && <ErrorLine text={error} />}
      <ol className="start-steps">
        {steps.map((s) => (
          <li key={s.key} className={`${s.state} ${next === s.key ? "next" : ""}`}>
            <div className="start-row">
              <span className="mark">{s.state === "done" ? <IconCheck size={14} /> : null}</span>
              <b>{s.name}</b>
              <OneLine text={s.line} />
              {s.actions && <span className="actions">{s.actions}</span>}
            </div>
            {next === s.key && s.next && <OneLine className="next-hint" text={`下一步：${s.next}`} />}
            {s.below && <div className="start-below">{s.below}</div>}
          </li>
        ))}
      </ol>
    </div>
  );
}
