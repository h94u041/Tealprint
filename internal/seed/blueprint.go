package seed

import (
	"tealprint/capabilities/resolver/gocode"
)

// TealPrint's own blueprint. Blocks are features — what TealPrint does for the
// user — never code package names. Top-level areas contain leaf features bound
// to the code that implements them.
//
// Statuses are never declared (spec 9): a feature with code (binds or shares)
// exists, one without is dashed, and what it still lacks (todo) are dashed
// blocks inside it, which makes it partial.
//
// Every leaf names the spec-v1.md sections it implements. The seed tests check
// that every functional spec section is covered, that every source file is
// owned by exactly one leaf, and that dependencies match the code's imports.

type leaf struct {
	key, name, description string
	spec                   []string
	todo                   []string // parts still to build: dashed blocks inside the feature
	mismatch               string   // how it does not conform to the project document yet (Claude's judgment for now)
	binds                  []string // code owned by this feature
	shares                 []string // code also used by this feature but owned elsewhere
}

type dep struct {
	to  string
	via string // non-empty when the dependency is through the API, not a code import
}

type area struct {
	key, name, description string
	deps                   []dep
	leaves                 []leaf
}

func on(keys ...string) []dep {
	out := make([]dep, len(keys))
	for i, k := range keys {
		out[i] = dep{to: k}
	}
	return out
}

