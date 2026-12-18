# 產品發布標準草案：Intent & Engineering Context Pack

**狀態：草案 0.1，還沒有實作，也還沒有其他工具採用。** 名稱和欄位都可以改。

## 要達成的事

**驗收標準**：一個沒有裝 tig、沒有裝 TealPrint、也沒有對話紀錄的新 Agent，只拿到這個 pack，要能回答：

1. 這個產品有哪些正式意圖？哪些只是推測？
2. 帳號刪除這個意圖怎麼演變來的？為什麼？
3. 它由哪些檔案實現，對應哪個 Git commit？
4. 憑什麼說它做到了？哪些部分沒有驗證？
5. 我要改 `src/db.js`，會影響哪些意圖？

答不出來，格式就還不夠。這五題也是自動化測試。

## 形狀

一個資料夾或 `.tar.gz`，隨版本發布，放在 Release 附件或 repo 內：

```text
context-pack/
  manifest.json          版本、來源、每個檔案的雜湊、涵蓋率
  intents.jsonl          Intent Manifest
  evolution/             Intent Evolution：帳本紀錄原封不動
  capabilities.json      Capability Catalog
  mapping.jsonl          Implementation Mapping
  evidence.jsonl         Verification Evidence
  impact.json            Change Impact Context
  report.md              給人看，全部由上面產生，可以刪掉重產
```

**不把它簡化成 Markdown 摘要**：真正的資料是 JSON。`report.md` 是一個產出，不是來源。

## 誰產生什麼

| 檔案 | 產生者 | 只有 tig 時 |
|---|---|---|
| `intents.jsonl`、`evolution/`、`mapping.jsonl` | `tigwx export` | 有 |
| `impact.json` 的工程部分 | `tigwx export`（由 commit 與檔案算） | 有 |
| `capabilities.json` | harness 或人 | 沒有，`coverage` 會標出 |
| `evidence.jsonl` | harness | 只有 `tigwx accept` 的決定 |
| `impact.json` 的意圖部分 | harness | 只有 `relations` |

每個檔案都寫明 `producer`，所以其他工具可以補齊或取代。tig 只匯出自己知道的，不替 TealPrint 定義「功能」或「驗證」。

## manifest.json

```json
{
  "schema": "iec-pack/0.1",
  "product": {"name": "shop", "version": "1.4.0", "git": "9f3c1ab…"},
  "generated": {"at": "2027-01-04T00:00:00Z", "by": "tigwx 0.3.0"},
  "ledger": {"records": 412, "digest": "sha256:…"},
  "files": {
    "intents.jsonl": {"sha256": "…", "producer": "tigwx 0.3.0"},
    "evidence.jsonl": {"sha256": "…", "producer": "tealprint 0.9.0"}
  },
  "coverage": {
    "intents": {"confirmed": 38, "proposed": 6, "review": 2, "unlinked": 4},
    "verified": {"withIndependentEvidence": 12, "modelOnly": 20, "none": 6},
    "missing": ["capabilities.json"]
  }
}
```

**`coverage` 是誠實欄位**：缺什麼、多少項只有模型判讀，都寫在最前面，避免把不完整的 pack 讀成完整。

## intents.jsonl

```json
{"id":"7f3a…","short":"i7f3a","revision":2,"text":"使用者可以刪除自己的帳號，刪除後 30 天內可以復原。",
 "state":"confirmed","by":"human","via":"direct","source":"README.md#L12",
 "relations":[{"kind":"parallel","to":"i9c2d","state":"confirmed"}],
 "tags":{"consequence":"data-loss"},"alignment":"conformant"}
```

`alignment` 用願景的七種：Conformant、Missing、Partial、Divergent、Superseded、Unknown、Orphaned。只有 harness 能給，沒有就省略，不預設成通過。

推測的意圖**可以出現**，但 `state` 必須是 `proposed`，讀者才分得清。

## evolution/

