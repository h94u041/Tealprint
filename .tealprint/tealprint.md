# TealPrint 專案工作文檔

> **專案總文檔**（第一層，spec 7「工作文檔」）。
> 撰寫者：Claude（目前代替 TealPrint 的施工 agent）。使用者可以直接修改；TealPrint 會把修改認成你的版本，並問要不要依照修改施工。
> 目標：把這份文檔交給另一個 agent，他能複刻出 90% 以上的 TealPrint。所以這裡寫的是「怎麼做出來」，不是宣傳。
> 細節的權威來源：[spec-v1.md](../spec-v1.md)（規格）、[tealprint.md](../tealprint.md)（決策紀錄）。兩者衝突時以 spec 為準；本文件和它們衝突時，請回報。
> 最後更新：2026-10-10。

---

## 1. 目的

TealPrint 是 **Self-Hosting AI Engineering Harness**：讓 AI 在有結構、可以驗證的工程狀態裡施工，而不是靠自然語言和上下文去猜。

- **給誰**：用 AI 開發軟體、但想要絕對掌控 AI 做了什麼的開發者（第一個使用者就是 TealPrint 的作者）。
- **解決什麼**：AI 寫程式時，改了什麼、為什麼、屬於哪個功能、能不能撤回，通常說不清楚。TealPrint 把專案畫成**積木圖**（功能積木），AI 的每個改動都**標記到積木**、被記錄、可以撤回，每個指令都先經過 TealPrint 的允許。
- **Self-hosting**：TealPrint 用自己來開發自己的下一版。

## 2. 範圍

**做**
- 本機的核心服務（Go）＋桌面程式（Wails v3，React + three.js），Windows 優先。
- 一個核心服務管理多個專案；每個專案有自己的事件紀錄。
- 積木圖（立體與平面）、需求 → 提案 → 批准 → 施工 → 確認的流程、內建的 coding agent、施工標記、參數、變動歷史、工程記憶、漂移偵測、工作文檔、自我改建成下一版。
- LLM：Anthropic（官方 Go SDK）、OpenAI、OpenRouter、任何 OpenAI 相容服務；Claude 訂閱經由本機的 Claude Code 代勞。

**不做（v1）**
- 雲端服務、多人協作、帳號系統。
- 作業系統層級的沙箱（列為下一步）。
- 授權與付費（只預留）。

## 3. 原則（每個決定都要符合）

1. **對 agent 的手有絕對的掌控**（方針）：施工者做的每件事，都先經過 TealPrint 允許、在範圍內、被記錄並標記到積木、可以撤回，而且你隨時可以停止。
2. **施工標記是鐵則**：每個實際改動（新增、修改、刪除檔案，以及安裝、卸載等會改變東西的指令）都要標記它屬於哪個積木；同一個改動可以標給多個積木（被多個功能包含）。
3. **積木圖是藍圖，不是竣工圖**：虛線代表還不存在，而且只有虛線代表不存在。存在與否不能宣告，只能由檢查得出：綁定的檔案存在，且標記到它的改動都還在。
4. **專案的一切都歸屬到積木**：沒有虛構的積木，也沒有沒被標記的東西。不屬於功能的東西，放進「設定積木」「文件積木」「工作文檔」「其他檔案（還沒判斷用途）」。
5. **先問答釐清，寫工作文檔，才開始作業**；TealPrint 主要用**問題式問答**（說明 + 選項 + 可以自己輸入）跟使用者互動。
6. **不是使用者決定的變更都是暫定**，要等使用者校正，或依 Policy 靠正回饋轉成確定。
7. **預設先問；agent 可以判斷；依情況種類正回饋學習**。學會之後可以不問，但一定要有提示，而且可以回滾。
8. **事件紀錄是唯一的真相**：只增不改、雜湊鏈相連；所有畫面都是事件的投影。

## 4. 使用流程

1. **加入專案**：選資料夾。TealPrint 檢查是否為 Git repo（施工的快照與撤回都靠 Git，可以一鍵 `git init` 並建立第一次 commit）、偵測測試指令。
2. **工作文檔**：TealPrint 讀專案（檔案清單、README、積木圖）提出 3～6 個問題；回答完，它寫出 `.tealprint/tealprint.md`。**沒有這份文檔就不能施工**（核心強制）。
   - 打開一個沒有主文檔的專案時，TealPrint 先在主文檔的位置寫一份只有專案名稱標題的文檔（狀態 `new`），讓 tig 的文檔鏈從一開始就有起點。
   - 這份標題不算版本，也不算你寫的：「開始問答」照樣出現，問答後寫成第一版。你在問答前自己寫進去的字，才是你的第一版。
   - 寫好過、後來被刪掉的主文檔不會再被寫回來。這件事在 TealPrint 做，不在 tig 的 `Init`：tig 不寫文檔。
3. **積木圖**：AI 掃描程式碼提出積木圖（功能區 → 功能），你批准後建立。之後的漂移偵測會找出沒有歸屬的檔案並自動歸到預設積木。
4. **需求**：在「施工」送出需求（可以附圖、可以鎖定在某個積木）。規劃 AI 對照積木圖寫出提案（ChangeSet）；有歧義就提問題。
5. **批准**：依左上「提問程度」：預設重大才問，不重大的提案自己開始施工（寫明在提案上，可以停止或撤回）；碰到 Focus（你最近一直關注的積木）提高一級。你的回答會調整等級。施工前若發現在 TealPrint 以外的修改，每個積木問一題。
6. **施工**：內建施工者在工作階段裡做事；你可以插話、貼圖、調思考強度與模型、停止。每個指令先經過「施工者的手」的規則。
7. **確認或撤回**：看結果（標記、差異、測試），確認後積木得到新狀態，用到的記憶得到正回饋；不重大的結果先暫定，下一次施工開始時轉成確定。也可以撤回整次施工、單一改動，或回滾單一積木。

