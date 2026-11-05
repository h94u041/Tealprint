// Mentions of document content: where anything TealPrint, a builder or a
// question says quotes a document (「…」, 『…』, “…”), the quote is linked to
// that place in the document, so it can be looked at and jumped to. Pure,
// so the matching is easy to test; DocRefs.tsx draws the links.

import { plain } from "./md.ts";

export interface RefDoc {
  id: string;
  name: string;
  content: string;
}

/** Where a quote is in a document. */
export interface DocHit {
  doc: string;
  name: string;
  /** The quoted words, as they show in the document. */
  quote: string;
  line: number;
  /** The headings above it, outermost first. */
  trail: string[];
  /** The quoted line with the lines around it in the same paragraph. */
  excerpt: string[];
}

export interface Piece {
  text: string;
  hit?: DocHit;
}

interface Line {
  text: string;
  trail: string[];
  blank: boolean;
  heading?: boolean;
}

interface Indexed {
  id: string;
  name: string;
  lines: Line[];
}

export type DocIndex = Indexed[];

const QUOTE = /「([^「」\n]{2,120})」|『([^『』\n]{2,120})』|“([^“”\n]{2,120})”/g;
const LIST = /^\s*([-*]|\d+\.)\s+/;

/** A document's lines as they read: no marks, a table row as its cells. */
export function index(docs: RefDoc[]): DocIndex {
  return docs.map((d) => {
    const lines: Line[] = [];
    const trail: { level: number; text: string }[] = [];
    let fence = false;
    for (const raw of d.content.replace(/\r\n/g, "\n").split("\n")) {
      if (/^\s*```/.test(raw)) {
        fence = !fence;
        lines.push({ text: "", trail: trail.map((t) => t.text), blank: true });
        continue;
      }
      const h = fence ? null : /^(#{1,6})\s+(.*)$/.exec(raw);
      if (h) {
        const level = h[1].length;
        while (trail.length && trail[trail.length - 1].level >= level) trail.pop();
        const text = plain(h[2]);
        lines.push({ text, trail: trail.map((t) => t.text), blank: false, heading: true });
        trail.push({ level, text });
        continue;
      }
      let text = raw;
      if (!fence) {
        if (/^\s*\|?\s*:?-{3,}[-|:\s]*$/.test(text) && text.includes("-")) text = "";
        else if (/^\s*\|.*\|\s*$/.test(text)) text = text.trim().replace(/^\||\|$/g, "").split("|").map((c) => plain(c)).join(" · ");
        else text = plain(text.replace(/^\s*>\s?/, "").replace(LIST, ""));
      }
      lines.push({ text: text.trim(), trail: trail.map((t) => t.text), blank: !text.trim() });
    }
    return { id: d.id, name: d.name, lines };
  });
}

const same = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

/** Where in the documents a quote is: a heading or a document's name it names, or words long enough to mean that place. */
export function find(quote: string, ix: DocIndex): DocHit | null {
  const q = plain(quote).replace(/\s+/g, " ");
  const n = [...q].length;
  if (n < 2) return null;
  for (const d of ix) {
    if (same(d.name, q)) return hit(d, Math.max(0, d.lines.findIndex((l) => !l.blank)), q);
    const at = d.lines.findIndex((l) => l.heading && same(l.text, q));
    if (at >= 0) return hit(d, at, q);
  }
  if (n < 4) return null;
  for (const d of ix) {
    const at = d.lines.findIndex((l) => l.text.replace(/\s+/g, " ").includes(q));
    if (at >= 0) return hit(d, at, q);
  }
  return null;
}

function hit(d: Indexed, at: number, quote: string): DocHit {
  let from = at;
  let to = at;
  const near = (i: number) => !d.lines[i].blank && !d.lines[i].heading;
  // A heading shows what its section begins with.
  if (d.lines[at].heading) while (to < d.lines.length - 1 && to - at < 3 && (d.lines[to + 1].blank ? to === at : near(to + 1))) to++;
  else {
    while (from > 0 && at - from < 2 && near(from - 1)) from--;
    while (to < d.lines.length - 1 && to - at < 2 && near(to + 1)) to++;
  }
  const excerpt = d.lines.slice(from, to + 1).filter((l) => !l.blank).map((l) => l.text);
  return { doc: d.id, name: d.name, quote, line: at, trail: d.lines[at].trail, excerpt };
}

/** Text cut at its quotes of the documents: each quote that is found carries where it is. */
export function link(text: string, ix: DocIndex): Piece[] {
  if (!ix.length || !/[「『“]/.test(text)) return [{ text }];
  const out: Piece[] = [];
  let last = 0;
  for (const m of text.matchAll(QUOTE)) {
    const found = find(m[1] ?? m[2] ?? m[3], ix);
    if (!found) continue;
    if (m.index! > last) out.push({ text: text.slice(last, m.index) });
    out.push({ text: m[0], hit: found });
    last = m.index! + m[0].length;
  }
  if (last < text.length) out.push({ text: text.slice(last) });
  return out;
}
