# 工作文檔：Claude Code 代勞與對話紀錄

> 需求工作文檔（第二層）。上一份：`2026-10-10-rea積木拓樸圖與模型選擇.md`（rea 拓樸圖因 API 額度不足暫停）。專案總文檔：`.tealprint/project.md`。
> 日期：2026-10-10

## 為什麼

Claude 訂閱（Pro／Max）和 Anthropic API 分開計費：API key 扣的是 Console 的 API 額度，訂閱不會流到 API key。訂閱的登入憑證只能給 Anthropic 自己的產品用，所以 TealPrint 不直接拿它呼叫模型，而是**請本機正式的 Claude Code 代勞**。

## 問答（決定）

| # | 問題 | 你的回答 |
|---|---|---|
| C1 | 一定要有這個選項 | 讓 Claude Code 代勞，而且 Claude 要有對話紀錄 |
| C2 | 哪些工作 | 全部，包括積木對話 |
| C3 | 對話紀錄 | 兩者都要：TealPrint 裡看得到；也記下 session，在 Claude Code 的 `/resume` 能接著聊 |
| C4 | 接續 | 接續對話；積木一個一個分（每個積木一個對話），但全都會影響專案對話 |
| C5 | 標記 | 接續時把對象積木的施工標記帶進對話，對話也標上對象；並附上這個積木**已確認的施工** |
| C6 | 沒有目標積木的工作 | 專案層級的對話 |
| C7 | 工具 | 跟施工者一樣受管 |
| C8 | 設定 | 跟現在的 API key 一樣填；給的是訂閱就平替轉換 |
| C9 | 怎麼認出訂閱 | 兩種都支援：key 欄位貼 `claude setup-token` 產生的訂閱 token（`sk-ant-oat…`）就自動走 Claude Code；也可以選「用本機 Claude Code 已登入的帳號」不貼 |
| C10 | 已完成 | 已確認的施工（目標、完成條件、結果） |
| C11 | 積木對話怎麼影響專案對話 | 兩者：積木對話結束時記下摘要；專案對話接續時帶入上次之後有變化的積木對話摘要 |
| C12 | 模型 | Claude Code 自己的預設（不傳 `--model`） |

## 做法

**認證與平替**（`internal/llm`）
- Anthropic 服務多一個認證方式：`api_key`（照舊）、`subscription`（訂閱 token）、`claude_login`（本機 Claude Code 的登入）。
- 存 key 時看前綴：`sk-ant-oat` 是訂閱 token → 自動設成 `subscription`。選「用本機 Claude Code 登入」→ `claude_login`，不需要 key。
- 訂閱的服務：所有工作改由 Claude Code 提供者完成，呼叫端不用改。訂閱 token 只透過環境變數 `CLAUDE_CODE_OAUTH_TOKEN` 交給 Claude Code 程序，不進事件紀錄、不回給客戶端；API key 不帶給 Claude Code。

**Claude Code 提供者**（`capabilities/llm/claudecode`）
- 一次呼叫＝一次 `claude -p --output-format stream-json`：`--system-prompt`（TealPrint 的系統提示）、要 JSON 時 `--json-schema`、`--tools ""`（關掉內建工具）、`--strict-mcp-config`。
- 對話：新的用 `--session-id`，接續用 `--resume`；`--name` 標上對象（例如「TealPrint · rea · 積木「問候」」）。在專案資料夾執行，所以在那個資料夾的 Claude Code `/resume` 看得到。
- 用工具的工作（積木對話、內建施工者）：呼叫端的工具以 MCP 交給 Claude Code。Claude Code 要用工具時，提供者把呼叫交回給 TealPrint 的呼叫端執行（照原本的規則：積木對話唯讀、施工者照施工者之手的規則），結果再送回同一個 Claude Code 程序。Claude Code 只能透過 TealPrint 的工具動手——**跟施工者一樣受管**。
- 用量照記；花費標成「訂閱」，不換算美元。

