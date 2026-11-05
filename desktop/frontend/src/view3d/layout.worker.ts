import type { Skeleton } from "../api/client";
import { layout } from "./layout";

// Layout runs in the background (spec 13.4), so a large skeleton never
// holds up a frame. Each answer carries the key it was computed for.

self.onmessage = (e: MessageEvent<{ seq: string; skeleton: Skeleton }>) => {
  const placed = layout(e.data.skeleton);
  (self as unknown as Worker).postMessage({ seq: e.data.seq, placed: [...placed.entries()] });
};
