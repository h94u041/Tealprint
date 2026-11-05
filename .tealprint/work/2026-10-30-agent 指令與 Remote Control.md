# agent 指令與 Remote Control

日期：2026-10-30　狀態：完成，待實際使用驗證

## 為什麼

TealPrint 只會用 Claude Code 對話和施工，不能像在 Claude Code 裡那樣下指令：不能 /compact 專案的對話，也不能開 Remote Control 用手機或 claude.ai 接手。

## 問答（決定）

| # | 項目 | 問題 | 你的回答 |
|---|---|---|---|
| R1 | 指令範圍 | 能執行哪些 agent 指令 | Remote Control、Claude Code 內建斜線指令；做成抽象讓其他 agent 也能用，做不到的以 Claude Code 為預設 |
| R2 | 作用對象 | 指令作用在哪個對話 | 專案的對話 |
| R3 | 入口 | 在哪裡下指令 | 命令選擇區、對話框輸入 /、狀態列按鈕 |
| R4 | 掌控 | 執行前要不要問 | 依指令設定：逐一決定哪些直接執行、哪些先問；預設都先問 |

## 做法

- 抽象：「agent」有名字、能列出指令、能對一個對話執行指令；能開 Remote Control 的另外標明。Claude Code 是預設；Gemini CLI 只有自訂指令（`.gemini/commands`），沒有 Remote Control。用哪個 agent：有 Claude Code 就用它，沒有才用 Gemini CLI。
- 指令清單：Claude Code 在非互動模式能用的內建指令（/compact、/context、/cost、/init、/review、/security-review、/release-notes），加上專案與使用者的自訂指令（`.claude/commands`）和 skills（`.claude/skills`）。
- 執行：對專案的對話（TealPrint 為專案保留的 Claude Code session）`claude -p "/指令 參數" --resume <session>`；還沒有專案對話時開一個新的，之後成為專案的對話。每次執行記成一筆紀錄（指令、結果、誰按的），結果顯示在下方面板「agent 指令」。
- 掌控：核心檢查——不在「直接執行」清單裡的指令，沒有確認就不執行。確認框可以勾「以後這個指令直接執行」；設定頁可以逐一改回來。
- Remote Control：在專案目錄開一個新的終端機視窗執行 `claude --resume <專案對話> --remote-control "TealPrint · 專案名"`（互動模式需要終端機）。狀態列按鈕顯示是否開著，點了可以開或關；開著時到 claude.ai/code 或手機 App 找這個名字接手。
- 入口：命令選擇區多一類「agent 指令」；施工側欄的需求框與施工對話框開頭打 / 跳出指令清單；狀態列 Remote Control 按鈕。

## 要注意

- Remote Control 開著時，你在手機上和 TealPrint 同時往專案的對話寫，兩邊會分岔；TealPrint 在 Remote Control 開著時提醒這件事。
- 內建指令在非互動模式不一定都能用；不能用的會照 Claude Code 的回覆顯示。

## 要做的事

| # | 工作 | 完成條件 | 狀態 |
|---|---|---|---|
| 1 | agent 抽象與 Claude Code、Gemini CLI | 列出指令、執行指令；有測試（假的 claude） | 完成 |
| 2 | 執行 API 與掌控 | 沒確認不執行；直接執行清單；紀錄；有測試 | 完成 |
| 3 | Remote Control | 開、關、狀態 | 完成（沒有實際開過） |
| 4 | 入口 | 命令選擇區、/ 選單、狀態列按鈕、設定 | 完成 |
| 5 | 驗證 | go test、tsc、npm test；預覽截圖 | 完成 |

## 施工紀錄