## 5. 功能（對應積木圖的功能區）

積木圖的完整內容在 `internal/seed/blueprint.go`；下面是每個功能區的重點。

### 5.1 工程紀錄
- 事件（Event）：`seq`、`id`（UUIDv7）、`type`、`schemaVersion`、`stream`（`domain` 或 `action`）、`actor`、`at`、`payload`、`prevHash`、`hash`。`hash = SHA-256(prevHash 與事件內容)`；兩個 stream 共用一條鏈；驗證會從頭重算。
- Actor：`user`（使用者）、`seed`（TealPrint 自己的積木圖同步）、`tealprint-ai`（TealPrint 的 AI）、`tealprint-agent`（內建施工者）、`claude-code`。user 與 seed 以外的變更都是暫定。
- 儲存：SQLite（modernc，純 Go）放事件；內容雜湊的物件檔放大型內容（差異、快照、圖片、文檔版本）。格式帶版本，遷移前先備份。可以匯出與匯入（匯入逐筆驗證雜湊）。

### 5.2 積木模型
- **節點類型**：Block、Contract、Definition、Decision、Constraint、FutureDirection、Note、Artifact（程式碼路徑）、Request、ChangeSet、Question、Parameter、Document。
- **邊類型**：contains（上下層）、depends_on（依賴，決定層級）、uses_at_runtime、provides、consumes、binds（積木擁有的檔案或資料夾）、shares（共用）、defines、constrains、decided_by、anticipates、about、proposes、affects、asks_about、configures（參數屬於哪個功能）、documents（工作文檔寫到哪些積木）。
- **層級**：沒有依賴的積木是第 0 層，其他 = 1 + 依賴中最高的層級。
- **狀態**：最底層的功能是 `constructed`（存在）或 `planned`（虛線）；有內部功能的積木由內部推出（全部存在 → 存在；全部虛線 → 虛線；混合 → `partial`），積木自己有程式碼時自己也算一份。
- **投影**：從事件重建目前的圖（`internal/projection`），提供骨架（id、類型、層級、座標、狀態、上層）與細節（屬性、進出的邊）。

### 5.3 變更與確認（Policy）
- 所有寫入都是 Command（CreateNode、UpdateNode、ConfirmNode、RemoveNode、CreateEdge、RemoveEdge），由 engine 檢查預期 revision、類型與 **Guard** 後轉成事件。Guard 規則包括：只有使用者能批准與確認；移除積木要先經過「被其他功能包含的改動」檢查（`removal: checked`）；記憶晉升要達到正回饋門檻（3 次）。
- 確認點與等級：不過問／事後提示／重大才確認／每次確認。「重大」= 出現 🔴、改到 Contract，或影響 5 個以上的積木。
- 學習（`internal/build/learning.go`）：每種情況是工程記憶裡的一則 TealPrint 筆記；你每次選「繼續」就得到一次正回饋，達到門檻變成長期記憶後就不再問，只提示；把筆記標成不對就恢復詢問。目前會學習的情況：施工牽涉積木以外的功能、施工是大幅修改、外部修改。

### 5.4 連線（本機 API）
- 核心只聽 `127.0.0.1:7477`，HTTP + JSON（`/v1`），SSE 即時推送事件（斷線用 `Last-Event-ID` 補抓）。
- 身分：使用者 token 由桌面程式產生、只放在記憶體、透過環境變數 `TEALPRINT_USER_TOKEN` 交給核心，核心讀到後立刻從自己的環境移除。施工者每次施工拿一個專用 token，施工結束就作廢，而且只能用在那個專案。
- 存取等級：AnyClient、UserOnly（只有使用者）、ProjectScoped（施工者 token 必須屬於該專案）、ProjectUserOnly。
- CORS 只允許 Wails 的來源與本機開發伺服器。

### 5.5 漂移偵測
- 比對積木圖與實際程式碼：每個檔案必須剛好被一個積木擁有（binds；共用用 shares）；標成存在的要有程式碼；虛線不應該已經有程式碼；功能區之間的依賴要和 Go 的 import 一致（透過 API 的依賴標 `via`）。
- 掃描範圍：Git 專案以 Git 看得到的檔案為準（追蹤中的，以及沒被 `.gitignore` 排除的新檔案）。
- **標記的改動還在嗎**（`internal/build/presence.go`）：依序重播每個檔案的標記（新增 → 期待這些行；修改 → 期待新增的行、不再期待刪除的行；刪除 → 期待檔案不在），不見的行回報成「積木內部有問題」。
- 沒有歸屬的檔案：程式碼每個資料夾產生一個暫定積木；其他檔案依種類放進預設積木。