帳本紀錄原封不動複製，檔名就是內容雜湊，所以**任何人不用 tig 也能驗證**：算 SHA-256 比對檔名。格式依 `docs/format.md`，那份文件也要隨 pack 附上或標明版本。

## mapping.jsonl

```json
{"intent":"i7f3a","revision":2,"commit":"a1b2","kind":"implements","state":"confirmed",
 "git":"9f3c1ab…","files":["src/account.js","src/db.js"],"contracts":[]}
```

**前提**：tig commit 目前沒有記 Git hash，要先補上。

## evidence.jsonl

```json
{"intent":"i7f3a","revision":2,"verdict":"partial","class":"model_reading",
 "why":"沒有清除上傳檔案。","quote":{"source":"src/account.js","text":"…"},
 "by":{"tool":"tealprint 0.9.0","model":"…"},"at":"…","builderModel":"…"}
{"intent":"i7f3a","revision":2,"verdict":"conformant","class":"existing_test",
 "command":"npm test","exit":0,"outputDigest":"sha256:…","by":{"tool":"tealprint 0.9.0"},"at":"…"}
```

`class` 用[防線文件](INTENT_INTEGRITY_ARCHITECTURE.md)的分類。一筆證據綁到意圖的**精確版本**，所以意圖改字後舊證據自然失效。

## capabilities.json

```json
[{"id":"account-deletion","name":"帳號刪除","status":"partial","intents":["i7f3a"],
  "entry":["POST /account/delete"],"source":"confirmed"}]
```

`source`：`confirmed` 或 `inferred`，沿用考古的區分。

## impact.json

```json
{"files":{"src/db.js":{"intents":["i7f3a","i9c2d","i0e41"],"shared":true}},
 "intents":{"i7f3a":{"dependsOn":[],"partOf":["i1111"],"parallel":["i9c2d"],"reverify":["npm test"]}}}
```

共用檔案列出來，不代表意圖相關。這份文件要明講，否則會回到錯納的問題。

## 完整性與來源

| 問題 | 做法 | 能證明什麼 |
|---|---|---|
| 檔案被改過嗎 | `manifest.json` 的雜湊 | 內容沒變 |
| 紀錄被改過嗎 | 帳本以內容命名 | 單筆沒變，不能證明沒有少 |
| 誰產生的 | GitHub Artifact Attestations（`actions/attest-build-provenance`） | 哪個 workflow、哪個 commit |
| 真的是人確認的嗎 | 目前**不能證明**（F6）；之後靠簽章 | 目前只能說「有人這樣聲明」 |

## 取得方式

| 對象 | 方式 |
|---|---|
| 人 | `report.md` |
| Agent，有 tig | `tigwx mcp -pack dir`，用相同的查詢工具讀 pack，不需要原始專案 |
| Agent，沒有 tig | 讀 JSON，格式自帶說明 |
| CI | `tigwx pack verify` 驗雜湊與涵蓋率 |

## 相容規則

- `schema` 用主版本加次版本。次版本只加不刪，讀者忽略不認識的欄位。
- 主版本變動才能改語義。工具要同時能讀前一個主版本。
- 每個值只有一種含義；要改含義就換欄位名。

## 和其他格式的關係（假設，未驗證）

- **Agent Trace**：`mapping.jsonl` 可以轉出去。Agent Trace 回答「哪段程式碼是誰寫的」，這裡回答「它是為了哪個意圖」，兩者可以互補。其 repo 位置與目前狀態還要再確認。
- **Spec Kit、OpenSpec**：它們的 Markdown 可以被 tig 標記，當作文檔來源。這條路還沒有試過。

## 實作順序

1. `tigwx export`，只有 `manifest`、`intents`、`evolution`、`mapping`。
2. TealPrint 的 Delivery Report 改由 pack 產生，補 `evidence`。
3. `tigwx pack verify` 與 `mcp -pack`。
4. 用上面五題跑一次：給**不同廠牌的 Agent**，只給 pack。這同時也是跨 Agent 交接 Demo。
