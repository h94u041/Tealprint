import { OpenOutput, OpenWindow } from "../../bindings/tealprint/desktop/core";

// Results show on the verification page; these are for when you ask to see one
// outside TealPrint. Without the desktop app (a preview in a browser), the
// browser's own pop-up windows stand in.

/** A web page (or a file of the project) in a new window of the default browser. */
export function openWindow(url: string) {
  OpenWindow(url).catch(() => window.open(url, "_blank", "popup,width=1200,height=820"));
}

/** Where a verification's output window loads. */
export function outputURL(project: string, id: string, title: string) {
  return "/?" + new URLSearchParams({ popup: "output", project, id, title }).toString();
}

/** A verification's output in a window of its own (one per verification). */
export function openOutput(project: string, id: string, title: string) {
  OpenOutput(project, id, title).catch(() => window.open(outputURL(project, id, title), `output:${id}`, "popup,width=920,height=620"));
}