### 5.6 施工者的手（方針）
- 指令的三種結果：**一律拒絕**（改變 Git 歷史或狀態、碰 TealPrint 自己的資料、讀環境變數或密鑰、編碼或動態執行的腳本、系統管理、建立連結或目錄連接點、專案以外的路徑）；**問你**（安裝或移除套件、連網路、在指令裡再開 shell、結束程序或改權限、不認得的指令）；**允許並記錄**（讀取；建置、測試、格式化）。一行有多個指令時取最嚴的。
- 權限等級：嚴格／標準（預設）／信任。「允許並且以後不再問」的指令列在專案設定，可以收回。
- 檔案工具只在專案資料夾內，不經過連結，不碰 `.git`。指令在移除密鑰的環境中執行。每個決定都是 `HandGate` 事件。可以隨時停止（取消模型呼叫與指令）。

### 5.7 施工
- **規劃**（`internal/plan`）：LLM 以嚴格的 JSON schema 回答：goal、risk、items（要改的積木、修改程度 small／notable／major、完成後狀態、範圍外的修改很小時填 `minor` 理由）、newBlocks、newDependencies、doneWhen、questions、gaps。引用的積木代號都經過驗證。有問題時提案是 `waiting_answers`，回答後重新規劃。
- **鎖定在積木的需求**：只針對那個積木與它裡面的功能；牽涉其他功能時標「範圍外」。
- **虛線積木的「施工」**：按了就是批准；建議過時或有問題先問答；牽涉其他功能先問（或 AI 判斷很小時只提示）；大幅修改或高風險時先只完成這個積木，超出的部分變成虛線積木，施工後問要不要保留。
- **施工**（`internal/build`）：施工前快照 → 交給施工者 → 比對施工後的變化 → 歸屬到積木 → Contract 與漂移偵測 → 名詞類漂移（只看這次的 diff）→ 測試 → 結果（暫定）。可以撤回整次施工（還原這次改到的檔案）或單一改動。
- **TealPrint 自己的快照**（`internal/build/snapshot.go`）：不需要 Git。內容定址的物件與樹物件，相同內容只存一次；省得夠多才壓縮；沒變的檔案依大小與修改時間不重讀。Git 專案確認後的施工可以「輸出成 commit」（只提交那次施工的檔案，一次施工只輸出一次）。
- **Contract**（`internal/build/contract.go`、`internal/drift/contract.go`）：被其他積木 import 的 Go 套件自動成為暫定 Contract（提供者、使用者），規劃者也能提出；暫定的跟著程式碼走，確認後形狀是基準：拿掉或改掉是錯誤，只多了是提醒；改到已確認 Contract 的提案算重大。
- **名詞類漂移**（`internal/build/terms.go`）：每次施工後，把這次的 diff 和名詞表（含別名）交給模型判斷用法是否一致；結果是暫定的發現，可以交給 AI 修正。
- **內建施工者**（`capabilities/builder/agent`）：用「施工」路由的模型，在工作階段裡呼叫工具：`list_files`、`read_file`（讀到圖片時看到圖片本身）、`write_file`、`edit_file`、`delete_file`、`mark`、`search`、`run_command`（目的分成檢查或改變）、`declare_parameter`、`doc_mismatch`（標記功能還不符合工作文檔）、`ask_user`、`finish`，以及 MCP 連回核心的工具：`get_task_context`、`list_blocks`、`get_definitions`、`raise_blueprint_gap`、`raise_decision_required`、`propose_definition`、`add_note`、`report_progress`。改檔沒標記會被拒絕；指令造成的檔案變化要補標，否則不能結束。
- **積木對話**（`internal/chat`）：以積木為對象的對話分頁；每一則帶入積木的施工標記、標籤與文檔；模型只能讀專案，要改動時提出鎖定在積木的需求，等你送出後照一般流程。
- **工作階段**：對話欄顯示需求、提案、施工者說的話（Markdown）、每個工具動作與結果、圖片、標記、指令判定、進度。可以插話（`UserSaid`）、調整思考強度與模型（`SessionTuned`）、`/` 指令選單、用量（`LLMUsage`，依價格表估計花費）、停止。
- **外部修改**（`internal/build/external.go`）：TealPrint 每次改動檔案後，基準只前進它動過的檔案；施工前比對基準，在 TealPrint 以外的修改（含新增、含中間的 commit）每個積木問一題：記成「外部修改」差異（可以單獨回滾）或回滾。
- **改動的 CRUD**：在積木上直接下指示（Create）；積木細節列出所有標記（Read）；改標籤或請 AI 修改（Update）；撤回單一改動（Delete，之後的施工也改過同一個檔案或被其他功能包含時先問）。
- **參數**（`internal/params`）：功能裡可調整的值（顏色、數值、開關、選項、文字）是 Parameter 節點，對應到檔案裡剛好一行的模板（`{{value}}`）；改參數直接改程式碼並記成你的標記。
- **工作文檔**（`internal/docs`）：見 4.2；需求問答後另外寫需求工作文檔到 `.tealprint/work/`。積木文檔在 `.tealprint/blocks/`：積木編輯器的「比對文檔」把積木文檔、其他文檔裡關於它的段落、程式碼和這份總文檔對照（一次模型呼叫），沒有積木文檔時先寫一份；結果是暫定的「不符文檔」標記。

