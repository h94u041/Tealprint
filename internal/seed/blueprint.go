package seed

import (
	"tealprint/capabilities/resolver/gocode"
	"tealprint/internal/graph"
)

// TealPrint's own blueprint. Blocks are features — what TealPrint does for the
// user — never code package names. Top-level areas contain leaf features; only
// leaves carry a status and are bound to the code that implements them.
//
// Every leaf names the spec-v1.md sections it implements. The seed tests check
// that every functional spec section is covered, that every source file is
// owned by exactly one leaf, and that dependencies match the code's imports.

type leaf struct {
	key, name, description string
	spec                   []string
	status                 string
	missing                []string // what a partial leaf still lacks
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

const (
	built   = graph.StatusConstructed
	partial = graph.StatusPartial
	planned = graph.StatusPlanned
)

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
			{key: "log", name: "事件日誌與雜湊鏈", description: "兩層事件、只增不改，竄改可以被偵測", spec: []string{"4.4"}, status: built, binds: []string{"internal/events"}},
			{key: "ids", name: "全域唯一 ID", description: "UUIDv7，依時間排序", spec: []string{"4.5"}, status: built, binds: []string{"internal/ids"}},
			{key: "storage", name: "儲存與格式遷移", description: "SQLite 與內容雜湊物件檔；格式帶版本，遷移前先備份", spec: []string{"4.6"}, status: built, binds: []string{"internal/store", "capabilities/store"}},
			{key: "portable", name: "匯出與匯入", description: "完整匯出事件，匯入時逐筆驗證雜湊", spec: []string{"4.6"}, status: built, binds: []string{"internal/portable"}},
			{key: "actions", name: "施工動作串流", description: "記下施工者的每個工具呼叫與檔案寫入", spec: []string{"4.4"}, status: planned},
		}},
	{key: "model", name: "積木模型", description: "積木、Contract、名詞與它們之間的關係", deps: on("record"),
		leaves: []leaf{
			{key: "types", name: "類型註冊表", description: "節點與邊的類型是資料，可以註冊、帶版本", spec: []string{"4.1", "4.2"}, status: built, binds: []string{"internal/types"}},
			{key: "graph", name: "有類型的圖與層級", description: "依賴層級：越核心越底層；功能區的狀態由內部功能推導", spec: []string{"4.1", "13.1"}, status: built, binds: []string{"internal/graph"}},
			{key: "projection", name: "投影與骨架", description: "從事件重建目前狀態；提供骨架與細節", spec: []string{"2", "13.3"}, status: built, binds: []string{"internal/projection"}},
			{key: "flow", name: "流程物件", description: "Request、ChangeSet、Question 已經是圖裡的節點類型", spec: []string{"4.3"}, status: partial,
				missing: []string{"Phase、Delivery、Task、Revision、TestRun"}, shares: []string{"internal/types"}},
			{key: "definitions", name: "名詞表", description: "名詞與別名；AI 用到未定義的名詞要先提案", spec: []string{"0", "10"}, status: planned},
		}},
	{key: "extend", name: "擴充機制", description: "可替換的模組與合約測試，體驗之後可以換做法", deps: on("record"),
		leaves: []leaf{
			{key: "registry", name: "模組註冊與切換", description: "同一種能力可以裝多個實作，切換記成事件", spec: []string{"3.4"}, status: partial,
				missing: []string{"核心依切換結果實際改用該實作"}, binds: []string{"internal/capability"}},
			{key: "contracts", name: "合約測試", description: "新實作必須先通過同一套測試才能啟用", spec: []string{"3.4"}, status: partial,
				missing: []string{"通用的合約測試框架（目前只有儲存的合約）"}, binds: []string{"contracts"}},
			{key: "license", name: "授權與功能開關", description: "試用、購買與訂閱（v1 只預留）", spec: []string{"15"}, status: planned},
		}},
	{key: "change", name: "變更與確認", description: "依 Policy 決定要不要問你，再寫入；誰能決定什麼由規則保證", deps: on("record", "model", "extend"),
		leaves: []leaf{
			{key: "write", name: "寫入與版本檢查", description: "唯一的寫入路徑；命令帶預期版本，過時就拒絕", spec: []string{"3.2", "4.5"}, status: built, binds: []string{"internal/engine"}},
			{key: "provisional", name: "暫定狀態與確認", description: "不是你做的變更都是暫定，只有你能確認；記憶可以靠正回饋轉成確定", spec: []string{"5.5"}, status: partial,
				missing: []string{"介面上逐項校正暫定的積木"}, shares: []string{"internal/engine", "internal/projection"}},
			{key: "impact", name: "影響分析與修改程度", description: "沿著依賴算出間接受影響的功能區；修改程度由提案標示", spec: []string{"3.2", "13.1"}, status: built,
				shares: []string{"internal/graph"}},
			{key: "policy", name: "確認機制", description: "誰能決定什麼、什麼算重大、各確認點的預設；沒有安全網時自動收緊", spec: []string{"5.1", "5.2", "5.3"}, status: partial,
				missing: []string{"由記憶自動調整 Policy", "確認點的設定畫面"}, binds: []string{"internal/policy"}},
			{key: "focus", name: "Focus", description: "你最近碰過的地方由你決定", spec: []string{"5.4"}, status: planned},
		}},
	{key: "connect", name: "連線", description: "所有客戶端都透過同一套本機 API 連到核心，各有身分", deps: on("record", "model", "change", "build", "memory", "ai"),
		leaves: []leaf{
			{key: "api", name: "本機 API 與身分", description: "只聽本機；每個客戶端有自己的 token，施工者不能確認", spec: []string{"3.1", "12"}, status: built, binds: []string{"internal/api"}},
			{key: "stream", name: "即時推送", description: "SSE 推送新事件，斷線自動補抓", spec: []string{"12"}, status: built, shares: []string{"internal/api"}},
			{key: "mcp", name: "MCP 端點", description: "施工者查詢積木圖、提出 Blueprint Gap 與 Decision Required；施工 token 只能碰被指派的專案", spec: []string{"12", "7"}, status: built,
				binds: []string{"internal/mcpserver"}},
			{key: "flow", name: "需求與施工的 API", description: "需求、提案、回答、批准、確認、撤回、記憶與 Policy", spec: []string{"7"}, status: built,
				binds: []string{"internal/flowapi"}},
			{key: "settings", name: "模型與 key 設定", description: "只有使用者能設定 provider、key、預設與各任務的模型，並測試 key", spec: []string{"11"}, status: built,
				binds: []string{"internal/aiconfig"}},
		}},
	{key: "drift", name: "漂移偵測", description: "找出圖紙和實際程式碼對不上的地方", deps: on("model"),
		leaves: []leaf{
			{key: "structure", name: "結構比對", description: "歸屬、缺塊、多出來的程式碼、依賴是否一致", spec: []string{"9"}, status: built, binds: []string{"internal/drift", "capabilities/resolver"}},
			{key: "contract", name: "Contract 形狀比對", description: "Contract 被偷改時發現", spec: []string{"9"}, status: planned},
			{key: "terms", name: "名詞類漂移", description: "LLM 輔助判斷名詞不一致，結果是暫定", spec: []string{"9"}, status: planned},
			{key: "handling", name: "漂移處理", description: "多出來的程式碼產生暫定積木，繼續施工就轉成確定；缺塊顯示 ⚠ 與問題式視窗，可保留、歸併、標成只有圖紙、指定程式碼或交給 AI", spec: []string{"9"}, status: partial,
				missing: []string{"碰到 Focus 或手動設定的多出來部分改用問題確認", "偵測外部修改時自動執行"},
				shares:  []string{"internal/build"}, binds: []string{"desktop/frontend/src/ResolveBox.tsx"}},
		}},
	{key: "selfhost", name: "自我託管", description: "TealPrint 用自己管理自己", deps: on("record", "model", "change", "drift"),
		leaves: []leaf{
			{key: "blueprint", name: "TealPrint 自己的積木圖", description: "核心啟動時把積木圖同步到最新，保留你的手動設定", spec: []string{"14"}, status: built, binds: []string{"internal/seed"}},
			{key: "upgrade", name: "穩定版與開發版", description: "穩定版管理開發版，確認並建置成功才升級", spec: []string{"14"}, status: planned},
			{key: "installer", name: "Windows 安裝檔", description: "一鍵安裝桌面程式與核心", spec: []string{"14"}, status: planned},
		}},
	{key: "core", name: "核心服務", description: "把所有模組組裝起來的本機服務", deps: on("record", "model", "extend", "change", "connect", "drift", "selfhost", "ai", "build"),
		leaves: []leaf{
			{key: "service", name: "核心啟動與組裝", description: "驗證事件、重建狀態、同步積木圖、啟動 API；桌面程式結束時跟著結束", spec: []string{"3.1", "3.2"}, status: built, binds: []string{"cmd/tealprint-core"}},
			{key: "projects", name: "專案管理", description: "一個核心管理多個專案，各有原始碼與資料夾；施工者只能碰被指派的專案；改名、搬資料夾、移除後可復原", spec: []string{"3.5"}, status: built, binds: []string{"internal/project"}},
			{key: "onboarding", name: "開啟專案的檢查", description: "看出 Git、語言、測試指令與略過的資料夾；一鍵初始化 Git；每個專案自己的測試指令與略過設定", spec: []string{"3.5", "7"}, status: built,
				binds: []string{"internal/projectapi"}},
		}},
	{key: "desktop", name: "桌面程式", description: "立體積木圖與操作介面", deps: []dep{{to: "connect", via: "http"}},
		leaves: []leaf{
			{key: "shell", name: "桌面程式與核心啟動", description: "啟動核心、token 只在記憶體；關閉或當掉時核心跟著結束", spec: []string{"3.1", "14"}, status: built,
				binds: []string{"desktop/main.go", "desktop/core.go", "desktop/hide_windows.go"}},
			{key: "client", name: "前端 API 客戶端", description: "介面透過唯一的 client 連到核心", spec: []string{"3.4", "12"}, status: built, binds: []string{"desktop/frontend/src/api"}},
			{key: "scene", name: "立體積木圖", description: "玻璃積木、線條表示狀態、依賴線上的電流、拖拉擺放、施工中發光與順時鐘進度環", spec: []string{"13.1"}, status: partial,
				missing: []string{"打開大積木看內部", "Focus 光暈", "修改程度顏色"}, binds: []string{"desktop/frontend/src/view3d/BlockScene.tsx"}},
			{key: "layout", name: "版面規則", description: "手動擺放的不動；其他靠近核心但保持距離", spec: []string{"13.2"}, status: partial,
				missing: []string{"平滑移動動畫"}, binds: []string{"desktop/frontend/src/view3d/layout.ts"}},
			{key: "panels", name: "平面檢視與細節面板", description: "可切換的平面檢視；點選載入細節、內部功能與漂移檢查結果", spec: []string{"13.1", "13.3"}, status: built,
				binds: []string{"desktop/frontend/src/App.tsx", "desktop/frontend/src/main.tsx", "desktop/frontend/src/styles.css", "desktop/frontend/src/vite-env.d.ts"}},
			{key: "loading", name: "漸進載入", description: "骨架先出現可以互動，細節點選才載入", spec: []string{"13.3"}, status: partial,
				missing: []string{"摘要層", "依 Revision 快取細節", "依 Focus 預先載入", "在 Web Worker 解析"},
				shares:  []string{"desktop/frontend/src/api", "desktop/frontend/src/App.tsx"}},
			{key: "effects", name: "視覺特效與效能", description: "發光、電流與效能控制", spec: []string{"13.4"}, status: partial,
				missing: []string{"只對線條做光暈", "按需繪製", "效能模式"}, shares: []string{"desktop/frontend/src/view3d/BlockScene.tsx"}},
			{key: "settings", name: "設定畫面", description: "新增 Claude 或 OpenRouter 的 key、測試、選預設與各任務的模型", spec: []string{"11"}, status: built,
				binds: []string{"desktop/frontend/src/SettingsPanel.tsx"}},
			{key: "projectpanel", name: "專案面板", description: "開始施工前的步驟（Git、測試、積木圖）、資料夾與專案設定、移除專案", spec: []string{"3.5"}, status: built,
				binds: []string{"desktop/frontend/src/ProjectPanel.tsx"}},
			{key: "work", name: "工作面板", description: "送出需求、看提案與修改程度、回答問題、批准、看施工進度、確認或撤回結果", spec: []string{"7", "5.3"}, status: built,
				binds: []string{"desktop/frontend/src/FlowPanel.tsx"}},
			{key: "memorypanel", name: "記憶面板", description: "看與新增決策、限制、未來方向；把不對的標出來；列出什麼時候會問你", spec: []string{"6", "5.2"}, status: built,
				binds: []string{"desktop/frontend/src/MemoryPanel.tsx"}},
			{key: "resident", name: "常駐模式與系統匣", description: "關閉視窗後核心可以繼續在背景運作", spec: []string{"3.1"}, status: planned},
		}},
	{key: "revision", name: "版本與回滾", description: "每個積木有自己的版本，可以單獨回滾", deps: on("record", "model"),
		leaves: []leaf{
			{key: "attribution", name: "Revision 與逐段歸屬", description: "施工前後比對，變更逐段歸屬到積木", spec: []string{"8"}, status: planned},
			{key: "rollback", name: "單一積木回滾", description: "只撤回這個積木的段落，依賴的積木標記後讓你確認", spec: []string{"8"}, status: planned},
			{key: "external", name: "外部修改偵測", description: "不是經過 TealPrint 的修改，建議歸屬讓你確認", spec: []string{"8"}, status: planned},
			{key: "lineage", name: "拆分與合併的血統", description: "積木拆分或合併後，舊歷史跟著對應", spec: []string{"8"}, status: planned},
			{key: "git", name: "與 Git 並存", description: "不改寫 Git 歷史；v1 單一分支，切換時暫停提醒", spec: []string{"8"}, status: planned},
		}},
	{key: "ai", name: "AI 模型與檢索", description: "可切換的 LLM 與不累積毛病的檢索", deps: on("extend", "model"),
		leaves: []leaf{
			{key: "gateway", name: "LLM Gateway", description: "Claude（官方 SDK）與 OpenAI 相容服務；每種任務可以用不同模型", spec: []string{"11"}, status: partial,
				missing: []string{"提示詞改成帶版本的資料"}, binds: []string{"internal/llm", "capabilities/llm"}},
			{key: "keys", name: "API key 保管", description: "用 Windows DPAPI 加密存在本機；不進事件日誌、不回傳給客戶端", spec: []string{"11"}, status: built,
				binds: []string{"internal/secret", "capabilities/secret"}},
			{key: "retrieval", name: "檢索", description: "圖查詢、全文檢索、名詞別名、LLM 小範圍判斷", spec: []string{"10"}, status: planned},
		}},
	{key: "memory", name: "工程記憶", description: "決策、限制、未來方向，靠正回饋慢慢長成長期記憶", deps: on("record", "model", "change"),
		leaves: []leaf{
			{key: "notes", name: "兩層記憶與正回饋晉升", description: "AI 筆記先是暫定，沿用且沒有異議才晉升；大範圍的工程事實改成問你", spec: []string{"6"}, status: built,
				binds: []string{"internal/memory"}},
			{key: "reminders", name: "工程事實與未來方向提醒", description: "相關的決策、限制、未來方向會放進提案與施工的 context", spec: []string{"6"}, status: partial,
				missing: []string{"碰到相關積木時在介面上提醒（Review／Accept／Ignore）"}, shares: []string{"internal/memory"}},
			{key: "distill", name: "蒸餾資料收集", description: "LLM 呼叫的完整請求與回應存成物件；人的決策都是事件", spec: []string{"6", "4.6"}, status: partial,
				missing: []string{"施工者對話的完整紀錄"}, shares: []string{"internal/plan"}},
		}},
	{key: "build", name: "施工", description: "需求變成提案，批准後交給施工者，結果以暫定狀態回來", deps: on("record", "model", "change", "revision", "drift", "ai", "memory"),
		leaves: []leaf{
			{key: "request", name: "需求與提案", description: "Request 保留原話；LLM 對照積木圖提出 ChangeSet，引用都經過驗證，歧義變成問題；大型專案依資料夾摘要，積木可以綁整個資料夾", spec: []string{"7"}, status: built,
				binds: []string{"internal/plan"}},
			{key: "scheduler", name: "施工排程", description: "每個專案一次一個施工", spec: []string{"7"}, status: partial,
				missing: []string{"多個 Task 依依賴排序", "Agent 的平行化判斷"}, shares: []string{"internal/build"}},
			{key: "builder", name: "Claude Code 施工者", description: "headless 啟動、完全授權、任務從 stdin 傳入、每個動作都記錄", spec: []string{"7"}, status: built,
				binds: []string{"capabilities/builder"}},
			{key: "checks", name: "施工前後檢查與撤回", description: "Git 快照；施工後找出改了哪些檔案、歸屬、越界與漂移；可以撤回整次施工", spec: []string{"7"}, status: built,
				binds: []string{"internal/build"}},
			{key: "tests", name: "測試與失敗分類", description: "自動判斷測試指令；只有實作錯誤自動重試", spec: []string{"7"}, status: partial,
				missing: []string{"細分假設錯誤、Blueprint 衝突、缺需求、Contract 不合"}, shares: []string{"internal/build"}},
			{key: "gap", name: "Blueprint Gap 與 Decision Required", description: "提案與施工中都能提出問題與選項，不偷偷創造", spec: []string{"7", "2"}, status: built,
				shares: []string{"internal/plan", "internal/mcpserver"}},
		}},
	{key: "delivery", name: "分期與交付", description: "分期施工，每期勾選要做到哪個程度", deps: on("build"),
		leaves: []leaf{
			{key: "phases", name: "Phase 與 Delivery", description: "Agent 建議分期，你調整；每期多選完成條件", spec: []string{"7"}, status: planned},
		}},
	{key: "chat", name: "積木對話", description: "直接對某個積木下指令，從局部開始分析", deps: on("build", "memory", "ai"),
		leaves: []leaf{
			{key: "block", name: "積木對話", description: "對話以積木為邊界，必要時才往外擴", spec: []string{"1.3"}, status: planned},
		}},
}

var definitions = []struct{ term, meaning string }{
	{"Block", "功能單位：系統為使用者做的一件事；不是套件或 class 名稱"},
	{"Contract", "有版本的介面規格，由提供方擁有；使用方只依賴 Contract"},
	{"Revision", "Block 的版本單位；Commit 只指 Git commit"},
	{"暫定狀態", "不是使用者決定、還沒經使用者確認的變更"},
	{"Focus", "使用者最近提到、介入修改或手動操作過的部分"},
}

// ScanOptions tells the Go resolver which non-Go sources belong to TealPrint.
func ScanOptions() gocode.Options {
	return gocode.Options{TextRoots: []gocode.TextRoot{{Dir: "desktop/frontend/src", Exts: []string{".ts", ".tsx", ".css"}}}}
}
