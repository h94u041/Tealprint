import type { CheckOut, RunStatus, Verification } from "../api/client";

// Getting a verification ready and showing it (spec 29): what pops out when
// it runs, and the next step while something it needs is missing.

/** What a verification shows once it runs. */
export type Shows =
  | "output" // TealPrint's output window
  | "console" // a console window of its own (you type into it)
  | "browser" // a new window of your default browser
  | "app" // the program's own window
  | "none"; // steps: followed on the verification page

export function shows(v: Pick<Verification, "kind" | "interactive" | "open">): Shows {
  switch (v.kind) {
    case "command":
      return v.interactive ? "console" : "output";
    case "service":
      return v.open ? "browser" : "output";
    case "app":
      return "app";
    case "open":
      return "browser";
    default:
      return "none";
  }
}

/** The next step while getting a verification ready. */
export type Step =
  | { kind: "installing"; index: number } // its install runs
  | { kind: "allow-check"; index: number } // checking it needs your permission
  | { kind: "install"; index: number } // install it with its command
  | { kind: "manual"; index: number } // install it yourself, then check again
  | { kind: "run" }; // everything is there

const live = (r?: RunStatus) => r?.state === "running" || r?.state === "ready";

/** The first thing still missing decides the next step; nothing missing: run it. */
export function nextStep(checks: CheckOut[], installs?: Record<string, RunStatus>): Step {
  for (const c of checks) {
    if (c.state === "ok" || c.state === "unchecked") continue;
    if (live(installs?.[c.index])) return { kind: "installing", index: c.index };
    if (c.state === "ask") return { kind: "allow-check", index: c.index };
    if (c.state === "missing" && c.install) return { kind: "install", index: c.index };
    return { kind: "manual", index: c.index };
  }
  return { kind: "run" };
}

/** Installs that ended since last time (to check those again). */
export function endedInstalls(before: Record<string, RunStatus> | undefined, now: Record<string, RunStatus> | undefined): number[] {
  const out: number[] = [];
  for (const [i, r] of Object.entries(now ?? {})) {
    const was = before?.[i];
    if (!live(r) && (live(was) || (was && was.started !== r.started))) out.push(Number(i));
  }
  return out;
}

/** A web address, or a file of the project as a file:// address. */
export function openTarget(open: string, root: string) {
  if (/^https?:\/\//i.test(open)) return open;
  return "file:///" + `${root.replace(/\\/g, "/").replace(/\/$/, "")}/${open}`.replace(/^\/+/, "");
}