### 5.8 工程記憶
- Note（AI 筆記，暫定）→ 正回饋 → 長期記憶；Decision、Constraint、FutureDirection。每次確認施工，施工 context 用到的記憶各得一次正回饋；達到門檻且沒有異議就晉升（影響很多積木的事實改成問題）。標成不對就重置並停止使用。
- **提醒**（`internal/memory/reminders.go`）：打開積木、對它送需求、提案碰到它時，列出掛在它、它的功能區或整個專案的未來方向：Review 打開記憶、Accept 確認成長期記憶、Ignore 這個積木不再提醒（一筆動作，不會順便確認）。

### 5.9 AI 模型與檢索
- **檢索**（`internal/search`、`capabilities/search/fts`）：SQLite FTS5（trigram，兩個字的詞用子字串），索引積木、名詞、記憶、施工標記、工作文檔與程式碼，依版本增量更新；規劃帶入和需求相關的內容，積木對話帶入相關的名詞、記憶、標記、文件與程式碼；名詞的別名一起展開。命令選單輸入 `%` 全文檢索。
- LLM Gateway（`internal/llm`）：一個介面接任何服務；依任務路由（plan、build…）；預設清單可以直接貼 API key（key 用 Windows DPAPI 加密，不寫進紀錄、不回傳給客戶端）。Anthropic：串流、工具、圖片、prompt caching（系統提示與自動快取）。OpenAI 相容：工具、圖片、`api.openai.com` 用 `max_completion_tokens`。失敗會分類（沒額度、key 錯誤…）。
- **Claude 訂閱經由 Claude Code 代勞**（`capabilities/llm/claudecode`）：key 欄位貼訂閱 token（`claude setup-token`，`sk-ant-oat…`）或選「用本機 Claude Code 的登入」就平替，所有工作改由 `claude -p` 完成。模型照你選的：模型選單給這項工作選了模型（路由、施工中調的模型、或這個服務設定的模型），就用 `--model` 交給 Claude Code，問答、規劃、對話、內建施工者和 Claude Code 施工者都一樣；沒有選才用 Claude Code 自己設定裡的預設，TealPrint 不替你挑（2026-11-22：以前閘道把選的模型丟掉，實際一直跑 Claude Code 自己的預設）。Claude Code 的內建工具關閉，呼叫端的工具經 MCP 交回 TealPrint 照原本的規則執行（和施工者一樣受管）。花費標成訂閱。
- **AI 對話紀錄**（`internal/convo`）：每個積木一個 Claude Code 對話、專案一個；接續時帶入積木新的施工標記與已確認的施工，專案對話帶入積木對話的摘要；每一輪是 `AIConversation` 事件，在積木編輯器與施工流程看得到，也能在 Claude Code 的 `/resume` 接續。

### 5.9.1 常駐與結束
- 關掉桌面程式不直接結束核心（換版本除外）；核心看桌面程式都關了而且沒有施工才結束。設定「關閉視窗之後」可以改成常駐：核心留在系統匣（點一下打開、右鍵打開或結束），沒有視窗時通知施工完成等你確認、失敗或停下。核心在跑時再開桌面程式，是請核心開視窗，token 不經過磁碟。

### 5.10 自我託管
- 核心啟動時把 TealPrint 自己的積木圖同步到最新（保留使用者的手動設定）。
- 穩定版從自己的原始碼建置下一版到另一個資料夾，新版先以 `-check` 驗證能讀所有專案；你選擇才切換，新版沒正常啟動就回到原本的版本。

### 5.11 桌面程式（介面）
- 工作台參考 VS Code：標題列與命令中心（Ctrl+P 開積木、Ctrl+Shift+P 命令選單）、活動列（積木、施工、工程記憶、專案、主題、設定）、側邊欄（積木樹像檔案總管，狀態像 Git 裝飾）、編輯器分頁（可拖拉、可分割，最多 4 群；積木圖預設在第一群，積木屬性開在右邊較窄的群組）、底部面板（問題、暫定、輸出、用量）、狀態列（施工中變橘色）。深色與淺色主題。
- 立體積木圖：玻璃積木、線條表示狀態（虛線 = 不存在、半透明 = 暫定）、拖拉擺放（手動位置不會被版面移動）、施工中發光與順時鐘進度環；換分頁時保留鏡頭。點兩下打開積木看內部（自相似，2 層；打開時才向核心載入細節）。三種線的檢視：依賴（電流）；同批次（紫色，依需求或依每一則訊息；批次的積木聚到上方同一個平面）；不符文檔（橘色，其他功能變成灰色半透明，列出理由）。 等批准與施工中的積木線條用修改程度的顏色（🔵 小幅、🟡 明顯、🔴 重構或高風險，取最高）；位置改變時平滑移過去；指到積木時顯示摘要（說明、提供的 Contract、版本）。按需繪製，光暈只用線條，版面在 Web Worker 計算；細節依（積木, Revision, 線）快取，Focus 和鄰居預先載入。
- **暫定清單**（底部面板）：所有暫定的積木、Contract、名詞與線，逐項確認、修改（打開它所在的地方）或回滾（新的移除，改過的回到上次確認的內容）。確認節點時一起確認它和已確定節點之間的線。
- 積木編輯器：概覽、讓 AI 施作（鎖定在這個積木）、虛線積木的「施工」、內部功能、依賴、參數頁、像 git graph 的變動歷史、施工標記、危險區域（移除積木）。
- 工作文檔分頁：閱讀、修改、所有版本。

