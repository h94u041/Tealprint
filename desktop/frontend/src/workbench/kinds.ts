// What kind of block tig made (spec 32), in words.
export const KIND_TEXT: Record<string, string> = {
  bound: "已對照",
  "no-sentence": "沒有對到文句",
  baseline: "基準",
  open: "還沒施工",
  rest: "還沒對照的舊程式",
  commit: "hashid",
  folder: "資料夾",
};

// The kinds in the order the side bar lists them: design first, old code last.
export const KIND_ORDER = ["open", "bound", "no-sentence", "baseline", "rest"];
