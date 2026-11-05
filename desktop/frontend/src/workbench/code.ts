// Reading code in TealPrint (spec 28): the file tree, the functions and
// blocks you can mark as where a request starts, and light colouring
// (keywords, strings, comments, numbers). Pure, so the rules are easy to test.
import type { FileEntry } from "../api/client";

// ---- The file tree ----

export interface TreeDir {
  name: string;
  path: string;
  dirs: TreeDir[];
  files: FileEntry[];
}

/** Folders first, then files, each by name. */
export function fileTree(entries: FileEntry[]): TreeDir {
  const root: TreeDir = { name: "", path: "", dirs: [], files: [] };
  for (const e of entries) {
    const parts = e.path.split("/");
    let d = root;
    for (const name of parts.slice(0, -1)) {
      let next = d.dirs.find((x) => x.name === name);
      if (!next) {
        next = { name, path: d.path ? `${d.path}/${name}` : name, dirs: [], files: [] };
        d.dirs.push(next);
      }
      d = next;
    }
    d.files.push(e);
  }
  const sort = (d: TreeDir) => {
    d.dirs.sort((a, b) => a.name.localeCompare(b.name));
    d.files.sort((a, b) => a.path.localeCompare(b.path));
    d.dirs.forEach(sort);
  };
  sort(root);
  return root;
}

export const baseName = (path: string) => path.slice(path.lastIndexOf("/") + 1);

// ---- Languages ----

export type Lang = "c" | "py" | "md" | "sh" | "text";

const C_LIKE = /\.(go|ts|tsx|js|jsx|mjs|cjs|java|kt|c|h|cc|cpp|hpp|cs|rs|swift|css|scss|less|json|php|dart|scala|glsl|vert|frag)$/i;

export function langOf(path: string): Lang {
  if (C_LIKE.test(path)) return "c";
  if (/\.(py|pyw)$/i.test(path)) return "py";
  if (/\.(md|markdown)$/i.test(path)) return "md";
  if (/\.(sh|bash|ps1|bat|cmd|ya?ml|toml|ini|env)$/i.test(path) || /(^|\/)(Dockerfile|Makefile)$/.test(path)) return "sh";
  return "text";
}

// ---- Functions and blocks ----

export interface Region {
  /** Lines, 1-based and inclusive. */
  start: number;
  end: number;
  /** The line that opens it, as the code says it. */
  label: string;
}

const labelOf = (line: string) => {
  const s = line.trim().replace(/\s*\{\s*$/, "").replace(/:\s*$/, "");
  return s.length > 80 ? s.slice(0, 79) + "…" : s;
};

/** The functions and blocks of a file: brace blocks (with the statement that
 * opens them, also over several lines), Python's indented blocks, and
 * Markdown's sections. Only blocks of two lines or more. */
export function regions(lines: string[], lang: Lang): Region[] {
  const out = lang === "c" ? braceRegions(lines) : lang === "py" ? indentRegions(lines) : lang === "md" ? sections(lines) : [];
  return out.filter((r) => r.end > r.start).sort((a, b) => a.start - b.start || b.end - a.end);
}

function braceRegions(lines: string[]): Region[] {
  const out: Region[] = [];
  const open: number[] = []; // the statement line of each open brace
  let quote = "";
  let block = false; // inside /* */
  let parens = 0;
  let stmt = -1; // the line the current statement began on
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    for (let j = 0; j < line.length; j++) {
      const c = line[j];
      if (block) {
        if (c === "*" && line[j + 1] === "/") (block = false), j++;
        continue;
      }
      if (quote) {
        if (c === "\\") j++;
        else if (c === quote) quote = "";
        continue;
      }
      if (c === "/" && line[j + 1] === "/") break;
      if (c === "/" && line[j + 1] === "*") {
        block = true;
        j++;
        continue;
      }
      if (c === '"' || c === "'" || c === "`") {
        if (stmt < 0) stmt = i;
        quote = c;
        continue;
      }
      if (c === " " || c === "\t") continue;
      if (stmt < 0) stmt = i;
      if (c === "(" || c === "[") parens++;
      else if (c === ")" || c === "]") parens = Math.max(0, parens - 1);
      else if (c === "{") {
        let from = stmt < 0 ? i : stmt;
        // Allman braces: a line with only the brace belongs to the line above.
        if (from === i && line.trimStart().startsWith("{")) {
          let k = i - 1;
          while (k >= 0 && lines[k].trim() === "") k--;
          if (k >= 0 && !/[;{}]\s*$/.test(lines[k])) from = k;
        }
        open.push(from);
        stmt = -1;
        parens = 0;
      } else if (c === "}") {
        const from = open.pop();
        if (from !== undefined) out.push({ start: from + 1, end: i + 1, label: labelOf(lines[from]) });
        stmt = -1;
      } else if (c === ";" && parens === 0) stmt = -1;
    }
    // A string other than a template literal ends with its line.
    if (quote && quote !== "`") quote = "";
    // So does a statement (Go, JavaScript), unless the line goes on.
    if (!quote && !block && parens === 0 && !CONTINUES.test(line.replace(/\/\/.*$/, ""))) stmt = -1;
  }
  return out;
}

const CONTINUES = /[,=+\-*/&|.:?<>!]\s*$/;