### 5.12 按鍵與服務
- 規劃者不能執行任何東西，施工者的指令有時間上限，所以「開服務給我測試」不經過 AI：AI 在回覆裡留文字按鍵，使用者按了，由 TealPrint 程式自己執行與管理（`internal/verify`、`internal/flowapi/actions.go`）。
- **按鍵**：Markdown 裡語言為 `tealprint` 的圍欄區塊，欄位有 `kind`（service／command／app／open／steps）、`title`、`command`、`open`、`dir`、`where`、`step`。別的工具看到的是可讀的文字。按鍵一律顯示完整指令，沒按不會執行，還沒寫完的圍欄只是文字；執行的就是畫面上顯示的。
- **留存**：按過才留到 `.tealprint/actions.md`（側欄的「按鍵」），可以再按，也可以直接改；它不是設計，tig 不標記，手改不會問要不要施工。AI 提到但沒被按的，只留在那次對話。
- **權限**：每次按都過手的規則：拒絕的不執行並記錄、要問的就地問、允許的才執行；換了埠的指令重新判定。施工者與 AI 的 token 不能按。
- **管理**：啟動、狀態、輸出、停止、重新啟動。核心結束時一起停止（正常關閉與桌面程式被強制結束都一樣；常駐模式關視窗不算結束，核心與服務都還在）；當掉不自己重新啟動，顯示失敗與最後一行，可以變成修正需求。入口：驗證頁（5.13）、命令選單的「開啟驗證」、面板搜尋、狀態列的「執行中 N」，需求框打到已留存的按鍵時也會直接出現。所有按鍵按下去都跳到驗證頁；「在瀏覽器打開」一律保留成連結。
- **埠被占用**：先問，並顯示是誰占用（名稱、PID）：換掉（按了才停，TealPrint 自己與系統程式不能換，目前只有 Windows）、另外指定、之後不需詢問直接找空的埠（每個專案一個設定，可在驗證頁取消）。另一個埠靠改寫指令裡的埠號並加環境變數 `PORT`；指令裡沒寫埠號時明講。施工驗證的服務走同一條路。

### 5.13 驗證頁：看專案的成果
- 不管專案做的是什麼、是誰提出的，要看成果都在這一頁。「服務與按鍵」頁已併入：啟動、停止、輸出、留下的按鍵、埠的設定都在這裡。
- **一個接口**：頁面只認得結果長什麼樣子。`workbench/verifyview.ts` 的 `viewsOf`（純函式）算出某一項現在有哪些檢視：網頁 `web`、檔案 `file`（Markdown、文字、圖片、PDF、HTML）、輸出 `output`、視窗 `window`、主控台 `console`；`workbench/Results.tsx` 負責畫。要支援新的結果只加一種檢視，其他地方不改。
- **四種來源**：`GET verifications` 回傳的階段帶 `source`：`changeSet`（施工留下的）、`request`（回覆裡的按鍵，以及在這裡提出、還沒有東西可按的）、`kept`（`actions.md` 留下的）、`live`（其他正在跑的）。順序是正在跑的、留下的，再來是施工與需求由新到舊。按鍵的 ID 由內容算出，所以文檔、回覆、這一頁是同一次執行。
- **提出驗證**：頁面上有提出驗證的框，也可以在需求框直接講；不寫內容就由 AI 找出怎麼驗證。回覆後自動跳到這一頁並定位到那幾項，指令還是要按過才執行。這裡提出的需求帶 `verify`，頁面會說它的下落：AI 正在找（可看進度、取消）、失敗（可再試一次）、只有回覆沒有按鍵、AI 要先問你（回答問題）、AI 認為要先施工（到施工看）。
- **積木**：每個積木（含積木圖上的標籤）都有「驗證」連結，打開只列這個積木的，可以取消篩選看全部；在篩選中提出的需求鎖定這個積木。跳到篩選範圍內的東西時篩選留著，其他情況解除。
- **檢視的規則**：網頁等位址有回應才嵌入，太早載入會停在錯誤頁，重新啟動時重新載入。指令跑完列出它新產生的檔案（略過隱藏資料夾與 `node_modules`、`vendor` 等）。桌面程式的畫面不放進頁面，只給文字連結：沒在跑是「開啟」，在跑是「切到它的視窗」（目前只有 Windows）。輸出逐行解碼，不是 UTF-8 的行照主控台字碼頁轉換（繁中 Windows 的指令輸出是 Big5）。
- **安全**：網頁只有按過才載入。嵌入的網頁放在 `sandbox` 裡，不能把 TealPrint 導走；TealPrint 自己的來源不嵌；對方以 `X-Frame-Options` 或 CSP 拒絕嵌入時明講並給「在瀏覽器打開」。專案的 HTML 檔只給 `allow-scripts`，讀不到 TealPrint 的 token。`results/file` 只有使用者的 token 能用，不出專案資料夾，檔案型別由檔名決定。