- 抽象：`internal/agentcmd`（Agent、Remote、指令掃描、Remote Control 的行程管理：自己的終端機視窗，記著行程以便顯示狀態與關閉，TealPrint 結束時一併關閉）。
- Claude Code：`capabilities/agent/claudecode`。內建指令清單；專案的 `.claude/commands`、`.claude/skills`，以及你自己的 `~/.claude/commands`、`~/.claude/skills`。執行方式是 `claude -p --output-format json --resume <專案對話>`，指令從標準輸入送進去。Remote Control 用 `claude --remote-control "<名字>" --resume <專案對話>`。
- Gemini CLI：`capabilities/agent/geminicli`。只有 `.gemini/commands/*.toml` 的自訂指令，執行時把 prompt 展開（`{{args}}`）後問一次。
- API：`internal/agentapi`，包含 `GET /agent`、`POST /agent/run`、`POST /agent/remote`。沒在直接執行清單的指令會回 `needsConfirm`；`always` 會把指令加進清單（專案設定 `directAgentCommands`）。每次執行記成專案對話的一輪（`convo.Keeper.Record`），而且會接著上一輪帶過的內容。
- 前端：`workbench/AgentCommands.tsx` 負責確認框、執行中與結果卡、`/` 選單和狀態列的 Remote 按鈕。命令選擇區多了「agent 指令」一類。施工側欄的需求框與施工對話框打 / 會跳出選單；施工對話框自己的 /stop 等指令排在前面。「專案 › 施工者的手」列出直接執行的指令，可以改回先問。
- 藍圖：「連線」多一個葉積木「agent 指令」。

## 驗證

- `go test ./...`、`go vet ./...` 通過；新增 `TestCommandsAndRun`（假的 claude：續接專案對話、沒有對話時開新的並命名、Remote Control 參數）、`TestCustomCommands`（Gemini 自訂指令）、`TestAgentCommands`（先問、以後直接執行、記成專案對話的一輪、Remote Control 開關）。
- `tsc` 乾淨；`npm test` 50 個通過。
- 預覽：`/` 選單、/context 的確認框、命令選擇區的 agent 指令、Remote Control 的確認框。
- 沒有實際驗證：真的執行 Claude Code 指令（會用到訂閱額度）、真的開 Remote Control（會在你的 claude.ai 帳號開一個工作階段）。內建指令在非互動模式能不能用，以實際執行的回覆為準。

## 修正：Remote Control 連不上（改成編輯器的做法）

- 原本的做法：開一個終端機視窗跑 `claude --remote-control`。它要求資料夾先被信任；TealPrint 寫進 `~/.claude.json` 的信任標記，會被正在執行的 Claude Code（例如 VS Code 裡的）整份覆寫回去，所以視窗一開就結束，手機看不到。
- VS Code 擴充套件的做法（實際查過、實測過）：Claude Code 以 stream-json 模式執行，由宿主程式持有，從控制通道送 `remote_control {enabled, name}` 請求，回覆 `session_url`。這條路不檢查資料夾信任；舊版 2.1.162 和新版 2.1.312 都可以。
- 現在 TealPrint 照做：
  - 背景執行、不開視窗，接續專案的對話（`--resume`；沒有對話時用 `--session-id` 開新的）。
  - 面板顯示連結、連線狀態（等待連上／已連上／重新連線／失敗），可以複製連結、在瀏覽器開啟、關閉。
  - 需要權限的動作（`--permission-prompt-tool stdio` 回來的 `can_use_tool`）在 TealPrint 顯示「允許／拒絕」；在手機上先回答了，這邊就收掉（`control_cancel_request`）。其他控制請求一律回「不支援」。
  - 手機上的每一輪都記成專案對話的一輪。
  - 關閉時先關掉輸入讓它自己結束，5 秒內沒結束才強制結束。
- 移除：信任檢查、寫入 `~/.claude.json`、終端機視窗。之前寫入時留下的 `~/.claude.json.tealprint-backup` 可以刪掉。
- 測試：`TestConnect`（假的 Claude Code 走同一套協定：連結、連線狀態、詢問、手機上回答、允許時帶回原輸入、手機的一輪、關閉）；`TestAgentCommands` 改測面板狀態、回答、重複回答、手機的一輪記進對話、自己結束時的原因。
- 實測（預覽核心、示範專案）：開啟 2 秒內拿到 claude.ai 連結，連線狀態變成已連上；關閉 1 秒內背景程序結束。
- 沒實測：從手機實際送訊息、在 TealPrint 回答手機觸發的權限詢問（協定已用直接輸入的方式實測過 `can_use_tool`）。
- 後續修正：關閉時先送 `remote_control {enabled:false}` 再結束 Claude Code。直接結束的話，claude.ai 上的對話會一直顯示「思考中」，因為它還在等這台電腦回答。測試時留下的四個卡住的工作階段，已經用新版 Claude Code（2.1.312）的 `reattach_session_id` 接回去並正確關閉。舊版 2.1.162 不支援接回，只會開新的工作階段。
