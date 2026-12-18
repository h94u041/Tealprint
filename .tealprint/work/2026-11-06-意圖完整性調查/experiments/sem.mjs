// 用已發布的 tigwx v0.1.0 跑語義測試。只動暫存資料夾，不碰任何 repo，不呼叫模型。
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const TIG = process.env.TIGWX || "tigwx";
const root = fs.mkdtempSync(path.join(os.tmpdir(), "tig-sem-"));
const A = `${root}/a`;
fs.mkdirSync(A, { recursive: true });

const env = { ...process.env, TIG_ACTOR: "sem-test", HOME: `${root}/home`, USERPROFILE: `${root}/home` };
function run(dir, ...args) {
  const r = spawnSync(TIG, args, { cwd: dir, env, encoding: "utf8" });
  return { code: r.status, out: (r.stdout || "") + (r.stderr || "") };
}
function json(dir, ...args) {
  const [cmd, ...rest] = args;
  const r = run(dir, cmd, "-json", ...rest);
  try { return JSON.parse(r.out); } catch { throw new Error(`${args.join(" ")} 不是 JSON（exit ${r.code}）：${r.out}`); }
}
function must(dir, ...args) {
  const r = run(dir, ...args);
  if (r.code !== 0) throw new Error(`${args.join(" ")} exit ${r.code}：${r.out}`);
  return r.out;
}
const log = (...x) => console.log(...x);
const write = (dir, f, text) => { const p = path.join(dir, f); fs.mkdirSync(path.dirname(p), { recursive: true }); fs.writeFileSync(p, text); };
const brief = (set) => ({
  sentences: (set.sentences || []).map((s) => `${s.text} ← ${s.why}`),
  commits: (set.commits || []).map((c) => `${c.short} ← ${c.why}`),
  fileWhy: set.fileWhy,
  missing: set.missing,
});

const ACCOUNT = "使用者可以刪除自己的帳號。";
const ORDER = "管理者可以刪除訂單。";
const PURGE = "系統每天清除過期的工作階段。";
write(A, "README.md", `# Shop\n\n## 帳號\n\n${ACCOUNT}\n\n## 訂單\n\n${ORDER}\n\n## 維護\n\n${PURGE}\n`);
for (const f of ["account", "order", "purge", "db", "audit"]) write(A, `src/${f}.js`, `// ${f}\n`);

must(A, "init");
log("== 準備：三個並行意圖，共用 src/db.js");
must(A, "describe", "-f", "src/account.js", "-f", "src/db.js", ACCOUNT);
must(A, "describe", "-f", "src/order.js", "-f", "src/db.js", ORDER);
must(A, "describe", "-f", "src/purge.js", "-f", "src/db.js", PURGE);

log("\n== E1 從「帳號刪除」這句出發");
log(JSON.stringify(brief(json(A, "set", "-s", ACCOUNT)), null, 1));

log("\n== E2 從共用檔案 src/db.js 出發");
log(JSON.stringify(brief(json(A, "set", "-f", "src/db.js")), null, 1));

log("\n== E3 用字找（「刪除」）");
log(run(A, "search", "刪除").out.split("\n").slice(0, 8).join("\n"));

log("\n== E4 一個 commit 同時做兩個意圖：另一個意圖會被帶進來嗎");
const d = json(A, "describe", "-f", "src/audit.js", ACCOUNT);
log("describe 回答的欄位：", Object.keys(d).join(","));
const accountSet = json(A, "set", "-s", ACCOUNT);
const auditCommit = accountSet.commits.find((c) => (c.files || []).includes("src/audit.js"));
log("帳號那句的 commits：", accountSet.commits.map((c) => `${c.short}[${(c.files || []).join(",")}]`).join(" "));
const marked = run(A, "mark", "-id", auditCommit.short, ORDER);
log("把同一個 commit 也標給訂單刪除：exit", marked.code);
log(JSON.stringify(brief(json(A, "set", "-s", ACCOUNT)), null, 1));