### 5.14 排錯
- **通用一套**：會失敗的地方（按鍵與驗證、需求呼叫 AI、施工、tig、呼叫 AI 的設定）都用同一個「排錯」按鍵與同一種報告（`internal/diagnose`）。報告逐項說查了什麼、看到什麼、原因、可以怎麼修；最糟的排最前面，可以「複製報告」。新的地方只加檢查，報告、畫面、修法的按法都不變。
- **時機**：「排錯」一直按得到，按了才查，不會自己跑；一開始不亮，有東西可查時才亮（按過按鍵、判定過結果、需求呼叫 AI 失敗、施工失敗或驗證沒過、tig 有問題、AI 測試失敗）。亮不亮由 `workbench/troubleview.ts` 的 `troubleLit`（純函式）決定。命令選單有「排錯：呼叫 AI」「排錯：tig」「排錯：按鍵與驗證」。
- **按了才改**：查的時候不改任何東西。每個修法先寫出按下去會改什麼；核心只套用它剛給過的報告裡的修法（30 分鐘內，`TroubleFixed` 記下來）。改寫按鍵寫回 `actions.md` 原來的位置（沒留存的就留存），停掉舊的，再照平常的路按新的一次（手的規則、埠照常問）；被取代的舊按鍵直接從驗證頁移除（文檔裡換掉；施工驗證標 `replacedBy`，回覆裡的按鍵記進需求的 `replaced`）；停止占用埠的程式先確認還是同一個 PID 與名稱；登入、到某處看、再送一次、複製安裝指令在畫面上做；原因不確定的只給「交給 AI 修」：把報告當成需求送出，AI 看過程式提出怎麼改，核准才改。
- **按鍵查什麼**：執行的情形（多快結束、結束碼）、AI 對失敗輸出的判讀、指令在這個 shell 的寫法（Windows 的 cmd 不認「名稱=值 指令」、`export`、`$名稱`、單引號、`./` 開頭，`set 名稱=值 &&` 會把空白算進值；看得出正確寫法時給改寫）、找不到的程式、輸出裡的錯誤（找不到程式、埠被占用、編譯錯誤、缺套件、npm、當掉、權限、路徑；記錄的時間不算埠）、程式實際在聽的埠和按鍵寫的埠（Windows 讀程式和它啟動的程式在聽的埠；其他系統讀輸出）、位址有沒有回應（拒絕、逾時、404 時再問首頁、5xx、要登入）、是不是別的程式在回應、能不能嵌入。占用埠的是 TealPrint 自己在跑的，修法是停掉那一顆；是別的程式，照「換掉」的規則。
- **AI 查什麼**：用哪個服務、本機程式（Claude Code、Codex、Gemini CLI）裝了沒與版本、登入了沒（和 API key 無關的話直接講）、訂閱 token 與 API key 存了沒（不顯示）、連不連得到那個主機，以及這個專案最近一次呼叫 AI 的結果。不送東西給 AI，不花錢。Claude Code 的登入失敗回 `not_logged_in`，不再說成 API key 無效。
- **模型不被接受**（2026-11-22）：Claude Code 說「issue with the selected model (X)」時，需求的報告和 AI 的報告都說出模型 X，並說它從哪裡來：是 Claude Code 自己設定（`~/.claude/settings.json`，或 `CLAUDE_CONFIG_DIR`）裡的模型（模型選單沒有替這項工作選模型），還是模型選單選的、以 `--model` 交給它的。設定檔只讀 `model` 這一欄。
  - 修法有兩個，都在畫面上做：「複製更新指令」（`npm install -g @anthropic-ai/claude-code@latest`，只複製，不執行），和「到模型選單選模型」（打開狀態列的模型選單並搜尋 Claude Code）。
  - 「開始施工前」的問答失敗時，下面用同一行錯誤顯示中文、「詳細」和「排錯」。
- **預防**：規劃者讀不到程式，所以提示裡給「執行環境」（作業系統、按鍵用 `cmd /C` 或 `sh -c`、cmd 的寫法），「專案的啟動線索」先列程式裡說它在哪裡聽的那一段（例如 `getenv("CHATBOSS_ADDR", ":3664")`）與它讀的環境變數名稱。只給那一段運算式，不給整個檔案；`.env`、名稱像祕密的檔案與變數、測試、`node_modules`、`vendor` 不讀。

### 5.15 畫面的更新與回饋（2026-11-20）
- **依事件更新**：事件種類對應到要更新的資料（`workbench/changes.ts`：blocks、flow、docs、tig、files、buttons、hands、usage、setup、chat、memory），畫面只重抓跟它有關的；節點事件看節點的種類。不認得的事件一律全部更新。`changes.test.ts` 掃 Go 原始碼，有事件種類沒對應就失敗。
- **打開不載兩次**：事件串流裡、第一次骨架的序號以前的事件只記進輸出，不觸發重抓。同一刻（同一次畫面的 effect）要的同一個 GET 只發一次（`api/client.ts`）。
- **外部修改**：核心不監看檔案；TealPrint 視窗重新拿到焦點時（最多每 2 秒一次）更新文檔、檔案與 tig。
- **回應瘦身**：`GET docs` 不帶全文，`?content=1` 才帶；一份文檔用 `GET docs/{id}`。`tig/relations` 不再帶文檔全文。
- **錯誤說中文**（`workbench/errors.ts`）：已知的錯誤翻成一句中文，原文收在「詳細」，可複製；呼叫 AI 的錯誤旁邊接「排錯」。畫面程式不直接顯示 `String(e)`（`errors.test.ts` 檢查）。
- **同一顆按鍵**：同標題、同種類的按鍵只列一顆（在跑的那顆，否則最新的），其他收在「之前的寫法（N）」。
- **長說明收成圖示**（`workbench/Facts.tsx`）：驗證項目只留標題、狀態和動作；要看什麼、位址、指令、互動、原理各是一個圖示，指著看摘要，點了展開。頁首說明收在標題旁的 ⓘ。
- **動作的回饋**（`workbench/useAction.ts`、`noticestore.ts`、`Notices.tsx`）：按下去馬上變成「處理中」並不能重按；完成時按鈕出現勾號、那一列閃一下；右下角說做了什麼（4 秒，可復原的 8 秒，錯誤留到關掉）。移除按鍵、新增按鍵附「復原」。

