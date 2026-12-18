# 意圖完整性調查

- **依據**：[願景文件原文](../2026-11-05-願景文件原文（9段）.md) 第 72–677 行，使用者 2026-11-06 再次貼上，並指定先當 Architecture Investigation，不當開發規格。
- **對照對象**：已發布的 tig `v0.1.0`（commit `1ce6e6a`）；TealPrint 工作樹（`5ed584b` 加上尚未提交的改動）。
- **性質**：分析與候選設計。所有建議都還沒有定案，也沒有因此改動功能程式。
- **實驗**：都在暫存資料夾跑，沒有呼叫模型。腳本和原始輸出在 [experiments/](experiments/)，文中 E1–E11 就是指這些實驗。

## 結論

1. **願景裡的概念，多數已經有對應的結構，缺的是把它們接好。** Retrieved / Resolved / Pinned 已經以三段存在（`tig set` → 規劃者 → `pins`），Intent / Revision / Event 也已經分開。不需要重做。
2. **「新增帳號刪除」會不會錯納訂單刪除？看走哪條路。** 從句子出發不會（E1）；共用 commit 會（E4），要排除只能否認這個 commit 屬於它，commit 真的兩個都做時就說不出來（E4b）；規劃者只要把共用檔案列進 `files`，訂單刪除和過期清除就會被固定（E11）。規劃者真的會不會這樣列，**還沒用真模型測過，是未知**。
3. **七個 Boundary 維度，建議只存兩樣東西**：意圖之間的關係，以及一個可選的描述標籤（修改自由度、後果種類）。其餘的不是重疊，就是目前沒有任何程式會用到。
4. **找到幾個現有行為和它的說法不一致**（下表 F2–F6、F9）。多半是小修，比新增維度更該先做。
5. **往後相容的路是通的。** v0.1.0 讀到未知表頭、未知欄位、未知事件種類都不會壞（E7）。例外：未知種類當**第一筆**事件時，那個意圖在舊版看不到（E10），所以不該新增第一筆事件的種類。
6. **最大的未知不在程式**：這些語義缺口對真實使用者重不重要，目前沒有任何外部使用者可以回答。見[總規劃](../2026-11-06-完成願景的總規劃.md)。

## 願景文件的前提和現況不同的地方

文件要求「不得假設尚未實作」，反過來也一樣。這兩個前提實際查過，**不成立**：

- **「檢查現有 Boundary」**：tig 沒有任何 Boundary 實作，所以第二階段的問題變成要不要加，而不是現有的夠不夠。
- **「已實作依任務、功能、模組解析」**：tig 只能從句子、意圖、commit、檔案出發走一步；依任務解析是 TealPrint 的規劃者在做，而且靠模型。

## 發現清單

| 編號 | 發現 | 證據 | 歸屬 | 詳見 |
|---|---|---|---|---|
| F1 | 規劃者列共用檔案，並行意圖就被固定，之後可能擋下施工 | E11（固定已實測，擋下施工是讀程式） | TealPrint | [集合](INTENT_SET_ANALYSIS.md) |
| F2 | 共用 commit 會帶入並行意圖，理由只寫 `commit:`；`link -reject` 只能否認 commit，說不出「兩個都做，但意圖互不相關」 | E4、E4b、E9 | tig | [集合](INTENT_SET_ANALYSIS.md) |
| F3 | `set -i i7f3a#1` 不理會版本，靜靜回最新版 | E5 | tig | [集合](INTENT_SET_ANALYSIS.md) |
| F4 | 兩台機器一邊確認、一邊拒絕，合併後晚的贏，沒有任何提示 | E8 | tig | [演進](INTENT_EVOLUTION_DESIGN.md) |
| F5 | `revised`、`split`、`composed` 定義了但沒有程式會寫；`sync` 不能記原因 | 搜尋程式、`help sync` | tig | [演進](INTENT_EVOLUTION_DESIGN.md) |
| F6 | CLI 的 `by` 預設是 `human`，代理人用 shell 執行也會被記成人 | E8 輸出、`cmd/tigwx/main.go:307` | tig | [防線](INTENT_INTEGRITY_ARCHITECTURE.md) |
| F7 | 意圖之間只有 `retire -for` 能留關係，依賴、上層、並行都說不出來 | E9 | tig | [邊界](INTENT_BOUNDARY_ANALYSIS.md) |
| F8 | 規劃者沒有欄位可以寫假設和排除原因 | `Proposal` 結構 | TealPrint | [防線](INTENT_INTEGRITY_ARCHITECTURE.md) |
| F9 | 獨立驗證的項目和檢查都由規劃者產生；所有證據混在一起，看不出來源 | `internal/build/review.go` | TealPrint | [防線](INTENT_INTEGRITY_ARCHITECTURE.md) |
| F10 | 集合沒有身分，事後算不回當時的成員 | E6 | tig、TealPrint | [集合](INTENT_SET_ANALYSIS.md) |

## 文件

| 檔案 | 內容 |
|---|---|
| [CURRENT_STATE.md](CURRENT_STATE.md) | tig 與 TealPrint 的現況：已實作、部分、未實作、未知 |
| [INTENT_BOUNDARY_ANALYSIS.md](INTENT_BOUNDARY_ANALYSIS.md) | 七個維度逐一回答五個問題，建議存什麼、不存什麼 |
| [INTENT_SET_ANALYSIS.md](INTENT_SET_ANALYSIS.md) | 集合怎麼形成、帳號刪除的實測、最小修正 |
| [INTENT_EVOLUTION_DESIGN.md](INTENT_EVOLUTION_DESIGN.md) | 事件現況與最小演進 |
| [INTENT_INTEGRITY_ARCHITECTURE.md](INTENT_INTEGRITY_ARCHITECTURE.md) | 八道防線各自的洞、tig 與 TealPrint 的分工 |
| [PRODUCT_DELIVERY_STANDARD.md](PRODUCT_DELIVERY_STANDARD.md) | 機器可解析的發布格式草案 |
| [EVOLUTION_ROADMAP.md](EVOLUTION_ROADMAP.md) | 分階段路線、相容策略、每階段的驗收 |

產品、平台、工具與里程碑在[總規劃](../2026-11-06-完成願景的總規劃.md)，這裡只談語義與工程。