log("\n== E5 版本固定：set -i i…#1 會回第 1 版嗎");
const before = json(A, "set", "-s", ACCOUNT).sentences.find((s) => s.text === ACCOUNT);
const intent = before.intents[0];
log("意圖", intent.short, "版本", intent.revision, "狀態", intent.state, "連結", (intent.links || []).map((l) => `${l.commit}@${l.revision}/${l.state}`).join(" "));
const REVISED = "使用者可以刪除自己的帳號，刪除後 30 天內可以復原。";
write(A, "README.md", fs.readFileSync(`${A}/README.md`, "utf8").replace(ACCOUNT, REVISED));
log("sync：", must(A, "sync").trim().split("\n")[0]);
const v1 = run(A, "show", `${intent.short}#1`).out.split("\n").slice(0, 6).join(" | ");
log("show #1：", v1);
const pinned = json(A, "set", "-i", `${intent.short}#1`);
log("set -i #1 回的文句：", (pinned.sentences || []).map((s) => s.text));
log("set -i #1 回的意圖版本：", (pinned.sentences || []).flatMap((s) => (s.intents || []).map((i) => `${i.short} rev${i.revision} ${i.state} review=${i.review}`)));
log("set 舊字：", JSON.stringify(json(A, "set", "-s", ACCOUNT).missing));
log("JSON 內有 pin 或 hash 嗎：", Object.keys(pinned).join(","));

log("\n== E6 結果可以重現嗎：同樣的查詢做兩次，中間多一筆無關標記");
const q = () => JSON.stringify(json(A, "set", "-f", "src/db.js"));
const q1 = q(); const q2 = q();
log("連續兩次一樣：", q1 === q2);
write(A, "src/other.js", "// other\n");
must(A, "describe", "-f", "src/other.js", "-f", "src/db.js", PURGE);
log("多一筆碰 db.js 的 commit 後一樣：", q() === q1, "（集合本身沒有版本可以固定）");

log("\n== E7 未來版本寫的紀錄：v0.1.0 讀得過嗎");
const ledger = `${A}/.tig/ledger`;
function put(text) {
  const id = createHash("sha256").update(text).digest("hex");
  fs.writeFileSync(`${ledger}/${id}`, text);
  return id;
}
// 從帳本原始紀錄找意圖的第一筆事件與最新一筆事件（測試自己找，不靠 JSON 欄位）。
function chainOf(text) {
  const recs = fs.readdirSync(ledger).map((f) => ({ id: f, raw: fs.readFileSync(`${ledger}/${f}`, "utf8") }))
    .filter((r) => r.raw.startsWith("tig-intent-event 1\n"));
  const field = (raw, k) => (raw.split("\n").find((l) => l.startsWith(k + " ")) || "").slice(k.length + 1);
  const first = recs.find((r) => !field(r.raw, "intent") && field(r.raw, "text").includes(text));
  const all = recs.filter((r) => field(r.raw, "intent") === first.id);
  const parents = new Set(all.map((r) => field(r.raw, "parent")));
  const tip = [first, ...all].find((r) => !parents.has(r.id));
  return { first: first.id, tip: tip.id, rev: field(tip.raw, "revision") || "1", sample: first.raw };
}
const at = new Date().toISOString();
const check0 = run(A, "check");
log("基準：check exit", check0.code, "／第一行：", check0.out.split("\n")[0]);
log("基準紀錄樣子：\n" + chainOf(ORDER).sample.split("\n").map((l) => "  " + l.slice(0, 90)).join("\n"));
put(`tig-relation 1\nfrom ${"a".repeat(64)}\nto ${"b".repeat(64)}\nkind parallel\nat ${at}\n`);
const r7a = run(A, "check"); const s7a = run(A, "status");
log("多一種新表頭 tig-relation：check exit", r7a.code, "和基準相同：", r7a.out === check0.out, "；status exit", s7a.code);
const orderShort = json(A, "set", "-s", ORDER).sentences.find((s) => s.text === ORDER).intents[0].short;
log("測試對象：", orderShort, ORDER);
const showBefore = JSON.stringify(json(A, "show", orderShort));
const c = chainOf(ORDER);
put(`tig-intent-event 1\nintent ${c.first}\nparent ${c.tip}\nkind related\nrevision ${c.rev}\nx-boundary severity=high\nby human\nat ${at}\n`);
const r7b = run(A, "show", orderShort);
log("新事件種類 related 加未知欄位 x-boundary：show exit", r7b.code, "；狀態文字：", r7b.out.split("\n")[0]);
const showAfter = json(A, "show", orderShort);
log("show 的 JSON 變了嗎：", JSON.stringify(showAfter) !== showBefore, "；看得到 x-boundary：", JSON.stringify(showAfter).includes("x-boundary"), "；看得到 related：", JSON.stringify(showAfter).includes("related"));
const r7c = run(A, "check");
log("check exit", r7c.code, "和基準相同：", r7c.out === check0.out);
must(A, "confirm", "-m", "新事件之後還能接著確認", orderShort);
log("接在新事件之後確認：", json(A, "show", orderShort).intent?.state);