const PY_BLOCK = /^\s*(async\s+def|def|class|if|elif|else|for|while|with|try|except|finally|match|case)\b.*:\s*(#.*)?$/;

function indentRegions(lines: string[]): Region[] {
  const out: Region[] = [];
  const indent = (s: string) => s.length - s.trimStart().length;
  for (let i = 0; i < lines.length; i++) {
    if (!PY_BLOCK.test(lines[i])) continue;
    const own = indent(lines[i]);
    let end = i;
    for (let k = i + 1; k < lines.length; k++) {
      if (lines[k].trim() === "") continue;
      if (indent(lines[k]) <= own) break;
      end = k;
    }
    out.push({ start: i + 1, end: end + 1, label: labelOf(lines[i]) });
  }
  return out;
}

function sections(lines: string[]): Region[] {
  const heads: { at: number; level: number }[] = [];
  let fence = false;
  lines.forEach((l, i) => {
    if (/^\s*```/.test(l)) fence = !fence;
    const m = !fence && /^(#{1,6})\s/.exec(l);
    if (m) heads.push({ at: i, level: m[1].length });
  });
  return heads.map((h, k) => {
    const next = heads.slice(k + 1).find((x) => x.level <= h.level);
    let end = (next ? next.at : lines.length) - 1;
    while (end > h.at && lines[end].trim() === "") end--;
    return { start: h.at + 1, end: end + 1, label: labelOf(lines[h.at].replace(/^#+\s*/, "")) };
  });
}

/** The smallest region holding a line. */
export function innermost(rs: Region[], line: number): Region | null {
  let best: Region | null = null;
  for (const r of rs) if (r.start <= line && line <= r.end && (!best || r.end - r.start < best.end - best.start)) best = r;
  return best;
}

// ---- Colouring ----

export type TokenKind = "" | "kw" | "str" | "com" | "num";
export interface Token {
  k: TokenKind;
  s: string;
}

const KEYWORDS: Record<Lang, Set<string>> = {
  c: new Set(
    "abstract as async await break case catch class const continue default defer delete do else enum export extends false final finally for from func function go goto if implements import in instanceof interface let map match mod mut new nil null package private protected pub public range return select self static struct super switch this throw throws true try type typeof undefined use var void while yield".split(" "),
  ),
  py: new Set("and as assert async await break class continue def del elif else except False finally for from global if import in is lambda None nonlocal not or pass raise return self True try while with yield".split(" ")),
  sh: new Set("if then else elif fi for in do done while case esac function return export echo set true false".split(" ")),
  md: new Set(),
  text: new Set(),
};

/** Lines as tokens; block comments and template strings carry over lines. */
export function tokenize(lines: string[], lang: Lang): Token[][] {
  if (lang === "text" || lang === "md") return lines.map((s) => [{ k: "", s }]);
  const kws = KEYWORDS[lang];
  const lineComment = lang === "c" ? "//" : "#";
  let carry: "" | "com" | "`" | '"""' | "'''" = "";
  return lines.map((line) => {
    const toks: Token[] = [];
    const push = (k: TokenKind, s: string) => {
      if (!s) return;
      const last = toks[toks.length - 1];
      if (last && last.k === k) last.s += s;
      else toks.push({ k, s });
    };
    let i = 0;
    if (carry) {
      const close = carry === "com" ? "*/" : carry;
      const at = line.indexOf(close);
      if (at < 0) return [{ k: carry === "com" ? "com" : "str", s: line }];
      push(carry === "com" ? "com" : "str", line.slice(0, at + close.length));
      i = at + close.length;
      carry = "";
    }
    while (i < line.length) {
      const rest = line.slice(i);
      if (rest.startsWith(lineComment)) {
        push("com", rest);
        break;
      }
      if (lang === "c" && rest.startsWith("/*")) {
        const at = line.indexOf("*/", i + 2);
        if (at < 0) {
          push("com", rest);
          carry = "com";
          break;
        }
        push("com", line.slice(i, at + 2));
        i = at + 2;
        continue;
      }
      if (lang === "py" && (rest.startsWith('"""') || rest.startsWith("'''"))) {
        const q = rest.slice(0, 3) as '"""' | "'''";
        const at = line.indexOf(q, i + 3);
        if (at < 0) {
          push("str", rest);
          carry = q;
          break;
        }
        push("str", line.slice(i, at + 3));
        i = at + 3;
        continue;
      }
      const c = line[i];
      if (c === '"' || c === "'" || c === "`") {
        let j = i + 1;
        while (j < line.length && line[j] !== c) j += line[j] === "\\" ? 2 : 1;
        if (j >= line.length && c === "`" && lang === "c") {
          push("str", rest);
          carry = "`";
          break;
        }
        push("str", line.slice(i, j + 1));
        i = j + 1;
        continue;
      }
      const word = /^[A-Za-z_$][\w$]*/.exec(rest);
      if (word) {
        push(kws.has(word[0]) ? "kw" : "", word[0]);
        i += word[0].length;
        continue;
      }
      const num = /^(0x[\da-f]+|\d[\d_]*(\.\d+)?(e[+-]?\d+)?)/i.exec(rest);
      if (num) {
        push("num", num[0]);
        i += num[0].length;
        continue;
      }
      push("", c);
      i++;
    }
    return toks;
  });
}