var areas = []area{
	{key: "record", name: "工程紀錄", description: "所有變更都記成不可竄改的事件，可以追溯、可以重建",
		leaves: []leaf{
			{key: "log", name: "事件日誌與雜湊鏈", description: "兩層事件、只增不改，竄改可以被偵測", spec: []string{"4.4"}, binds: []string{"internal/events"}},
			{key: "ids", name: "全域唯一 ID", description: "UUIDv7，依時間排序", spec: []string{"4.5"}, binds: []string{"internal/ids"}},
			{key: "storage", name: "儲存與格式遷移", description: "SQLite 與內容雜湊物件檔；格式帶版本，遷移前先備份", spec: []string{"4.6"}, binds: []string{"internal/store", "capabilities/store"}},
			{key: "portable", name: "匯出與匯入", description: "完整匯出事件，匯入時逐筆驗證雜湊", spec: []string{"4.6"}, binds: []string{"internal/portable"}},
			{key: "actions", name: "施工動作串流", description: "記下施工者的每個工具呼叫、檔案寫入、指令判定與進度（action 串流，和 domain 共用雜湊鏈）", spec: []string{"4.4"},
				shares: []string{"internal/build"}},
		}},
	{key: "model", name: "積木模型", description: "積木、Contract、名詞與它們之間的關係", deps: on("record"),
		leaves: []leaf{
			{key: "types", name: "類型註冊表", description: "節點與邊的類型是資料，可以註冊、帶版本", spec: []string{"4.1", "4.2"}, binds: []string{"internal/types"}},
			{key: "graph", name: "有類型的圖與層級", description: "依賴層級：越核心越底層；功能區的狀態由內部功能推導", spec: []string{"4.1", "13.1"}, binds: []string{"internal/graph"}},
			{key: "projection", name: "投影與骨架", description: "從事件重建目前狀態；提供骨架與細節", spec: []string{"2", "13.3"}, binds: []string{"internal/projection"}},
			{key: "flow", name: "流程物件", description: "Request、ChangeSet、Question 已經是圖裡的節點類型", spec: []string{"4.3"},
				todo: []string{"Phase、Delivery、Task、Revision、TestRun"}, shares: []string{"internal/types"}},
			{key: "definitions", name: "名詞表", description: "名詞是圖裡的節點，規劃時會參考；施工者用到未定義的名詞要先提案（MCP propose_definition）", spec: []string{"0", "10"},
				todo: []string{"名詞的別名"}, shares: []string{"internal/plan", "internal/mcpserver"}},
		}},
	{key: "extend", name: "擴充機制", description: "可替換的模組與合約測試，體驗之後可以換做法", deps: on("record"),
		leaves: []leaf{
			{key: "registry", name: "模組註冊與切換", description: "同一種能力可以裝多個實作，切換記成事件", spec: []string{"3.4"},
				todo: []string{"核心依切換結果實際改用該實作"}, binds: []string{"internal/capability"}},
			{key: "contracts", name: "合約測試", description: "新實作必須先通過同一套測試才能啟用", spec: []string{"3.4"},
				todo: []string{"通用的合約測試框架（目前只有儲存的合約）"}, binds: []string{"contracts"}},
			{key: "license", name: "授權與功能開關", description: "試用、購買與訂閱（v1 只預留）", spec: []string{"15"}},
		}},
	{key: "change", name: "變更與確認", description: "依 Policy 決定要不要問你，再寫入；誰能決定什麼由規則保證", deps: on("record", "model", "extend"),
		leaves: []leaf{
			{key: "write", name: "寫入與版本檢查", description: "唯一的寫入路徑；命令帶預期版本，過時就拒絕", spec: []string{"3.2", "4.5"}, binds: []string{"internal/engine"}},
			{key: "provisional", name: "暫定狀態與確認", description: "不是你做的變更都是暫定，只有你能確認；記憶可以靠正回饋轉成確定", spec: []string{"5.5"},
				todo: []string{"介面上逐項校正暫定的積木"}, shares: []string{"internal/engine", "internal/projection"}},
			{key: "impact", name: "影響分析與修改程度", description: "沿著依賴算出間接受影響的功能區；修改程度由提案標示", spec: []string{"3.2", "13.1"},
				shares: []string{"internal/graph"}},
			{key: "policy", name: "確認機制", description: "各確認點的等級真的生效：左上「提問程度」四個小圈圈、不重大的提案自己開始（事後提示）、不重大的結果先暫定、碰到 Focus 一定問；你的回答調整等級，設定畫面看得到學習紀錄也能恢復", spec: []string{"5.1", "5.2", "5.3"},
				todo: []string{"其餘確認點接上等級（AI 筆記晉升、工程事實晉升、排程判斷、自動重試）"}, binds: []string{"internal/policy"}, shares: []string{"internal/build", "internal/flowapi"}},
			{key: "focus", name: "Focus", description: "你目前關注的積木：剛施工完的，加上你指定過的（鎖定到積木的需求、在積木上按施工），只算最近 5 次；碰到 Focus 的提案一定問你；立體圖與檔案總管淡淡地發光", spec: []string{"5.4"},
				todo: []string{"手動設定的東西進入 Focus 且不淡出", "Focus 分數與衰減"}, shares: []string{"internal/build"}},
		}},
	{key: "connect", name: "連線", description: "所有客戶端都透過同一套本機 API 連到核心，各有身分", deps: on("record", "model", "change", "build", "memory", "ai", "chat"),
		leaves: []leaf{
			{key: "api", name: "本機 API 與身分", description: "只聽本機；每個客戶端有自己的 token，施工者不能確認", spec: []string{"3.1", "12"}, binds: []string{"internal/api"}},
			{key: "stream", name: "即時推送", description: "SSE 推送新事件，斷線自動補抓", spec: []string{"12"}, shares: []string{"internal/api"}},
			{key: "mcp", name: "MCP 端點", description: "施工者查詢積木圖、提出 Blueprint Gap 與 Decision Required；施工 token 只能碰被指派的專案", spec: []string{"12", "7"},
				binds: []string{"internal/mcpserver"}},
			{key: "flow", name: "需求與施工的 API", description: "需求、提案、回答、批准、確認、撤回、記憶與 Policy", spec: []string{"7"},
				binds: []string{"internal/flowapi"}},
			{key: "settings", name: "模型與 key 設定", description: "只有使用者能設定 provider、key、預設與各任務的模型，並測試 key", spec: []string{"11"},
				binds: []string{"internal/aiconfig"}},
		}},
	{key: "drift", name: "漂移偵測", description: "找出圖紙和實際程式碼對不上的地方", deps: on("model"),
		leaves: []leaf{
			{key: "structure", name: "結構比對", description: "歸屬、缺塊、多出來的程式碼、依賴是否一致", spec: []string{"9"}, binds: []string{"internal/drift", "capabilities/resolver"}},
			{key: "contract", name: "Contract 形狀比對", description: "Contract 被偷改時發現", spec: []string{"9"}},
			{key: "terms", name: "名詞類漂移", description: "LLM 輔助判斷名詞不一致，結果是暫定", spec: []string{"9"}},
			{key: "handling", name: "漂移處理", description: "多出來的程式碼產生暫定積木，繼續施工就轉成確定；缺塊顯示 ⚠ 與問題式視窗，可保留、歸併、標成只有圖紙、指定程式碼或交給 AI", spec: []string{"9"},
				todo:   []string{"碰到 Focus 或手動設定的多出來部分改用問題確認", "偵測外部修改時自動執行"},
				shares: []string{"internal/build"}, binds: []string{"desktop/frontend/src/ResolveBox.tsx"}},
		}},
	{key: "selfhost", name: "自我託管", description: "TealPrint 用自己管理自己", deps: on("record", "model", "change", "drift"),
		leaves: []leaf{
			{key: "blueprint", name: "TealPrint 自己的積木圖", description: "核心啟動時把積木圖同步到最新，保留你的手動設定", spec: []string{"14"}, binds: []string{"internal/seed"}},
			{key: "upgrade", name: "穩定版與開發版", description: "穩定版從自己的原始碼建置下一版到另一個資料夾，新版先檢查能讀所有專案；你選擇才切換，新版沒正常啟動就自動回到安裝版", spec: []string{"14"},
				todo: []string{"安裝檔與自動更新的發行流程"}, binds: []string{"internal/versions"}},
			{key: "installer", name: "Windows 安裝檔", description: "一鍵安裝桌面程式與核心", spec: []string{"14"}},
		}},
	{key: "core", name: "核心服務", description: "把所有模組組裝起來的本機服務", deps: on("record", "model", "extend", "change", "connect", "drift", "selfhost", "ai", "build", "hands"),
		leaves: []leaf{
			{key: "service", name: "核心啟動與組裝", description: "驗證事件、重建狀態、同步積木圖、啟動 API；桌面程式結束時跟著結束", spec: []string{"3.1", "3.2"}, binds: []string{"cmd/tealprint-core"}},
			{key: "projects", name: "專案管理", description: "一個核心管理多個專案，各有原始碼與資料夾；施工者只能碰被指派的專案；改名、搬資料夾、移除後可復原", spec: []string{"3.5"}, binds: []string{"internal/project"}},
			{key: "onboarding", name: "開啟專案的檢查", description: "看出 Git、語言、測試指令與略過的資料夾；一鍵初始化 Git；每個專案自己的測試指令與略過設定", spec: []string{"3.5", "7"},
				binds: []string{"internal/projectapi"}},
		}},
	{key: "desktop", name: "桌面程式", description: "立體積木圖與操作介面", deps: []dep{{to: "connect", via: "http"}, {to: "selfhost"}},
		leaves: []leaf{
			{key: "shell", name: "桌面程式與核心啟動", description: "啟動核心、token 只在記憶體；關閉或當掉時核心跟著結束", spec: []string{"3.1", "14"},
				binds: []string{"desktop/main.go", "desktop/core.go", "desktop/hide_windows.go"}},
			{key: "client", name: "前端 API 客戶端", description: "介面透過唯一的 client 連到核心", spec: []string{"3.4", "12"}, binds: []string{"desktop/frontend/src/api"}},
			{key: "scene", name: "立體積木圖", description: "玻璃積木、線條表示狀態、拖拉擺放、施工中發光與順時鐘進度環；點兩下打開積木看內部（2 層，打開時才載入）；三種線的檢視：依賴（電流）、同批次、不符文檔", spec: []string{"13.1"},
				todo: []string{"修改程度顏色"}, binds: []string{"desktop/frontend/src/view3d/BlockScene.tsx"}},
			{key: "layout", name: "版面規則", description: "手動擺放的不動；其他靠近核心但保持距離", spec: []string{"13.2"},
				todo: []string{"平滑移動動畫"}, binds: []string{"desktop/frontend/src/view3d/layout.ts"}},
			{key: "panels", name: "工作台版面", description: "像 VS Code 的工作台：標題列與命令中心、活動列、可調寬的側邊欄、編輯器分頁（積木圖、積木、施工對話、設定）與麵包屑、底部面板、狀態列、命令選單與快捷鍵、深色與淺色主題", spec: []string{"13.3", "13.5"},
				binds: []string{"desktop/frontend/src/App.tsx", "desktop/frontend/src/main.tsx", "desktop/frontend/src/styles.css", "desktop/frontend/src/vite-env.d.ts"}},
			{key: "workbench", name: "工作台元件", description: "積木樹（像檔案總管，狀態像 Git 裝飾）、積木編輯器（概覽、讓 AI 施作、可折疊的區段）、命令選單、問題、輸出、用量面板、歡迎頁、圖示與主題", spec: []string{"13.3", "13.5"},
				binds: []string{"desktop/frontend/src/workbench"}},
			{key: "loading", name: "漸進載入", description: "骨架先出現可以互動，細節點選才載入", spec: []string{"13.3"},
				todo:   []string{"摘要層", "依 Revision 快取細節", "依 Focus 預先載入", "在 Web Worker 解析"},
				shares: []string{"desktop/frontend/src/api", "desktop/frontend/src/App.tsx"}},
			{key: "effects", name: "視覺特效與效能", description: "發光、電流與效能控制", spec: []string{"13.4"},
				todo: []string{"只對線條做光暈", "按需繪製", "效能模式"}, shares: []string{"desktop/frontend/src/view3d/BlockScene.tsx"}},
			{key: "markslist", name: "積木的施工標記", description: "積木細節列出它被施工做了什麼：人性化標籤、所屬積木（可點）、差異或輸出；改標籤、請 AI 修改、撤回；滑過時立體圖上的積木亮起", spec: []string{"7", "13.3"},
				binds: []string{"desktop/frontend/src/MarksList.tsx"}},
			{key: "conversation", name: "施工對話欄", description: "像 Claude Code 的對話欄：需求、施工者的話（Markdown）、工具動作與結果、圖片、問題、允許與拒絕；插話、貼圖、/ 指令選單、思考強度與模型、用量、停止", spec: []string{"7", "5.3"},
				binds: []string{"desktop/frontend/src/SessionView.tsx", "desktop/frontend/src/Markdown.tsx"}},
			{key: "historygraph", name: "變動歷史圖", description: "積木細節裡像 git graph 的變動歷史：每個功能一條線，施工、參數、撤回、補標是線上的節點，跨功能的變動連起來；點開看每個改動", spec: []string{"7", "13.3"},
				binds: []string{"desktop/frontend/src/BlockHistory.tsx"}},
			{key: "parameterspanel", name: "參數頁", description: "積木細節裡可折疊的參數頁：依功能與分組列出，色盤、滑桿、開關直接改；確認 AI 提出的參數；請 AI 找參數或自己指定", spec: []string{"7", "13.3"},
				binds: []string{"desktop/frontend/src/ParametersPanel.tsx"}},
			{key: "removeblock", name: "移除積木", description: "先列出被其他功能包含的改動，再用問題請你決定：保留、移除並把共用部分交給其他積木、或交給 AI 拆分", spec: []string{"7", "5.3"},
				binds: []string{"desktop/frontend/src/RemoveBlock.tsx"}},
			{key: "versionspanel", name: "版本面板", description: "建置 TealPrint 的下一版、看建置進度與失敗原因、切換或回到安裝版並重新啟動", spec: []string{"14"},
				binds: []string{"desktop/frontend/src/VersionsPanel.tsx"}},
			{key: "settings", name: "設定畫面", description: "選預設模型（Anthropic、OpenAI、OpenRouter 或自訂 OpenAI 相容服務）、貼上 key、測試，與各任務的模型", spec: []string{"11"},
				binds: []string{"desktop/frontend/src/SettingsPanel.tsx"}},
			{key: "projectpanel", name: "專案面板", description: "開始施工前的步驟（Git、測試、積木圖）、資料夾與專案設定、移除專案", spec: []string{"3.5"},
				binds: []string{"desktop/frontend/src/ProjectPanel.tsx"}},
			{key: "work", name: "工作面板", description: "送出需求、看提案與修改程度、回答問題、批准、看施工進度、確認或撤回結果", spec: []string{"7", "5.3"},
				binds: []string{"desktop/frontend/src/FlowPanel.tsx"}},
			{key: "memorypanel", name: "記憶面板", description: "看與新增決策、限制、未來方向；把不對的標出來；列出什麼時候會問你", spec: []string{"6", "5.2"},
				binds: []string{"desktop/frontend/src/MemoryPanel.tsx"}},
			{key: "packaging", name: "建置與打包設定", description: "Wails 的建置設定、圖示與 Windows 資源檔，前端的套件與建置設定", spec: []string{"14"},
				binds: []string{"desktop/Taskfile.yml", "desktop/build", "desktop/frontend/.npmrc", "desktop/frontend/index.html", "desktop/frontend/package.json", "desktop/frontend/package-lock.json", "desktop/frontend/tsconfig.json", "desktop/frontend/vite.config.ts"}},
			{key: "resident", name: "常駐模式與系統匣", description: "關閉視窗後核心可以繼續在背景運作", spec: []string{"3.1"}},
		}},
	{key: "revision", name: "版本與回滾", description: "每個積木有自己的版本，可以單獨回滾", deps: on("record", "model"),
		leaves: []leaf{
			{key: "attribution", name: "Revision 與逐段歸屬", description: "施工前後比對，變更逐段歸屬到積木", spec: []string{"8"}},
			{key: "rollback", name: "單一積木回滾", description: "撤回標記到這個積木的改動：直接回滾（差異反向套用，只撤這幾段）或交給 AI；共用的改動、同一批次的改動、依賴它的積木先列出來讓你選", spec: []string{"8"},
				shares: []string{"internal/build"}},
			{key: "external", name: "外部修改偵測", description: "以 TealPrint 上次留下的樣子為基準，認出所有沒經過 TealPrint 的修改（含中間的 commit）；施工前每個積木問一題，記成可單獨回滾的「外部修改」差異，或回滾；會依正回饋學習", spec: []string{"8", "9"},
				shares: []string{"internal/build"}},
			{key: "lineage", name: "拆分與合併的血統", description: "積木拆分或合併後，舊歷史跟著對應", spec: []string{"8"}},
			{key: "git", name: "與 Git 並存", description: "不改寫 Git 歷史：施工者的 Git 寫入指令一律拒絕，快照與比對只讀 Git", spec: []string{"8"},
				todo: []string{"切換分支時暫停並提醒"}, shares: []string{"internal/build", "internal/hands"}},
		}},
	{key: "ai", name: "AI 模型與檢索", description: "可切換的 LLM 與不累積毛病的檢索", deps: on("extend", "model"),
		leaves: []leaf{
			{key: "gateway", name: "LLM Gateway", description: "Claude（官方 SDK）與 OpenAI 相容服務（OpenAI、OpenRouter、自訂）；支援工具呼叫、圖片、提示快取；每種任務可以用不同模型；用量與價格", spec: []string{"11"},
				todo: []string{"提示詞改成帶版本的資料"}, binds: []string{"internal/llm", "capabilities/llm"}},
			{key: "keys", name: "API key 保管", description: "用 Windows DPAPI 加密存在本機；不進事件日誌、不回傳給客戶端", spec: []string{"11"},
				binds: []string{"internal/secret", "capabilities/secret"}},
			{key: "retrieval", name: "檢索", description: "圖查詢、全文檢索、名詞別名、LLM 小範圍判斷", spec: []string{"10"}},
		}},
	{key: "memory", name: "工程記憶", description: "決策、限制、未來方向，靠正回饋慢慢長成長期記憶", deps: on("record", "model", "change"),
		leaves: []leaf{
			{key: "notes", name: "兩層記憶與正回饋晉升", description: "AI 筆記先是暫定，沿用且沒有異議才晉升；大範圍的工程事實改成問你", spec: []string{"6"},
				binds: []string{"internal/memory"}},
			{key: "reminders", name: "工程事實與未來方向提醒", description: "相關的決策、限制、未來方向會放進提案與施工的 context", spec: []string{"6"},
				todo: []string{"碰到相關積木時在介面上提醒（Review／Accept／Ignore）"}, shares: []string{"internal/memory"}},
			{key: "distill", name: "蒸餾資料收集", description: "LLM 呼叫的完整請求與回應存成物件；人的決策都是事件", spec: []string{"6", "4.6"},
				todo: []string{"施工者對話的完整紀錄"}, shares: []string{"internal/plan"}},
		}},
	{key: "hands", name: "施工者的手（方針）", description: "對 agent 的手有絕對的掌控：每個動作先經過允許、在範圍內、被記錄並標記、可撤回、隨時可停止",
		leaves: []leaf{
			{key: "rules", name: "指令規則", description: "每個指令判定允許、問你或拒絕：Git 歷史、TealPrint 資料、密鑰、系統管理、連結、專案外一律拒絕；嚴格、標準、信任三種權限", spec: []string{"5.6"},
				binds: []string{"internal/hands"}},
			{key: "ask", name: "問你再動手", description: "需要同意的指令變成問題，施工暫停等你回答；可以允許一次、不再問、不允許或停止施工；每個決定都記錄", spec: []string{"5.6", "5.3"},
				shares: []string{"internal/build"}},
			{key: "bounds", name: "範圍與密鑰", description: "檔案工具只在專案內、不經過連結、不碰 .git；指令與測試的環境沒有密鑰；核心讀到 token 就移除", spec: []string{"5.6"},
				shares: []string{"capabilities/builder", "internal/build"}},
			{key: "stop", name: "隨時停止施工", description: "施工中可以停止，模型呼叫與指令立刻中止，之後可以撤回", spec: []string{"5.6"},
				shares: []string{"internal/build", "internal/flowapi"}},
			{key: "sandbox", name: "作業系統層級的隔離", description: "被允許的指令與測試在低權限帳號或沙箱中執行，碰不到使用者其他的資料", spec: []string{"5.6"}},
		}},
	{key: "build", name: "施工", description: "需求變成提案，批准後交給施工者，結果以暫定狀態回來", deps: on("record", "model", "change", "revision", "drift", "ai", "memory", "hands"),
		leaves: []leaf{
			{key: "request", name: "需求與提案", description: "Request 保留原話；LLM 對照積木圖提出 ChangeSet，引用都經過驗證，歧義變成問題；大型專案依資料夾摘要，積木可以綁整個資料夾", spec: []string{"7"},
				binds: []string{"internal/plan"}},
			{key: "workdoc", name: "工作文檔功能", description: "先問答釐清，寫出專案總文檔（.tealprint/project.md）才施工；需求問答後寫需求工作文檔；積木文檔與「比對文檔」（積木的文檔、其他文檔裡關於它的段落、程式碼，對照專案總文檔，結果是暫定的不符文檔標記）；每個版本都在紀錄裡；你在介面或檔案裡改文檔會被認出來，並問要不要依照修改施工", spec: []string{"7"},
				binds: []string{"internal/docs"}, todo: []string{"文檔的段落對應到積木"}},
			{key: "scheduler", name: "施工排程", description: "每個專案一次一個施工", spec: []string{"7"},
				todo: []string{"多個 Task 依依賴排序", "Agent 的平行化判斷"}, shares: []string{"internal/build"}},
			{key: "builder", name: "施工者（內建 coding agent）", description: "用設定的模型寫程式：在專案內讀檔、改檔、搜尋、執行指令，透過 MCP 使用 harness 的工具；每個動作都記錄。也可以在專案設定改用 Claude Code：它的每個工具呼叫都先經過 TealPrint 的 hook 判定，改動要標記才能結束", spec: []string{"7"},
				binds: []string{"capabilities/builder"}},
			{key: "marking", name: "施工標記（鐵則）", description: "每個實際改動（檔案新增、修改、刪除，安裝或卸載等指令）都標記到積木，存下差異與輸出；同一個改動可以重複標記給多個積木；沒標記不能改、不能結束；新檔案自動對應到標記的積木", spec: []string{"7"},
				shares: []string{"internal/build", "capabilities/builder"}},
			{key: "changes", name: "改動的掌控（CRUD）", description: "每個改動可以查看、改標籤、請 AI 修改、單獨撤回（影響更多時先問）；全部記錄；改動有人性化的標籤；每個積木的變動歷史依功能分線整理", spec: []string{"7"},
				shares: []string{"internal/build", "internal/flowapi"}},
			{key: "scoped", name: "鎖定功能施作", description: "在積木上下指示讓 AI 施作，需求鎖定在該功能；牽涉其他功能塊時在提案、施工與結果上提示", spec: []string{"7"},
				shares: []string{"internal/plan", "internal/build", "capabilities/builder"}},
			{key: "session", name: "施工工作階段", description: "施工中可以插話（含圖片）、切換思考強度與模型、回答施工者的問題、停止；每次模型呼叫的用量與花費都記錄", spec: []string{"7"},
				shares: []string{"internal/build", "capabilities/builder", "internal/flowapi"}},
			{key: "parameters", name: "功能的參數", description: "色系、物理屬性、數值等設定對應到程式碼裡的值；施工者可以宣告，你在積木上直接改，改動有標記可撤回", spec: []string{"7"},
				binds: []string{"internal/params"}, shares: []string{"internal/build"}},
			{key: "checks", name: "施工前後檢查與撤回", description: "Git 快照；施工後找出改了哪些檔案、歸屬、越界與漂移；可以撤回整次施工", spec: []string{"7"},
				binds: []string{"internal/build"}},
			{key: "tests", name: "測試與失敗分類", description: "自動判斷測試指令；只有實作錯誤自動重試", spec: []string{"7"},
				todo: []string{"細分假設錯誤、Blueprint 衝突、缺需求、Contract 不合"}, shares: []string{"internal/build"}},
			{key: "gap", name: "Blueprint Gap 與 Decision Required", description: "提案與施工中都能提出問題與選項，不偷偷創造", spec: []string{"7", "2"},
				shares: []string{"internal/plan", "internal/mcpserver"}},
		}},
	{key: "delivery", name: "分期與交付", description: "分期施工，每期勾選要做到哪個程度", deps: on("build"),
		leaves: []leaf{
			{key: "phases", name: "Phase 與 Delivery", description: "Agent 建議分期，你調整；每期多選完成條件", spec: []string{"7"}},
		}},
	{key: "files", name: "專案檔案", description: "不屬於任何功能、但專案擁有的東西：設定、文件、工作文檔與歷史資料（spec 9：專案的一切都歸屬到積木）",
		leaves: []leaf{
			{key: "settings", name: "設定積木", description: "Go 模組與相依版本、Git 忽略規則", spec: []string{"9"}, binds: []string{"go.mod", "go.sum", ".gitignore"}},
			{key: "docs", name: "文件", description: "使用說明、v1 規格、筆記與決策紀錄", spec: []string{"9"}, binds: []string{"README.md", "spec-v1.md", "tealprint.md"}},
			{key: "workdocs", name: "工作文檔", description: "agent 寫的工作文檔：先問答釐清，再寫文檔，才開始作業", spec: []string{"7"}, binds: []string{".tealprint"}},
			{key: "history", name: "無功能影響：前身的資料", description: "前身 CyanPrint 的討論紀錄與初代筆記（map.txt 是前期讓 Claude 讀取的初代 tealprint.md）；保留作為來源，不影響功能", spec: []string{"9"}, binds: []string{"cyanprint.md", "map.txt"}},
		}},
	{key: "chat", name: "積木對話", description: "以積木為對象的對話：分析、提出、施工，從局部開始", deps: on("record", "model", "change", "build", "ai"),
		leaves: []leaf{
			{key: "block", name: "積木對話", description: "積木編輯器的「積木對話」分頁：像一般對話一樣分析、提出、施工，對象是這個積木；每一則都帶入它的施工標記、標籤、積木文檔與文檔裡關於它的段落。AI 只能讀專案（和施工者同一套路徑規則）；要改動時提出鎖定在積木的需求，等你按送出，之後照一般的提案與提問程度；可以停止", spec: []string{"1.3"},
				binds: []string{"internal/chat"}, shares: []string{"internal/flowapi", "desktop/frontend/src/workbench"}},
		}},
}

var definitions = []struct{ term, meaning string }{
	{"Block", "功能單位：系統為使用者做的一件事；不是套件或 class 名稱"},
	{"Contract", "有版本的介面規格，由提供方擁有；使用方只依賴 Contract"},
	{"Revision", "Block 的版本單位；Commit 只指 Git commit"},
	{"暫定狀態", "不是使用者決定、還沒經使用者確認的變更"},
	{"Focus", "使用者最近提到、介入修改或手動操作過的部分"},
}

// ScanOptions scans every file TealPrint owns: everything belongs to a block (spec 9).
func ScanOptions() gocode.Options {
	return gocode.Options{AllFiles: true}
}