log("\n== E8 兩台機器：一邊確認、一邊拒絕同一個意圖");
const purgeIntent = json(A, "set", "-s", PURGE).sentences.find((s) => s.text === PURGE).intents[0];
const B = `${root}/b`; const C = `${root}/c`;
fs.cpSync(A, B, { recursive: true }); fs.cpSync(A, C, { recursive: true });
log("意圖", purgeIntent.short, "本來", purgeIntent.state);
must(B, "confirm", "-m", "這是對的", purgeIntent.short);
must(C, "reject", "-m", "這不是我們要的", purgeIntent.short);
const added = [];
for (const dir of [B, C]) for (const f of fs.readdirSync(`${dir}/.tig/ledger`)) {
  if (!fs.existsSync(`${A}/.tig/ledger/${f}`)) { fs.copyFileSync(`${dir}/.tig/ledger/${f}`, `${A}/.tig/ledger/${f}`); added.push(f.slice(0, 8)); }
}
log("併進 A 的紀錄：", added.length);
const merged = json(A, "show", purgeIntent.short);
const mi = merged.intent;
log("併完的狀態：", mi.state, "最後決定：", mi.by, "／有衝突標示的欄位：", Object.keys(mi).filter((k) => /conflict|fork|diverge/i.test(k)));
log(run(A, "show", purgeIntent.short).out.split(/\r?\n/).slice(0, 7).map((l) => "  " + l).join(" | "));
const r8 = run(A, "check");
log("check exit", r8.code, r8.out.split("\n").filter((l) => /conflict|衝突|taken apart/i.test(l)).length ? "提到衝突" : "沒有提到衝突");

log("\n== E9 能不能說「這兩個意圖是並行的、不要帶進來」");
const help = run(A, "--help").out;
log("指令裡有 relate、exclude、boundary：", /\b(relate|exclude|boundary|related)\b/.test(help));
log("set 的旗標裡有排除：", /exclude|without/.test(run(A, "help", "set").out));
log("\n實驗資料夾：", root);

log("\n== E10 衍生：第一筆事件是未知種類，或 proposed 加 from");
const pc = chainOf(PURGE);
const spanLine = pc.sample.split("\n").find((l) => l.startsWith("span "));
const t10 = new Date().toISOString();
const first10 = (kind, text) => put(`tig-intent-event 1\nkind ${kind}\nrevision 1\ntext ${text}\n${spanLine}\nfrom ${pc.first}\nby human\nat ${t10}\n`);
first10("derived", "未知種類的第一筆");
first10("proposed", "已知種類加來源");
const list10 = json(A, "set", "-s", PURGE).sentences.find((s) => s.text === PURGE).intents.map((i) => `${i.short} state=「${i.state}」 text=${i.text}`);
log(list10.join("\n"));
for (const line of list10) {
  const short = line.split(" ")[0];
  if (/未知|已知/.test(line)) log(short, "show 的 from：", JSON.stringify(json(A, "show", short).intent?.from));
}

log("\n== E4b 回頭看 E4：拒絕連結能把訂單刪除排除嗎");
const rej = run(A, "link", "-reject", "-m", "這個 commit 其實不是為了它", orderShort, auditCommit.short);
log("link -reject exit", rej.code);
const after4b = json(A, "set", "-s", REVISED);
log("帳號那句的集合還有訂單刪除嗎：", (after4b.sentences || []).some((s) => s.text === ORDER));
log("代價：這句話的意思是「這個 commit 不屬於訂單刪除」。commit 真的兩個都做時，這是假話。");
