// Markdown as blocks, and the one-line rule for messages and documents
// (spec 27): a message shows its first line, a document each section as its
// heading and one line. Pure, so the rules are easy to test; Markdown.tsx
// draws the blocks.

export type MdBlock =
  | { kind: "code"; lang: string; lines: string[]; unclosed?: boolean }
  | { kind: "table"; head: string[]; rows: string[][] }
  | { kind: "list"; ordered: boolean; items: string[] }
  | { kind: "heading"; level: number; text: string }
  | { kind: "quote"; lines: string[] }
  | { kind: "para"; lines: string[] };

const isTableRow = (l: string) => /^\s*\|.*\|\s*$/.test(l);
const cells = (l: string) => l.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
const LIST = /^\s*([-*]|\d+\.)\s+/;

export function parse(text: string): MdBlock[] {
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const out: MdBlock[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const fence = /^\s*```(\S*)/.exec(line);
    if (fence) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !/^\s*```/.test(lines[i])) body.push(lines[i++]);
      const unclosed = i >= lines.length;
      i++;
      out.push({ kind: "code", lang: fence[1], lines: body, ...(unclosed ? { unclosed } : {}) });
      continue;
    }
    // A table: a header, a --- row, then rows.
    if (isTableRow(line) && i + 1 < lines.length && /^\s*\|?\s*:?-{3,}/.test(lines[i + 1])) {
      const head = cells(line);
      const rows: string[][] = [];
      i += 2;
      while (i < lines.length && isTableRow(lines[i])) rows.push(cells(lines[i++]));
      out.push({ kind: "table", head, rows });
      continue;
    }
    if (LIST.test(line)) {
      const ordered = /^\s*\d+\./.test(line);
      const items: string[] = [];
      while (i < lines.length && LIST.test(lines[i])) items.push(lines[i++].replace(LIST, ""));
      out.push({ kind: "list", ordered, items });
      continue;
    }
    const heading = /^(#{1,4})\s+(.*)$/.exec(line);
    if (heading) {
      out.push({ kind: "heading", level: heading[1].length, text: heading[2] });
      i++;
      continue;
    }
    if (/^\s*>\s?/.test(line)) {
      const quote: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) quote.push(lines[i++].replace(/^\s*>\s?/, ""));
      out.push({ kind: "quote", lines: quote });
      continue;
    }
    if (line.trim() === "") {
      i++;
      continue;
    }
    // A paragraph: lines until a blank line or another block.
    const para: string[] = [];
    while (i < lines.length && lines[i].trim() !== "" && !/^\s*(```|[-*]\s|\d+\.\s|#{1,4}\s|>)/.test(lines[i]) && !isTableRow(lines[i])) para.push(lines[i++]);
    out.push({ kind: "para", lines: para });
  }
  return out;
}

/** Text without its inline marks: tig's line mark, bold, code and links. */
export function plain(s: string): string {
  return s
    .replace(/[ \t]*<tig(?:[ \t]+[A-Za-z][\w-]*="[^"\n]*")*[ \t]*\/>/g, "")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/`([^`]+)`/g, "$1")
    .replace(/\[([^\]]+)\]\([^)\s]+\)/g, "$1")
    .trim();
}

/** A block as one line, and whether there is more of it than that line. */
function blockLine(b: MdBlock): { line: string; more: boolean } {
  switch (b.kind) {
    case "heading":
      return { line: plain(b.text), more: false };
    case "para":
    case "quote":
      return { line: plain(b.lines[0] ?? ""), more: b.lines.length > 1 };
    case "list":
      return { line: plain(b.items[0] ?? ""), more: b.items.length > 1 };
    case "table":
      return { line: `表格，${b.rows.length} 列`, more: true };
    case "code":
      return { line: `程式碼，${b.lines.length} 行`, more: true };
  }
}

/** The first line of a message (spec 27): what shows before it is opened. */
export function firstLine(text: string): { line: string; more: boolean } {
  const blocks = parse(text);
  if (!blocks.length) return { line: "", more: false };
  const first = blockLine(blocks[0]);
  return { line: first.line, more: first.more || blocks.length > 1 };
}

export interface MdSection {
  heading: { level: number; text: string };
  body: MdBlock[];
}

/** Blocks split at their highest headings: what comes before the first one, then one section per heading. */
export function sections(blocks: MdBlock[]): { lead: MdBlock[]; parts: MdSection[] } {
  const levels = blocks.flatMap((b) => (b.kind === "heading" ? [b.level] : []));
  if (!levels.length) return { lead: blocks, parts: [] };
  const top = Math.min(...levels);
  const lead: MdBlock[] = [];
  const parts: MdSection[] = [];
  for (const b of blocks) {
    if (b.kind === "heading" && b.level === top) parts.push({ heading: { level: b.level, text: b.text }, body: [] });
    else if (parts.length) parts[parts.length - 1].body.push(b);
    else lead.push(b);
  }
  return { lead, parts };
}

/** The one line under a folded section's heading: how it begins, or the titles of its parts;
 * `more` when the section holds more than that line (it then ends with "…"). */
export function sectionLine(body: MdBlock[]): { line: string; more: boolean } {
  const { lead, parts } = sections(body);
  if (lead.length) {
    const first = blockLine(lead[0]);
    return { line: first.line, more: first.more || body.length > 1 };
  }
  return { line: parts.map((p) => plain(p.heading.text)).join("、"), more: parts.length > 0 };
}