**對話與對象**（`internal/convo`）
- 每次呼叫帶上對象：積木（積木對話、比對文檔、鎖定單一積木的規劃）或專案（其他）。
- 每個對象一個 Claude Code 對話；對話 id、每一輪送出的內容與回覆、用量都記成事件 `AIConversation`。
- 接續積木對話時帶入：這個積木上次之後的施工標記、已確認的施工（目標、完成條件、結果）。
- 積木對話每一輪結束：記下摘要給專案。接續專案對話時帶入：上次之後有變化的積木對話摘要。
- 用 API 的服務照舊（每次自足的提示），不受影響。

**介面**
- 設定頁：key 欄位說明可以貼 API key 或訂閱 token；多一個「用本機 Claude Code 登入」；目前的服務顯示「訂閱（經由 Claude Code）」。
- 積木編輯器與專案：看得到 Claude Code 對話（每一輪、帶入了什麼、用量），以及 session id（可在 Claude Code `/resume`）。

## 要做的事

| # | 工作 | 完成條件 | 狀態 |
|---|---|---|---|
| 1 | 認證方式與平替 | 測試：貼訂閱 token → 認成訂閱；`claude_login` 不需要 key；訂閱的服務的呼叫走 Claude Code 提供者；token 不出現在設定回應 | ✅ 完成（測試 `TestSubscriptionGoesThroughClaudeCode`）；換現成模型時保留訂閱 |
| 2 | Claude Code 提供者（不用工具） | 測試（假的 claude）：參數正確（system、schema、tools 關閉、session、name、不帶 model）、JSON 回覆、用量、錯誤 | ✅ 完成（`capabilities/llm/claudecode`；測試 `TestOneCallStartsAConversation`、`TestContinuingSendsOnlyTheNewTurn`、`TestFailuresAreClassified`）；API key 不帶給 Claude Code，token 不進紀錄 |
| 3 | 工具橋接 | 測試（假的 claude 透過 MCP 呼叫工具）：工具呼叫交回呼叫端、結果送回、最後回答 | ✅ 完成（測試 `TestToolsGoThroughTheCaller`：同一輪的多個呼叫一起交回；`TestAbandonedRunEnds`：呼叫端沒回來就結束程序）；內建施工者也走同一條（`Job.Converse`） |
| 4 | 對象與對話紀錄 | 測試：同一積木接續同一 session、不同積木不同 session、專案層級；帶入標記與已確認的施工；積木摘要帶進專案對話 | ✅ 完成（`internal/convo`；測試 `TestConversationsByObject`）；Claude Code 找不到舊對話時重新開始；API 的服務不記 |
| 5 | 介面 | 設定頁與對話紀錄看得到 | ✅ 完成：設定頁（貼 token 或用本機登入、目前是訂閱）、積木編輯器「Claude Code 對話（這個積木）」、施工流程「Claude Code 對話（專案）」；結構化的回覆顯示重點，原始內容可展開；可複製在 Claude Code 接續的指令 |
| 6 | 規格、藍圖、專案總文檔；演練 | 用假的 claude 演練並截圖；真的 Claude Code 實測要你同意（會用你的訂閱） | ✅ 規格 11 節、18 節；藍圖（AI 區「訂閱經由 Claude Code 代勞」、積木對話區「AI 對話紀錄」）；專案總文檔。演練用假的 claude（照 Claude Code 的參數與 stream-json，經 MCP 呼叫工具，回答來自模擬模型）：積木對話兩輪＋比對文檔接在同一個 session，第一輪帶入施工標記與已確認的施工，專案對話帶入積木對話摘要，用量標成訂閱；截圖 61～63。真的 Claude Code 實測（本機登入）：連線測試 2.6 秒回覆 OK |
| 7 | rea 積木拓樸圖 | 經由 Claude Code 跑（接上一份工作文檔第 3 列） | ⏳ 規劃完成，提案等你在 TealPrint 裡批准 |