## 6. 架構

```
桌面程式（Wails v3）── 啟動並擁有 ──> 核心服務（tealprint-core.exe）
  React 19 + three.js（R3F）           Go：HTTP/JSON + SSE + MCP（127.0.0.1:7477）
        │  唯一的 API client                   │
        └──────────── HTTP ────────────────────┘
                                               ├─ engine（Command → Guard → Event）
                                               ├─ events（雜湊鏈日誌）→ store（SQLite + 物件）
                                               ├─ projection（圖）← graph / types
                                               ├─ plan / build / docs / drift / memory / policy / hands / params
                                               └─ capabilities：llm、builder、resolver、store、secret
```

| 套件 | 職責 |
|---|---|
| `cmd/tealprint-core` | 組裝核心：專案管理、API、LLM Gateway、施工者、MCP；`-check`、`-repo`（自我託管） |
| `internal/events` | 事件、Draft、Log 介面、雜湊 |
| `internal/engine` | Command 轉事件的唯一寫入路徑；Guard；暫定與確認 |
| `internal/projection`、`internal/graph`、`internal/types` | 圖的投影、狀態推導、類型註冊 |
| `internal/api` | HTTP 伺服器、身分與存取等級、骨架、摘要、細節、SSE、匯出匯入 |
| `internal/flowapi` | 需求、提案、問題、施工、標記、參數、記憶、名詞表、提醒、檢索、暫定清單、工作文檔的 API |
| `internal/projectapi` | 專案設定、Git 初始化、移除 |
| `internal/plan` | 規劃：Request → ChangeSet |
| `internal/build` | 施工、自己的快照、標記、撤回、外部修改、預設積木、學習、Contract、名詞類漂移、暫定的校正 |
| `internal/docs` | 工作文檔 |
| `internal/drift` | 漂移檢查（純函式）、檔案種類、Contract 形狀比對 |
| `internal/hands` | 施工者的手的規則 |
| `internal/policy` | Guard、確認點、重大的定義 |
| `internal/memory` | 記憶與正回饋、提醒 |
| `internal/search` | 檢索：要索引什麼、增量同步、名詞別名展開 |
| `internal/resident` | 核心何時結束、常駐設定、請核心開視窗 |
| `internal/params` | 參數的讀寫 |
| `internal/llm`、`internal/aiconfig` | LLM Gateway 與設定 API |
| `capabilities/llm/claudecode` | 訂閱經由 Claude Code 代勞（工具經 MCP 交回 TealPrint） |
| `internal/convo` | AI 對話紀錄：每個積木與專案各一個對話，帶入變化 |
| `internal/mcpserver` | 施工者用的 MCP 工具 |
| `internal/seed` | TealPrint 自己的積木圖 |
| `internal/versions` | 下一版的建置、檢查、切換 |
| `capabilities/*` | 可替換的實作：anthropic、openaicompat、agent、claudecode、gocode、sqlite、dpapi、fts（檢索）、win32（系統匣） |
| `desktop` | Wails 殼：啟動核心、交 token、選資料夾、重新啟動 |
| `desktop/frontend/src` | 介面：`App.tsx`（工作台）、`workbench/`、`view3d/`、各面板 |

**技術與版本**：Go 1.27；`anthropic-sdk-go` v1.78.0；`modelcontextprotocol/go-sdk` v1.8.0；`wails/v3` v3.0.0-beta.28；`modernc.org/sqlite` v1.60.1；React 19.3；three.js 0.186（@react-three/fiber 9、drei 10）；Vite。

## 7. 資料與介面

### 7.1 主要的事件類型
- domain：節點與邊的建立、更新、確認、移除。
- action：`ToolActionRecorded`（工具動作與結果）、`BuildProgress`、`BuilderReported`、`HandGate`、`ChangeMarked`（施工標記：blocks、op、path、command、label、detail 物件、preview、external、snapshot）、`ChangeLabeled`、`ChangeReverted`、`UserSaid`、`SessionTuned`、`LLMCalled`、`LLMUsage`（訂閱的標 `billing`）、`AIConversation`（Claude Code 對話的一輪）、`BaselineTaken`（外部修改的基準）、`DocumentWritten`（工作文檔的版本）、`ActionStarted`／`ActionStopped`／`ActionEnded`（按鍵與服務）、`PortReplaced`（換掉占用埠的程式）、`TroubleFixed`（按了排錯報告裡的修法：哪一份報告、哪個修法、它說會改什麼）。

