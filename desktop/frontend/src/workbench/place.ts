// A place in the project anything can lead to, and how a link written in a
// document or a reference someone typed turns into one. Pure, so the rules are easy
// to test: what a document's text can make the app open goes through here.

export type TigFilter = "all" | "trouble" | "disputed" | "pending" | "candidate" | "open" | "unbound";

export type Place =
  | { kind: "block"; id: string; filter?: TigFilter }
  | { kind: "commit"; ref: string }
  | { kind: "intent"; ref: string }
  | { kind: "file"; path: string; line?: number }
  | { kind: "sentence"; path: string; line?: number; text: string }
  | { kind: "doc"; path: string; heading?: string }
  | { kind: "docgraph" }
  /** The verification page: at a stage or an item (pressed: it was just pressed), or only what is about a block. */
  | { kind: "verify"; id?: string; block?: string; pressed?: boolean };

/** What a link in a document points at. */
export type LinkTarget = { kind: "web"; url: string } | { kind: "anchor"; heading: string } | { kind: "path"; path: string; line?: number; heading?: string } | { kind: "none" };

const SCHEME = /^[a-zA-Z][a-zA-Z0-9+.-]*:/;

/**
 * Where a link written in the document at base leads. Documents are not to be
 * trusted: only web addresses leave the app, any other scheme leads nowhere, and a
 * path that climbs out of the project leads nowhere.
 */
export function resolveLink(base: string, url: string): LinkTarget {
  const raw = url.trim();
  if (!raw) return { kind: "none" };
  if (/^(https?:\/\/|mailto:)/i.test(raw)) return { kind: "web", url: raw };
  // A Windows drive letter is a scheme as far as this goes: it leads outside the project.
  if (SCHEME.test(raw) || raw.startsWith("//") || raw.startsWith("\\")) return { kind: "none" };
  if (raw.startsWith("#")) return { kind: "anchor", heading: decode(raw.slice(1)) };
  const at = raw.indexOf("#");
  const file = decode(at < 0 ? raw : raw.slice(0, at));
  const frag = at < 0 ? "" : decode(raw.slice(at + 1));
  const from = file.startsWith("/") ? [] : base.split("/").slice(0, -1);
  const out = [...from];
  for (const part of file.replace(/\\/g, "/").split("/")) {
    if (part === "" || part === ".") continue;
    if (part === "..") {
      if (out.length === 0) return { kind: "none" };
      out.pop();
    } else out.push(part);
  }
  if (out.length === 0) return { kind: "none" };
  const line = /^L(\d+)/.exec(frag);
  return { kind: "path", path: out.join("/"), ...(line ? { line: Number(line[1]) } : frag ? { heading: frag } : {}) };
}

function decode(s: string) {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

/** A heading as a link's fragment names it: GitHub's rule, so #payment-flow finds "Payment flow". */
export function headingSlug(s: string): string {
  return s
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");
}

/** What kind of tig reference someone typed, or null when it is not one. */
export function refKind(q: string): "intent" | "line" | "event" | "work" | null {
  const t = q.trim();
  if (/^i[0-9a-f]{4,64}(#\d+)?$/.test(t)) return "intent";
  if (/^ev[0-9a-f]{4,64}$/.test(t)) return "event";
  if (/^l[0-9a-f]{4,64}(:\d+-\d+)?$/.test(t)) return "line";
  if (/^[0-9a-f]{4,64}$/.test(t)) return "work";
  return null;
}

const FILE = /^([\w@.\-]+\/)*[\w@.\-]+\.[A-Za-z0-9]{1,8}(?::(\d+))?$/;

/** A path with an optional :line, as code or a reply writes one; null when it does not look like a file. */
export function asFilePath(text: string): { path: string; line?: number } | null {
  const m = FILE.exec(text.trim());
  if (!m || text.includes("..")) return null;
  const at = text.lastIndexOf(":");
  return m[2] ? { path: text.slice(0, at).trim(), line: Number(m[2]) } : { path: text.trim() };
}
