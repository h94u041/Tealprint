// The small square lights of a one-line work card (spec 27): the colour is
// the state, the number how many things are in it. Pure, so the rules are
// easy to test.

export type Tone = "dispute" | "fail" | "ask" | "approve" | "check" | "run";

export interface Light {
  tone: Tone;
  n: number;
  /** Says what it means, when the tone's own words do not fit. */
  title?: string;
}

const ORDER: Tone[] = ["dispute", "fail", "ask", "approve", "check", "run"];

const TEXT: Record<Tone, (n: number) => string> = {
  dispute: (n) => `有爭議 ${n} 項`,
  fail: (n) => `沒有成功 ${n} 項`,
  ask: (n) => `等你回答 ${n} 題`,
  approve: (n) => `等你批准 ${n} 個提案`,
  check: (n) => `施工完成，等你確認 ${n} 項`,
  run: (n) => `進行中 ${n} 項`,
};

export const lightTitle = (l: Light) => l.title ?? TEXT[l.tone](l.n);

/** The light of a ChangeSet: its state and, for questions, how many are open. */
export function changeSetLight(status: string, openQuestions: number, provisionalResult = false): Light | null {
  switch (status) {
    case "waiting_answers":
      return openQuestions > 0 ? { tone: "ask", n: openQuestions } : { tone: "ask", n: 1, title: "答完了，等你按「依回答重新提案」" };
    case "proposed":
      return { tone: "approve", n: 1 };
    case "approved":
    case "building":
      return { tone: "run", n: 1, title: "施工中" };
    case "built":
      return provisionalResult ? { tone: "check", n: 1, title: "暫定結果：已經在專案裡，之後的施工會讓它確定" } : { tone: "check", n: 1 };
    case "failed":
      return { tone: "fail", n: 1, title: "施工沒有成功" };
  }
  return null;
}

/** The lights of several cards (a stack): one per colour, the numbers added. */
export function sumLights(lists: Light[][]): Light[] {
  const n = new Map<Tone, number>();
  for (const l of lists.flat()) n.set(l.tone, (n.get(l.tone) ?? 0) + l.n);
  return ORDER.filter((t) => n.has(t)).map((tone) => ({ tone, n: n.get(tone)! }));
}
