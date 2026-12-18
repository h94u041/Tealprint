# 現況：tig v0.1.0 與 TealPrint

狀態只用四種：**已實作**（有程式也跑過）、**部分**、**未實作**、**未知**（沒有證據可以判斷）。

## 資料模型

```text
文檔的一行（標記 <tig l="c3d4e5"/>）
  └ 意圖 i7f3a：一段文字範圍；一行可以有多個意圖
      ├ 版本 #1 #2…：文字變了就加一
      ├ 事件：proposed、confirmed、touched、spans、superseded、deprecated、rejected
      └ 連結：意圖的某一版 ↔ commit（kind、state、by、via）
            └ commit a1b2 → 改動的檔案
```

意圖的狀態不存，每次從事件算出來。文檔只放標記，歷史都在 `.tig/ledger/`，每筆紀錄以內容雜湊命名、永不更改。

## tig

| 能力 | 狀態 | 依據 |
|---|---|---|
| 意圖識別 | 已實作 | 第一筆事件的雜湊就是 ID，`ledger.go` |
| 意圖版本 | 已實作 | 文字變動加一；`show i#1` 回得到舊文字（E5） |
| 精確引用 | 部分 | `show` 認得 `i7f3a#2`，`set` 不理會版本（F3） |
| 一段文字多重涵蓋 | 已實作 | 一行多個範圍，範圍可重疊 |
| 意圖 ↔ commit ↔ 檔案 | 已實作 | `LinkEvent` 有版本、種類、狀態；拒絕過的連結會留著 |
| 意圖 ↔ 意圖 | 部分 | 只有 `retire -for`（取代）。依賴、上層、並行都無法表達（F7、E9） |
| 意圖組合與拆分 | 未實作 | `split`、`composed` 只有定義，沒有程式會寫（F5）。`fold` 組合的是 commit，不是意圖 |
| Intent Boundary | 未實作 | 沒有任何欄位。相鄰的只有推測文檔與 `Review` 旗標 |
| 依條件解析集合 | 部分 | `Relations.Set` 往外走一步，每個成員都有理由；不接受任務描述，也沒有排除 |
| 全文搜尋 | 已實作 | 比對文字，不做語義。「刪除」找不到「清除」（E3） |
| 集合的身分與重現 | 未實作 | 每次重算，沒有識別碼（E6） |
| 變更偵測 | 已實作 | `sync` 依行雜湊處理；文字移動記 `spans`，內容變動記 `touched`；確認過的再被改會標 `Review` |
| 演進歷史 | 部分 | 有事件；文字變動不能記原因；沒有指令列出一個意圖的所有事件（F5） |
| 多機合併 | 部分 | 檔案聯集、結果確定；互相矛盾的決定沒有提示（F4） |
| 完整性 | 部分 | 檔名是內容雜湊，讀取時驗證；`by` 是自述，沒有簽章（F6） |
| Git 對應 | 未實作 | tig commit 沒有記 Git hash |
| 匯出 | 未實作 | 沒有 export 指令；`-json` 可以逐項查 |
| MCP | 已實作 | 19 個工具。寫入一律記 `by: ai`、`via: agent`，連結是 `proposed`；沒有確認、拒絕、接受的工具 |
| CLI 與格式文件 | 已實作 | 查詢都有 `-json`；`docs/format.md`；只用 CLI 的完整流程測試 |
| 擴充 | 已實作 | `tigwx-<name>`；工作和步驟有 `x-` 欄位 |
| 發布 | 部分 | 12 個檔案加 `SHA256SUMS`，`go install` 可用，三平台 CI 通過。安裝檔沒有簽章；實際改 PATH 的路徑、macOS 與 Linux 的 setup 沒有跑過 |
| Hub | 部分 | 只帶文檔、鏈與結案報告，不帶帳本；`hub/` 裡沒有提到 ledger 或 intent |
| 跨 Agent 交接 | 未知 | **從沒有實際跑過**。README 只有 `claude mcp add` 的例子 |
| 外部使用者 | 未知 | 1 顆星、0 fork、0 issue、Discussions 關閉（2026-11-06）。無法判斷有沒有人在用 |

## TealPrint

| 能力 | 狀態 | 依據 |
|---|---|---|
| 規劃：意圖、集合、基底、程度、問題、檢查 | 已實作 | 真模型跑過兩輪，都是同一個小專案 |
| 意圖解析（Resolved） | 部分 | 規劃者選 `related`、`files`；沒有排除；有並行意圖的情況沒有測過 |
| 版本固定（Pinned） | 已實作 | `pins` 記版本，改過就停（`internal/build/pins.go`）。缺點見 F1 |
| 釐清問題 | 部分 | `questions`、`gaps`、提問程度；沒有假設欄位（F8），沒有評測 |
| 施工範圍 | 部分 | 標出範圍外的改動；施工者碰不到 `.tig`（`internal/hands/hands.go:161`、兩種 builder 也擋）；沒有 Path Contract 與 L1–L3（搜尋結果 0） |
| 候選池 | 已實作 | 接受才進專案；`accepted`、`candidate`、`alternative` |
| 繼承與組合 | 部分 | 規劃時串好基底；沒有多個候選組合後的驗證快照 |
| 獨立驗證 | 部分 | 看差異與自己跑的檢查，引用會比對；有需求原文，但判定項目都是規劃者寫的；只有一種驗證，按了才跑（F9） |
| 平行評估 | 未實作 | `alternative` 是二選一 |
| 影響分析 | 部分 | 只有積木層的 `graph.Impact`；`tig set -f` 可以當確定性的核心，還沒接 |
| 對齊度狀態 | 部分 | 單次施工有四種判定；專案層的 Missing、Orphaned 沒有 |
| 專案考古 | 部分 | 逆向標記與推測文檔；沒有 Confirmed、Inferred、Unknown、Contradicted 的分類 |
| 交付資產 | 未實作 | 六類都沒有（Delivery 搜尋結果 0） |
| 足跡 | 已實作 | `.tealprint/footprint/` |
| 平台 | 部分 | **只有 Windows**：`GOOS=linux`、`darwin` 編不過（`capabilities/secret/dpapi`）；核心只聽本機 |
| 無介面、CI、PR | 未實作 | |
| 國際化 | 未實作 | 介面只有繁體中文 |
| 公開狀態 | 未實作 | `h94u041/Tealprint` 是空的；本機沒有 remote、沒有 LICENSE；工作樹有大量未提交的改動 |

## 真模型實測的範圍

2026-11-06 跑了兩輪，第二輪共 40 次呼叫、584,868 tokens，模型 `claude-opus-4-8`。修完第一輪發現的問題後，第二輪沒有再出現同樣的錯誤。

**它不能代表的事**：只有一個小專案與三句需求；沒有並行意圖，所以錯納問題沒有被考到；B 沒有驗證，C 沒有施工。品質不能外推到大型專案。
