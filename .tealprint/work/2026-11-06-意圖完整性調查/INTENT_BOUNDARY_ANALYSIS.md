# Intent Boundary 語義分析

現有結構完全沒有 Boundary 欄位。問題不是怎麼把七個維度都加進去，而是哪幾個值得存。

**判斷標準**：一個維度只有同時符合下面三點才存。否則它只是沒人讀、漸漸過時的主觀分數。

1. 有程式或流程會因為它而做不同的事。
2. 不能從已有資料算出來。
3. 說得清楚是誰說的，推測的不會變成已確認。

## 逐項回答

| 維度 | 現有結構能表達嗎 | 語義重疊 | 要新增欄位嗎 | 形式 | 相容性 |
|---|---|---|---|---|---|
| **Severity** 違背的後果 | 不能。TealPrint 的 `degree`、`risk` 描述這次施工，不是意圖 | 和 `degree` 部分重疊：高後果應該拉高施工程度 | 要，但放第二批 | 標籤，寫後果種類（`data-loss`、`auth-bypass`），不打 1–5 分 | 安全（E7） |
| **Importance** 對產品的重要性 | 不能 | 和 Primary 重疊 | **現在不要** | 無 | 無 |
| **Primary** 主要展現 | 部分：文檔標題路徑表達了層級 | 和 Importance、`part_of` 重疊 | 不要獨立欄位 | 之後當 `part_of` 關係的屬性 | 安全 |
| **Independence** 能否獨立 | 不能直接說；`Why` 看得出工程上是否共用 | 就是 Relationship 的結果 | 不要 | 由 `parallel`、`depends_on` 和共用檔案推導 | 無 |
| **Relationship** 意圖關係 | 工程面可以（commit、檔案）；意圖面只有取代 | 無 | **要，最優先** | 新紀錄種類，見下 | 安全（E7） |
| **Replaceability** 實現可替換 | 預設就是：意圖寫 What，連結記 How，換實現不動意圖；`refactors` 連結已存在 | 就是 Change Freedom 的第二層 | 不要 | 要鎖定實現，就把它寫進意圖正文 | 無 |
| **Change Freedom** 修改自由度 | 第四層已有（`touched` → `Review`）；第二、三層同上 | 吸收 Replaceability、Independence | 要，只補第一層 | 標籤 `change=open` | 安全 |

## 為什麼這樣判斷

**Importance 現在不存。** 目前沒有任何解析、攔截或驗證會因它而不同。文件說它和 Severity 不同，這是對的，但區分清楚不等於需要存。等 Capability Catalog 要排序時再談。

**Independence 不存，但「沒有關係」和「確認獨立」要分開。** 沒有紀錄可能是獨立，也可能只是沒人想過。所以 `parallel` 要能明確記下，而且只在有人需要時才記，不要求把所有意圖兩兩標完。

**Change Freedom 的四層，只有第一層是新資訊。**

| 層 | 現況 |
|---|---|
| Intent-level Freedom：表現方式可改 | 沒有。任何改字都會讓固定失效並提示。這正是文件 3.4 節按鈕顏色的情況 |
| Implementation Freedom | 預設如此 |
| Independent Evolution | 由關係推導 |
| Intent Change | 已有，文字變動就留事件 |

`change=open` 有立刻用得到的地方：TealPrint 可以不為這類意圖的改字打斷使用者，只留紀錄。這也是 L1–L3 自主等級最早的輸入。

**Severity 寫種類，不打分數。** 「資料遺失」可以被檢查和爭論，「4 分」不行。TealPrint 可以用它決定要不要獨立證據（見[防線](INTENT_INTEGRITY_ARCHITECTURE.md)）。

## 關係的七個子類

| 文件列的關係 | 建議 | 原因 |
|---|---|---|
| 語義相似 | 不存，查詢時算 | 存了就會被誤當關係 |
| 直接相關 | 不存 | 太含糊，拆成下面幾種 |
| 意圖依賴 | `depends_on` | 無法從程式碼推出 |
| 共同上層意圖 | `part_of` | Intent Manifest 需要 |
| 工程資產共用 | 不存，從 commit 與檔案算 | 存了會過時；`FileWhy` 已經回答 |
| 相互影響 | 先不做 | 共用檔案能回答大半；要等影響分析實作後看缺什麼 |
| 平行且獨立 | `parallel` | 需要能明確否定 |

先做 `depends_on`、`part_of`、`parallel` 三種。

## 候選設計

**這仍是候選，不是規格。** 語義是描述：tig 記下來並在查詢時附上，不因此改變集合成員，要不要排除由 harness 決定。

```text
tig-intent-relation 1            tig-intent-tag 1
from <意圖雜湊>                   intent <意圖雜湊>
to <意圖雜湊>                     key change
kind parallel                    value open
state proposed                   state proposed
by ai                            by ai
via nightly-scan                 via nightly-scan
actor …                          actor …
reason …                         reason …
at 2026-…                        at 2026-…
```

- **為什麼不是意圖事件**：關係屬於兩個意圖，有自己的狀態，也不是任一方的新版本。這和 `LinkEvent` 的道理相同，比照它做：只增不改、最新一筆算數、拒絕的留著，不會被再提一次。
- **`kind` 與 `key` 是自由字串**：`docs/format.md` 只列建議用語，符合 tig 獨立的第一條（不用 TealPrint 的字彙）。
- **指令**：`tigwx relate [-kind k] [-propose] [-reject] [-m why] <from> <to>`、`tigwx tag <intent> key=value`；都有 `-json`、`-by`、`-via`，MCP 上只能提案。
- **查詢**：`set` 的成員多一個 `relations` 欄位，新增的 `depends_on` 走一步會帶進成員，理由寫 `relation:i7f3a`；其餘只附註。
- **版本**：關係綁意圖，不綁版本。意圖改字後，關係是否仍成立交給 `Review` 流程。

## 影響

- **tig**：多兩種紀錄、兩個指令、`Set` 多一個欄位。沒有改動既有資料。
- **舊版讀新資料**：E7 驗證不會出錯，只是看不到這些資訊，集合維持舊答案。
- **TealPrint**：規劃者的文句清單多一欄關係；驗證與施工不受影響。
- **不做的代價**：Importance 與 Primary 暫時無法查。沒有程式依賴它們，影響僅限於之後的 Manifest。

## 想清楚再做

現在沒有證據顯示使用者願意花時間標這些東西。若標註要靠人工，它很可能一直是空的。實作時，AI 提案、人確認應該是唯一的預設路徑，並以「關係的提案被接受的比例」當早期指標。