### 7.2 HTTP API（全部在 `/v1`）
- 專案：`GET/POST /projects`、`PATCH/DELETE /projects/{pid}`、`GET /projects/{pid}/setup`、`POST /projects/{pid}/git`。
- 圖：`GET skeleton`、`GET nodes/{id}`、`GET types`、`POST commands`、`GET stream`（SSE）、`GET verify`、`GET drift`、`POST drift/adopt`、`GET export`、`POST import`、`POST clients`。
- 流程：`POST requests`（`scope` 鎖定積木、`build` = 從積木按施工、`images`、`verify` = 從驗證頁提出）、`GET flow`、`POST changesets/{id}/approve|reject|confirm|undo|replan|stop|messages`、`PUT changesets/{id}/session`、`GET changesets/{id}/usage`、`GET usage`、`POST questions/{id}/answer`、`GET actions`。
- 積木：`GET blocks/{id}/marks|history|parameters|removal`、`POST blocks/{id}/parameters|remove|resolve`。
- 標記：`POST marks/{seq}/blocks|label|revert`、`GET marks/{seq}/revert`。
- 參數：`PUT/DELETE parameters/{id}`。
- 記憶與 Policy：`GET/POST memory`、`POST memory/{id}/object`、`GET policy`。
- 工作文檔：`GET docs`（不帶全文，`?content=1` 才帶）、`GET docs/{id}`（全文與磁碟上的檔案）、`POST docs/project/ask`、`POST docs/{id}/write`、`PUT docs/{id}`、`GET docs/{id}/versions`。
- 按鍵與服務：`GET/POST buttons`、`POST buttons/status|run|remove`、`GET buttons/{id}/run`、`POST buttons/{id}/stop|focus`。
- 驗證頁：`GET verifications`、`POST verifications/{id}/focus`（切到它的視窗）、`POST frame`（這個位址肯不肯被嵌入）、`GET results/file?path=&verification=`（專案裡的檔案）。
- 排錯：`POST diagnose`（`kind` 是 button／request／build／tig／ai，`id`；只查不改）、`POST diagnose/fix`（`kind`、`id`、`fix`：剛給過的報告裡的修法，核心只做 edit／stop／holder）；不屬於專案的 `POST /diagnose/ai`。
- 物件：`GET objects/{hash}`。
- 設定：`GET /settings/llm`、`PUT /settings/llm/default|preset|routes/{task}|providers/{name}`、`DELETE providers/{name}`、`POST providers/{name}/test`。
- 版本：`GET /versions`、`POST /versions/build`、`PUT /versions/current`。
- MCP：`/projects/{pid}/mcp`（施工者 token）。

### 7.3 檔案與資料夾
- 使用者資料：`%AppData%/TealPrint`（專案清單、設定、每個專案的事件資料庫與物件）。
- 專案裡：`.tealprint/tealprint.md`（專案總文檔，以前叫 project.md）、`.tealprint/work/*.md`（需求工作文檔）、`.tealprint/actions.md`（留下的按鍵）。

## 8. 限制與決策

- 只聽本機；key 不進紀錄、不回傳；施工者沒有密鑰。
- 施工者不能動 Git 歷史；TealPrint 自己也不 commit（除非使用者要求）。
- 被允許的指令仍以使用者的 Windows 帳號執行（限制）；完全隔離要靠作業系統沙箱（下一步）。
- Claude Code 施工者（在專案設定選用）受同一套規則管理：每個工具呼叫都先透過 hook 交給 TealPrint 判定（連不到就拒絕），只能動專案內的檔案，要用 `mark` 標記改動才能結束，指令沒有密鑰，停止時連子程序一起結束。
- 確認點的等級能放寬，是因為單一積木回滾存在（安全網）；回滾本身一定每次問，碰到 Focus 的改動提高一級。
- 決策的完整來由：tealprint.md 第 9～15 節。

## 9. 怎樣算完成

- `go test ./...` 全部通過（包含：儲存的合約測試、**積木圖涵蓋檢查**：TealPrint 的每個檔案剛好一個積木擁有、每個 spec 功能章節都有積木、依賴和 import 一致）。
- `cd desktop/frontend && npm test`（編輯器分組的規則）與 `npx tsc --noEmit` 通過；`npm run build` 成功。
- 建置：`go build -o bin/tealprint-core.exe ./cmd/tealprint-core`；`cd desktop && go build -ldflags "-H windowsgui" -o ../bin/tealprint-desktop.exe .`。
- 端到端：用模擬的 OpenAI 相容模型跑完整施工（需求附圖 → 鎖定提案 → 批准 → 施工者提問 → 插話與調整算力 → 回答 → 寫檔與標記 → git push 被拒 → 完成 → 確認 → 積木變成存在）。

## 10. 目前狀態

**已經存在**：上面第 5 節描述的功能。

**還不符合這份文檔**（積木上的「不符文檔」標記，目前由 Claude 判斷）：目前沒有。

**還不存在（積木圖上的虛線）**
- 授權與功能開關；Windows 安裝檔；Revision 與逐段歸屬；拆分與合併的血統；作業系統層級的隔離；Phase 與 Delivery。

**還缺的部分（功能裡的虛線子積木）**
- 立體積木圖：修改程度的色碼刻度可以設定；效能模式。
- 漸進載入：大型骨架在 Web Worker 解析、大量更新分批套用、摘要的測試數量（等 TestRun）。
- 檢索：圖查詢縮小候選、LLM 小範圍判斷。
- Focus：分數存在投影裡、淡出速度由記憶調整。
- 工作文檔：文檔的段落對應到積木。
- 確認機制：排程判斷與背景工作接上等級（等那兩個功能存在）。
- 其他：見積木圖各功能的虛線子積木。

## 11. 未決問題

- 同一個檔案裡不同段落屬於不同積木時（逐段歸屬），標記與「已施工」檢查怎麼細到段落。
- 真實模型的端到端驗證：等 Anthropic API 額度後執行；或經由 Claude Code 用你的訂閱（要你同意）。
