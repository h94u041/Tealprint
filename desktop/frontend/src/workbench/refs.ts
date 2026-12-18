// tig's references and project paths inside what anyone wrote: known ones lead to
// where they live. Only what the project really has is linked, so a word that merely
// looks like a hash stays a word. Pure, so the rules are easy to test.

import { asFilePath, refKind, type Place } from "./place.ts";

export interface KnownRefs {
  works: Set<string>;
  intents: Set<string>;
  files: Set<string>;
}

export interface RefPiece {
  text: string;
  place?: Place;
}

/** Where one token leads, when the project has what it names. */
export function placeOfToken(token: string, known: KnownRefs): Place | null {
  const kind = refKind(token);
  if (kind === "intent") {
    const short = token.split("#")[0];
    return known.intents.has(short) ? { kind: "intent", ref: short } : null;
  }
  if (kind === "work") return known.works.has(token) ? { kind: "commit", ref: token } : null;
  const file = asFilePath(token);
  if (file && known.files.has(file.path)) return { kind: "file", ...file };
  return null;
}

const TOKEN = /[\w@.\-/]+(?:#\d+|:\d+)?/g;

/**
 * Whether a match is only a piece of a longer name: "src" in "src/login.ts" is not
 * the block called src. A word in other text, or a whole name, is not cut.
 */
export function cutsAName(text: string, from: number, to: number): boolean {
  for (const m of text.matchAll(TOKEN)) {
    if (m.index >= to) break;
    const end = m.index + m[0].replace(/[.\-/]+$/, "").length;
    if (from >= m.index && to <= end) return from !== m.index || to !== end;
  }
  return false;
}

/** Cuts text around the references in it; the text comes back whole. */
export function scanRefs(text: string, known: KnownRefs): RefPiece[] {
  if (known.works.size + known.intents.size + known.files.size === 0) return [{ text }];
  const out: RefPiece[] = [];
  let last = 0;
  for (const m of text.matchAll(TOKEN)) {
    // A sentence's own full stop is not part of the name.
    const token = m[0].replace(/[.\-/]+$/, "");
    const place = token ? placeOfToken(token, known) : null;
    if (!place) continue;
    if (m.index > last) out.push({ text: text.slice(last, m.index) });
    out.push({ text: token, place });
    last = m.index + token.length;
  }
  if (last < text.length) out.push({ text: text.slice(last) });
  return out.length ? out : [{ text }];
}
