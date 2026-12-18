# 意圖演進模型

## 三種資產已經分開

| 資產 | 現況 |
|---|---|
| Intent | 事件鏈的身分，第一筆事件的雜湊 |
| Revision | 帶文字的事件，`Revision` 編號；`show i#1` 取得 |
| Event | `.tig/ledger/` 的不可變紀錄 |

文檔正文只有標記 `<tig l="…"/>`，事件歷史沒有混進正文。這部分符合文件要求，**不需要改**，也不需要另外做一條 Evolution Stream：帳本本身就是。

## 事件現況

| 事件 | 有定義 | 有程式寫入 | 誰能觸發 |
|---|---|---|---|
| 提出 `proposed` | 是 | 是 | `mark`、`describe`、`reverse`、MCP |
| 確認 `confirmed` | 是 | 是 | `confirm`、`mark -confirm`；MCP 不行 |
| 修改 `revised` | 是 | **否** | 無。改字一律記成 `touched` |
| 被改動 `touched` | 是 | 是（`marks.go:501`） | `sync` |
| 文字移動 `spans` | 是 | 是 | `sync` |
| 拆分 `split` | 是 | **否** | 無 |
| 組合 `composed` | 是 | **否** | 無 |
| 取代 `superseded` | 是 | 是（`marks.go:876`） | `retire -for` |
| 棄用 `deprecated` | 是 | 是 | `retire` |
| 否決 `rejected` | 是 | 是 | `reject` |
| 衍生 Derived | 否 | 否 | `proposed` 加 `from` 舊版能讀（E10），但沒有指令能寫 |

## 可追溯的問題

文件要求能反向追溯的七件事：

| 問題 | 現況 |
|---|---|
| 最初提出的人或來源 | 有 `by`、`via`、`actor`，但 `by` 是自述（F6） |
| 當時的問題與背景 | **tig 沒有**。TealPrint 的足跡有需求原文，但意圖不指向它 |
| 為什麼採用這個設計 | 部分：事件的 `reason`，有人寫才有 |
| 為什麼排除其他方案 | 部分：`reject -m`、拒絕的連結；TealPrint 的 `alternative` |
| 由哪些意圖衍生 | **沒有**（F5） |
| 哪些被修改或取代 | 有 |
| 每次演進的原因 | **文字變動沒有**：`sync` 沒有 `-m`（F5） |

## 最小演進

每一項都不動既有紀錄。**候選，等決定後才做。**

### EV1 讓文字變動能說原因

`sync -m why -by x -via y`：有原因就記成 `revised`，沒有就維持 `touched`。

`apply` 已經寫好：`revised` 只有在確認過且不是人改的情況才要求覆核。也就是這條路本來就設計了，只是沒有接上。v0.1.0 讀得懂 `revised`。

### EV2 看得到衝突（F4）

`fold` 已經在處理「同一個父事件有兩個子事件」，順序確定（`ledger.go:403`），大家得到相同答案，這點要保留。補的只是把這件事講出來：

- `Intent` 多一個算出來的 `Forks`，列出同一父事件下有矛盾的決定（確認 vs 否決）。
- `show` 顯示，`check` 回報。

不改格式、不存新東西，只讀現有事件。

### EV3 一個意圖的完整歷史

`tigwx log <intent>` 列出所有事件；MCP 多一個 `intent_history`。現在 `show` 只回前一版，事件鏈的資料早已存在，只是沒有出口。

### EV4 來源

事件多一個可選的 `source`：自由字串，放網址、文檔位置或 harness 的紀錄編號。TealPrint 寫足跡編號，其他工具寫自己的。

舊版會略過這個欄位，紀錄檔案也不會被改寫，所以不會遺失。

### EV5 衍生、拆分、組合

**先不做，等意圖演進的 Demo 或使用者真的需要。** 要做時：

- 衍生用 `proposed` 加 `from`，新增 `mark -from`。
- 拆分、組合用已定義的事件種類，新增指令。

**不要新增第一筆事件的種類。** E10 實測：未知種類當第一筆時，那個意圖在 v0.1.0 完全看不見；`proposed` 加 `from` 則正常顯示。

## 意圖演進 Demo 的腳本

以下除了 `log` 與 `sync -m`，v0.1.0 都能做。可以在沒有 TealPrint 的情況下展示：

```text
tigwx describe -f src/account.js "使用者可以刪除自己的帳號。"
# 編輯文檔：加上「刪除後 30 天內可以復原」
tigwx sync -m "法務要求保留期" -by alice      # EV1
tigwx show i7f3a#1                            # 舊的文字
tigwx show i7f3a#2                            # 新的文字與原因
tigwx retire -for i9c2d -m "併入資料保留政策" i7f3a
tigwx log i7f3a                               # EV3
```

## 影響

- **tig**：多一個可選欄位、一個指令、一個旗標、一個算出來的欄位。沒有資料遷移。
- **TealPrint**：`sync` 呼叫可以帶原因；施工的 `reason` 可以指向足跡。
- **不做的代價**：意圖的因果脈絡只有 TealPrint 使用者才看得到，不符合「跨工具傳承」的定位。
