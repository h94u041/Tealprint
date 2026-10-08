# TealPrint

自我託管的 AI 工程 Harness。規格見 [spec-v1.md](spec-v1.md)，決策紀錄見 [tealprint.md](tealprint.md)。

## 使用方式

1. 執行 `bin/tealprint-desktop.exe`。
2. 右側「設定」分頁：新增 Claude（或 OpenRouter）的 API key，按「測試」確認可用。key 用 Windows DPAPI 加密存在本機，不會進事件日誌。
3. 上方「＋ 新增專案」選一個原始碼資料夾。要施工的專案必須是 Git repo（施工前的快照與撤回靠 Git）。
4. 「工作」分頁：新專案先按「建立積木圖」；之後用文字送出需求。TealPrint 先提出提案（每個積木的修改程度、間接影響、完成條件），有歧義會問你。
5. 回答問題 → 重新提案 → 批准。施工由 Claude Code 執行，積木會發光並顯示進度環。
6. 施工完成後看結果（改了哪些檔案、有沒有越界、測試），選「確認結果」或「撤回這次施工」。
7. 「記憶」分頁：寫下決策、限制、未來方向，之後每次提案與施工都會帶進去。

## 結構

| 路徑 | 內容 |
|---|---|
| `cmd/tealprint-core` | 核心服務進入點（本機 HTTP API，127.0.0.1:7477） |
| `internal/` | 核心模組：事件與狀態（events、graph、projection、engine）、專案（project）、比對（drift）、AI（llm、aiconfig、secret）、確認規則（policy）、記憶（memory）、施工（plan、build、mcpserver、flowapi）、API（api）、自我託管（seed） |
| `capabilities/` | 可替換的實作：store（sqlite、memory）、llm（anthropic、openaicompat）、secret（dpapi）、builder（claudecode）、resolver（gocode） |
| `contracts/` | 每個 Capability 必須通過的合約測試 |
| `desktop/` | Wails v3 桌面程式（Go 外殼 + `frontend/` React） |

## 開發

需要 Go 1.27+、Node 24+、Wails v3 CLI（`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`）。

```sh
go test ./...                                   # 全部測試（含合約測試、積木涵蓋檢查）
go build -o bin/tealprint-core.exe ./cmd/tealprint-core

cd desktop
wails3 generate bindings -ts -d frontend/bindings
(cd frontend && npm install && npm run build)
go build -ldflags "-H windowsgui" -o ../bin/tealprint-desktop.exe .
```

執行 `bin/tealprint-desktop.exe`：它會在同一個資料夾找到 `tealprint-core.exe` 並啟動，桌面程式關閉（或當掉）時核心也會結束。

單獨執行核心：`bin/tealprint-core.exe -home <資料夾>`，啟動時會印出使用者 token；API 呼叫要帶 `Authorization: Bearer <token>`。

預設資料位置：`%APPDATA%\TealPrint\projects\tealprint`。第一次啟動時會自動建立 TealPrint 自己的積木圖。

## 積木涵蓋保證

TealPrint 自己的積木圖在 `internal/seed/blueprint.go`：積木是**功能**，不是套件名稱。`go test ./internal/seed` 會失敗於以下任何情況：

- 規格（`spec-v1.md` 第 3–15 章）有功能章節沒有積木對應
- 有原始碼檔案沒有功能積木擁有，或被兩個以上擁有
- 標成已施工的功能找不到程式碼、只有圖紙的功能其實已經有程式碼
- 功能區之間的 import 沒有在積木圖宣告依賴

新增程式碼時，先在 `blueprint.go` 把它掛到對應的功能（或新增功能），測試才會通過。
