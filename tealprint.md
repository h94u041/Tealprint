# TealPrint 筆記

> 整理自 `map.txt` 與 `cyanprint.md`（前身的 ChatGPT 討論紀錄）。
> **CyanPrint 是 TealPrint 的前身名稱，已經更名為 TealPrint。**
> 第 1–8 節是概念筆記；第 9 節起是規劃（決策紀錄、v1 草案、文件審查、變動點），還沒開始實作。
> **實作以 [spec-v1.md](spec-v1.md) 為準。** 本文件是規格的附錄：概念筆記與決策紀錄。兩者衝突時以規格為準。

---

## 1. 定位

**TealPrint 是 Self-Hosting AI Engineering Harness。**

- 不是 AI coding 工具，也不是讓 AI「讀懂文件」的專案。
- 目標是把 AI cowork 變成**真正的工程學**：AI 在有結構、可以驗證的**工程狀態**裡工作，不再靠自然語言和上下文去猜。
- AI 依賴的每一項事實都應該是結構化資料，能被引用、被檢查，不只是一段文字。

**Founding Principle：TealPrint Harness 本身也由 TealPrint Harness 管理。**
這不是 slogan，它會直接決定 Domain Model、Repository、Agent、UI、Storage，以及 TealPrint 自己的開發方式。

**一句話定義（前身討論版）：**
一個以可編輯藍圖作為長期工程記憶與人機共同語言的 AI 工程師。它在寫程式之前先確認理解，施工中保持藍圖和程式一致；遇到問題時先判斷是實作錯誤還是理解或設計錯誤，並按照人類指定的完成程度交付。

**分工原則：**

| 負責者 | 職責 |
|---|---|
| 自然語言 | 提出意圖 |
| 積木（Block） | 承載結構 |
| Contract | 定義語意 |
| Dependency Graph | 描述關係 |
| Change Analysis | 控制影響範圍 |
| 程式碼 | 實現 |
| 測試 | 驗證 |

**設計演進（來自前身討論）：**

1. **可視化 Codeless 決策介面**：需求提出後不立刻實作，先攤開「可能性地圖」讓人選方向
2. **拼圖式藍圖**：可以確認、新增、補充，有明確的施工順序
3. **拼圖 → 積木**：拼圖解決「怎麼對上」，積木解決「怎麼反覆接、換、疊」，並且能長期演進
4. **施工權限模型 → AI 工程師**：使用者修正了方向。重點不只是限制 AI 亂改，而是一個**有記憶、能溝通的 AI 工程師**
5. **Semantic Blueprint**：藍圖升級成工程語意圖，程式碼只是這張圖的其中一種實現

---

## 2. 要解決的問題

傳統 Coding Agent 的流程：`需求 → AI 猜測 → 改 code → 測試`

常見的失敗：

- 誤解主詞或代詞
- 忘記之前做過的決策
- 不知道哪些東西已經存在
- 憑空創造新的抽象
- 改到不該改的地方
- 反覆陷入「修錯 → 測試 → 再修錯」
- 到後期才發現早期的架構決策錯了

更深層的兩個問題：

- **局部合理、整體走錯**：每一期 AI 都說「這樣最簡單」（Player → Combat、Player → Inventory、Player → Network…），累積幾期後整個架構被綁死在 Player 上。
- **Structural Drift（結構漂移）**：AI 每次都在自然語言裡重新解釋同一個名詞。A 把 Character 理解成 Player，B 理解成 Entity，兩邊都能編譯、測試也都過，半年後才出現 PlayerCharacter、NPCCharacter、CombatCharacter… 同一個概念有五套實作，效能被拖垮，改不動。

浪費最大的不是 bug，而是這條鏈：**Semantic Error → Code → Test → Rewrite**。

---

## 3. Engineering Control Loop（核心）

```
Understand → Plan → Analyze → Ask → Approve → Execute
→ Test → Record Evidence → Review → Deliver → Update Memory → Re-plan ↺
```

對應的資料流：

```
User Intent → Blueprint → Current Engineering State
→ Dependency / Contract / Memory → Impact Analysis
→ ChangeSet → Approval → Scope → Task Queue
→ AI Engineer → Test / Evidence → Delivery → Blueprint 更新
```

---

## 4. 核心概念

### 4.1 Block：基本單位

- 盡可能把所有東西都結構化成 Block，Block 可以再往下拆。
- 每個 Block 都有自己的：定義、設定、Scope、Contract、Dependency、Memory、Task、Evidence、對話介面。
- 範例：`Combat → Damage Calculation / Weapon / Status Effect / Combat Event`
- 需求只涉及 Damage Calculation 時，AI 不應該把整個 Combat 當成可以改的範圍。

### 4.2 Block 是 AI 的溝通邊界

- 使用者可以直接對某個 Block 下指令。
- AI 從局部開始：`Block → Conversation → Local Context → Local Dependency → Impact Analysis`，有需要才往外擴。
- **Contextual AI + Engineering Boundary**，而不是 Global AI 加一句自然語言。目的是避免地圖炮式的修改。

### 4.3 Block 會動態演進

- 新功能可以形成新的 Block（Core / Configuration / API / Persistence / Test）。
- 既有的 Block 可以提出 **Split Proposal**，拆成新的 Block。
- 架構不必一次設計完，可以在施工過程中滾動演進。

### 4.4 Dependency Graph

- 明確記錄依賴關係，例如 `Inventory → Item → Item Definition`。
- 修改時可以算出影響範圍：直接受影響、間接受影響、不受影響。
- 比「請 AI 根據上下文判斷影響範圍」可靠得多。

### 4.5 Blueprint：工程真相

Blueprint 是專案的結構化 Engineering State，不是文件。內容包括：

- What exists / depends on what
- What was decided / why
- What is planned / currently being changed
- What has been tested / delivered
- What constraints exist

例如「現在是單機，未來要支援 PvP」這種方向，要寫成 Constraint，而不是只留在聊天紀錄裡：

```
Future Direction: Single Player (Current) → PvP (Future)
Architecture Constraint: 不要引入會讓未來 multiplayer 遷移成本過高的假設
```

之後修改 Save System、Player、Combat 時，Harness 會主動提示衝突。

### 4.6 Memory：不是聊天紀錄

分類：Project / Architecture / Decision / Constraint / Future Direction / Historical / Engineering Evidence

Memory 要掛在工程實體上，可以被引用：

```
Combat.Block --depends on--> Player.Block --> Decision #018
"Player ID must remain network-safe"
```

AI 要知道的不只是一句話，還有它**屬於哪個實體、為什麼存在、會影響誰**。

### 4.7 Contract

- 每個 Block 都有自己的 Contract，ChangeSet 可以要求升級 Contract（例如 `Combat Contract v2`）。
- （形式還沒定義，見第 8 節第 4 題）

### 4.8 ChangeSet：這次到底要改什麼

意圖不會直接變成修改，而是先產生一份 ChangeSet：

```
ChangeSet #042
Goal:     Combat supports critical hit.
Affected: Combat Damage 🟡 / Weapon 🟡 / Player Stats 🔵 / Save System 🔵
New:      CriticalHitConfig 🔵
Risk:     Medium
Requires: Combat Contract v2
```

### 4.9 顏色：壓縮審查成本

| 顏色 | 意義 |
|---|---|
| 🔵 青 | 正常或小幅修改 |
| 🟡 黃 | 明顯修改，需要注意 |
| 🔴 紅 | 重構、推翻或高風險 |

例如「只是想加暴擊，為什麼 Damage 變紅了？」，這本身就是一個高價值的 review signal。

- **2026-10-07 決定**：顏色只表示修改程度；直接或間接受影響用線條區分，回滾等其他狀態用圖示。之後會改成更細的色碼刻度，所以顏色對應做成可設定的資料。

### 4.10 Approval：工程控制點

- 受影響的 Block 可以單個批准、按層批准、成組批准或全部批准。
- **人類**掌握 Engineering Intent、Boundary 和 Risk Acceptance。
- **AI** 負責 Analysis、Planning 和 Execution。
- **2026-10-07 更新**：每個確認點的嚴格程度由統一的 Policy 決定（不過問、事後提示、影響重大才確認、每次確認）。長期記憶（包括 Decision 這類工程事實）可以靠正回饋晉升，預設影響重大才確認（見 9.4）。
- **2026-10-07（第三輪）**：批准改成以例外處理為主：通常只有重大變更才需要批准，安全網是「每次變動都可追溯、可回滾」。你正在專注（Focus）的部分和你手動設定的東西，一律由你決定（見 9.6）。

### 4.11 Delivery：這次做到哪裡

- 「完成」不是 boolean，而是明確的 Delivery Scope。
- 可以多選：Implementation / Testing / Integration / Commit / Release / Production Verification。

### 4.12 Phase → Schedule → Task Queue

- Agent 先提出建議的 Delivery Plan（分成多個 Phase），由使用者選擇或修改。
- Schedule 不是另一套系統，而是**使用者確認過的 Delivery Scope 被排上時間**。

### 4.13 Evidence：「測試過」要是工程資料

- Block 上可以直接看到 Tests、Integration、上次測試時間和結果。
- 可以追溯：Test Result / Log / Screenshot / Video / Commit / Build / Release / Verification。
- 「這個已經測過」要對應到 `Evidence #1827 · Test Run · Commit abc123 · Passed`，而不是一句自然語言。

### 4.14 Storage 低耦合

```
Domain → Repository / Storage Interface → SQL / Document / Vector / Object Storage / Git / 自訂 Adapter
```

- Vector DB 只用在 Semantic Retrieval 和 Memory Search。
- **工程模型不等於 Vector DB**，兩者必須分開。
- 不同 Adapter 的能力可以不同，但 Domain Model 不能被綁死。

> 以下 4.15–4.27 來自 `cyanprint.md` 的前身討論。

### 4.15 Block 的分層與 Port

| 層級 | 例子 | 作用 |
|---|---|---|
| 大積木（Domain / Foundation） | 美術表現、核心機制 | 定義長期穩定的邊界和接點 |
| 小積木（Block / System） | 角色動畫、傷害計算 | 可以依序施工的單元 |
| 掛載積木（Feature） | 某個關卡、某個活動 | 只透過接點接在下面兩層上 |

- Block 類型草案：`foundation / system / feature / integration`
- Block 透過 **Port** 連接：`provides` / `requires`，Port 的種類有 `data / event / service / theme / asset`，可以帶 schema。
- **接點要標準化**：只有少數幾種合法的接點，不讓每一對 Block 自己發明接法。
- 大積木**先定對外接面，再填內部**。上層只依賴接面，不鑽進內部改。大積木之間透過中介契約（配置、事件、資料描述）溝通，避免直接耦合。
- **2026-10-07 提議**：改成有類型的圖之後，Port 可以併入 Contract：`provides` / `consumes` 邊就是原本的 Port（見 10.2）。

### 4.16 三種依賴

| 類型 | 意義 |
|---|---|
| Construction Dependency | 沒有 A 就不能建 B（決定施工順序） |
| Runtime Dependency | B 執行時需要 A（和施工順序不一定相同） |
| Contract Dependency | A 提供什麼、B 消費什麼 |

例如 Entity 輸出 `EntityId / EntityState`，Combat 輸出 `DamageResult / DeathEvent`，Respawn 輸入 `DeathEvent`。如果 Blueprint 已經定義了 `DeathEvent`，AI 就不能自己另外造一個 `CharacterDeathEvent`。

### 4.17 Contract 是接縫

- 有關聯的 Block 之間必須有明確的 Contract：資料形狀（型別或 schema）、所有權、允許的依賴方向、共享點的形式（介面、事件或純資料）。
- 實作時只能照著 Contract 寫，**不能擅自修改**。Contract 不夠用時，要回到 Blueprint 去改。
- **整合策略**：先落地 Contract Block（共享型別、介面、事件，可以只是空殼），再施工依賴它的 Block；每完成一塊就檢查接縫（型別是否對得上、依賴方向、預留點是否還在）；整合失敗就停下，不能繼續往下做。
- 輔助手段：型別檢查、架構測試、import 方向檢查。

### 4.18 Definitions 與禁止隱式建立

- Semantic Blueprint 要記錄 **Definitions**（名詞的定義）和 **Ownership**，用來防止 Structural Drift。
- **禁止隱式建立**：AI 發現缺少東西時（例如沒有 `WeaponUser`），不能自己建一個，而是要停下來回報 **Blueprint Gap**，並列出選項：
  - [A] 擴充既有 Contract
  - [B] 建立新的抽象
  - [C] 加一個 Adapter
  - [D] 新增 Block
- **「缺東西」和「可以自由創造東西」是兩回事**。AI 可以提案，但不能偷偷創造新的工程語意。

### 4.19 Decision 與溝通誤差

- Blueprint 是**人和 AI 的共同語言**：`想法 → 自然語言 → AI 工程師 → Blueprint → 人類確認 → Code`。
- AI 對需求有多種理解時（例如「死亡後重新開始」可能是完全重來，也可能保留永久進度），要在 Blueprint 上產生 **⚠ Decision Required**，不能自己猜。
- Decision 的結構：

```
Decision #17
問題：武器能不能被角色以外的系統使用？
選擇：YES
原因：未來可能有 NPC / Auto Turret / Multiplayer
影響：Weapon System 必須和 Character System 解耦
狀態：LOCKED
```

- 半年後問「為什麼 Weapon 不直接拿 Player？」時，AI 能回答「因為 Decision #17」。
- Blueprint 的內容清單：Domains / Blocks / Connections / Decisions / Assumptions / Constraints / Open Questions / Future Extensions / Delivery Definition。

### 4.20 Future Constraint

- 未來的功能**不代表現在要做**，而是現在做架構決策時**必須被提醒**。
- 記憶分層範例：遊戲定位（單機 Roguelike）、長期方向（PvP）、目前狀態、架構原則（現在不做 Multiplayer、不為 PvP 過度工程化，但核心的資料、狀態、事件設計不能把 PvP 的路封死）。
- 欄位：`Future / Status / Impact / Relevant Blocks`
- 碰到相關 Block 時，Harness 會跳出提醒，讓人選擇 **[Review] [Accept] [Ignore]**。人類可以選「我願意以後再重構」，兩種選擇都合理，**重點是 AI 不能默默忘記**。

### 4.21 測試失敗分類

測試失敗時先分類，不能一律當成 code bug 一直修：

1. Implementation bug → 直接修
2. Wrong assumption
3. Blueprint conflict
4. Missing requirement
5. Contract mismatch
6. Environment issue

如果是 Blueprint 本身有歧義（例如「攻擊動畫能不能被移動取消」沒有定義），要 **STOP，回報 Blueprint decision required**，不能讓 Agent 繼續亂試。

### 4.22 Rolling Evolution：Block 版本與 Change Request

- Block 是**活的工程單位**，可以邊做邊改配置，適合邊做邊測試的時期。
- 每個 Block 都有 version、status（blueprint / implementation / verified 分開記錄）、config、future、not_doing、done_when 和 **history**。**現在的配置可以改，但歷史不能消失。**
- 新需求要先變成 **Change Request**，不能直接變成程式碼：

```
CR-023  需求：NPC 也可以使用武器
Affected:   Weapon System, Combat System
Unaffected: Save System, UI System, Map System
Required:   Weapon.owner → Entity（不再限定 Player）
Future:     保留 PvP 相容性
Re-test:    Player weapon, NPC weapon, Damage calculation
```

- **只重新排程受影響的部分**，避免「講一句話就動到前面的東西」，也避免失憶式的重構。
- 每次修改都要回答三件事：改什麼、為什麼改、會不會破壞之前的決定。
- 底層 Contract 改變時（例如 `Entity.id: int → UUID`），要先列出往上傳播的影響：幾個 Block、幾個 Contract、幾個檔案、幾組測試，給人看過之後才能動手。

### 4.23 Block 大小規則

- 理想的一塊：只做一個主要決策或一個可驗證的目標，`done_when` 能很快檢查完，不同時跨越多個主要邊界。
- **太大的徵兆**：內部有多個可以獨立預留的擴展點、一次會動到多條依賴鏈、說不清楚這塊在做什麼（例如改了 37 個檔案、5 個子系統）→ 建議拆分。
- **太小的徵兆**：離開前後的 Block 就無法理解、沒有獨立的完成定義、整合比實作還費工、總是和其他塊一起施工 → 建議合併。
- Block 大小不是固定的，會隨著對架構的理解而調整。

### 4.24 Boundary（施工範圍）

- Block 可以宣告 `allowed` / `forbidden` 路徑。越界修改時觸發 **BLOCK VIOLATION**，並指出被改的檔案屬於哪個 Block。
- 使用者有修正過：Boundary 只是其中一個機制，TealPrint 的本質是**記憶庫加上能溝通的 AI 工程師**，不只是權限模型。
- **2026-10-07 更新**：越界修改不再退回。改到的也是積木，依積木管理處理：在積木圖上顯示並提醒，預設 Policy 是不過問、事後提示（見 9.4）。

### 4.25 Scheduler 是程式，不是 LLM

- 施工順序由確定性的程式決定（依賴都已完成、必要的 Port 都已連接），**AI 沒有權力決定先做哪一塊**。
- Builder 一次只拿到：目前的 Block、可用的 Contract、Do Not 清單、Allowed Files、Done When。
- 要重新排序，必須回到 Blueprint 去編輯。
- **2026-10-07 更新**：依賴順序仍由程式保證；Agent 在 Policy 允許的範圍內有排程判斷權（預設只限平行化，執行時提示，可以關閉）。

### 4.26 Delivery 分級（補充 4.11）

- 預設等級：**Prototype**（Code + 基本測試）/ **Development Complete**（加上 Unit、Integration、Lint、Type check、Commit）/ **Production Ready**（再加上 Security、Migration、Logging、Monitoring、Docs、Release、Deploy、Smoke test）。
- 也可以逐項勾選。**Phase 是 Schedule Task，Delivery 是這一期的完成條件組合。**
- Block 的狀態推進：`Planned → Implemented → Tested → Reviewed → Committed → Released → Deployed → Verified`。

### 4.27 四層核心資料

```
PROJECT MEMORY（長期方向 / 背景 / 未來可能性）
   ↓
BLUEPRINT（Blocks / Connections / Decisions / Constraints）
   ↓
SCHEDULE（這次做哪些 Phase、順序、範圍）
   ↓
DELIVERY（這一期做到什麼程度）
   ↓
回寫 Memory ↺
```

AI Engineer 貫穿這四層。之後要接 GPT、Claude、OpenHands 或自己寫的 Agent，都只是「聘請不同的工程師來使用這套工程系統」。

---

## 5. 整體架構

```
                    TealPrint
                        │
                Engineering Harness
                        │
        ┌───────────────┼────────────────┐
     Blueprint        Memory          Capability
        └───────┬───────┴───────┬────────┘
            Dependency       Contract
                └───────┬───────┘
                    ChangeSet
                        ↓
                      Scope
                        ↓
                      Tasks
                        ↓
                   AI Engineer
                        ↓
                 Test / Evidence
                        ↓
                     Delivery
                        ↓
                Engineering Event
                        ↓
                 Blueprint Update
                        ↓
                  Control Loop ↺
```

---

## 6. Self-Hosting

```
TealPrint Harness ──manages──▶ TealPrint ──contains──▶ TealPrint Harness
```

TealPrint 自己的 Block、Dependency、Contract、Memory、Blueprint、ChangeSet、Task、Scope、Evidence、Delivery、Engineering Event，全部都是真實的 TealPrint 資料。

TealPrint 用自己的 Harness 來建造、測試、審查、發布自己，發現架構問題後再修改自己。

---

## 7. 發展方向（2026-10-06 補充）

### 7.1 一鍵啟用的本地安裝服務

- TealPrint 要能以**本地服務**的形式安裝，一鍵就能啟用。
- Harness 跑在使用者自己的機器上，工程狀態、Memory 和 Evidence 都存在本地。

### 7.2 借鑑 Letta AI：有自己思考的 Harness

- Harness 不只是被動的流程管線，而是一個**有狀態、有自己思考的 Agent**（參考 Letta / MemGPT 的 stateful agent 概念）。
- 透過 LLM 的思考，Harness 會**逐漸構築自己的「神經」和長期記憶**。它會隨著使用累積對專案的理解，而不是每次都從頭開始。
- 可以參考的 Letta 概念：
  - 分層記憶：常駐在 context 中的 core memory，加上外部的 archival / recall memory
  - Agent 透過工具**自己編輯記憶**
  - 背景思考（sleep-time agent）：在空閒時整理和鞏固記憶
  - Agent 狀態持久化，以 server 的形式長期運行

### 7.3 前身討論中的實作建議（僅供參考，未定案）

> 技術選型已被第 9 節的決策取代：語言改用 Go，介面改成 Wails 桌面程式。

- **先做核心，再做 UI**：第一行 code 應該是 Blueprint State、Decision / Communication Loop 和 Delivery State Machine。Planner、Coding Agent、Git、Test Runner 都只是接上去的執行器。
- 最小組合：Planner → Blueprint（人可以改）→ Lock → Scheduler → Builder → Validator。一個 Planner 加一個 Builder 就夠，不需要 multi-agent。
- 驗證用的案例：做一個 Todo API（Setup → Data Model → Repository → Service → REST），**故意在中途插入 Authentication**，確認 Harness 能局部重排，而不是全部重寫。
- 當時建議的技術：Next.js + React Flow（Blueprint UI）、SQLite、Git；Agent 工具有 read/write/edit_file、run_command、run_tests、git_diff。
- Block 和 Port 的 TypeScript 型別草案見 `cyanprint.md` 第 613–670 行。

---

## 8. 未決問題

打勾的已經在第 9 節有了決定，其餘還要繼續討論：

1. ✅ **名稱**：確定叫 TealPrint，CyanPrint 是前身名稱。
2. ✅ **Block 和 code 的對應**：Block 透過 Connect 連到對象，由 Resolver 解析；程式碼的變更用 stash 式的變更集記錄，歸屬到 Block（見 9.2）。
3. 🔶 **Dependency 的來源**：依賴是圖裡有類型的邊（9.4）；程式碼 Resolver 的靜態分析（例如 Go import）怎麼用來偵測漂移，還要細化。
4. ✅ **Contract 的形式**：依 Resolver 決定，每種 Resolver 提供自己的格式和驗證（9.4）。
5. ✅ **Capability**：定義成可插拔的能力，也就是擴充機制（9.4）。
6. 🔶 **Engineering Event**：確定採用事件溯源（9.4）；事件的粒度和命名規範還要定（10.10）。
7. ✅ **Self-Hosting 的 bootstrap**：M0–M2 由 Claude Code 直接照本文件開發，M3 起切換成由 TealPrint 管理自己（見 10.8）。
8. ✅ **MVP 範圍**：見 9.3。
9. ✅ **「神經」的具體意義**：本地模型是「種子」，在 cowork 過程中從和 LLM 的對談與互動中蒸餾成長（見 9.1）。
10. 🔶 **自主記憶和可驗證性之間的張力**：v1 先把互動結構化地記錄下來，不訓練；蒸餾出來的東西怎麼審查，留到蒸餾階段再定。
11. ✅ **本地服務的形態**：Wails 桌面程式，v1 只做 Windows；施工交給 Claude Code。
12. ✅ **和 Letta 的關係**：只借鑑概念，用 Go 自己實作。

---

## 9. 規劃決策紀錄（2026-10-06 問答）

### 9.1 產品與環境

| 項目 | 決定 |
|---|---|
| 第一個使用者 | 先自己用，架構預留給外部使用 |
| 第一個管理的專案 | TealPrint 自己（第一天就 self-hosting） |
| 專案性質 | Harness Agent。筆記裡的遊戲只是舉例 |
| 開發語言 | Go（考量效能） |
| 誰寫程式 | 幾乎全部由 AI 寫，使用者負責決策和審查，所以要先定好「積木呈現方式」（10.7） |
| Coding Agent | Claude Code |
| 可用的 LLM | Claude API key、Claude 訂閱方案 |
| 施工 | TealPrint 指揮 Claude Code 施工 |
| TealPrint 自己的思考 | 低耦合的 LLM 層，像 OpenRouter 一樣可以隨時切換 provider |
| 本地模型 | 「種子」：在 cowork 過程中，從和 LLM 的對談與互動中蒸餾，逐漸長成專案自己的模型 |
| 蒸餾時程 | v1 只收集資料，訓練放到後面的階段 |
| 介面 | 桌面程式，用 Wails（Go 後端 + React 前端） |
| 平台 | v1 只做 Windows |
| 運作方式 | 預設在 App 開著時運作；有相關工作需要處理時先請求允許；可以在設定裡開啟「關閉狀態也能被喚醒」 |
| Letta | 只借鑑概念，用 Go 自己實作 |
| 走向 | ~~核心開源 + 商業版~~ → 2026-10-07 改為商業授權、不開源（見 9.4） |
| 時程 | 沒有固定日期，希望越快越好 |

### 9.2 儲存與版本控制

| 項目 | 決定 |
|---|---|
| 積木狀態格式 | TealPrint 專用的內部格式（只有 TealPrint 讀寫），可以隨時匯出成人看得懂的格式 |
| 存放位置 | 預設在 TealPrint 自己的資料夾；透過低耦合的 Storage Adapter，可以改用其他儲存方式 |
| 版本控制 | 自己實作類似 Git 的版本控制，粒度是 Block（Git 做不到單一 Block 回滾）：有版本紀錄（版本單位後來命名為 Revision，見 9.4），可以回滾、變更、迭代、查看歷史 |
| 回滾範圍 | 依照 depends 標記受影響的範圍，一起回滾（細節：預設勾選一起回滾，由你確認，見 9.4） |
| 程式碼變更 | 用 Git stash 式的變更集管理，每次施工的變更歸屬到對應的 Block |
| 和 Git 的關係 | 並存。TealPrint 管 Block 層的歷史和單一 Block 回滾，結果寫回工作目錄後照常 commit 到 Git |
| Connect / Resolver | Block 透過 Connect 連到外部對象，由 Resolver 解析 |
| v1 的 Resolver | 程式碼（獨立的 code resolver，要理解語法和依賴）、文字文件、資料庫 |

### 9.3 v1 範圍

**v1 要有：**
- 積木圖的檢視與編輯
- ChangeSet + 影響分析 + 批准
- 交給 Claude Code 施工
- 測試與施工程度的批准
- Phase 與 Delivery 多選
- 每個 Block 的對話介面
- 記憶與未來方向提醒
- 記錄蒸餾資料
- Definitions（名詞表）（2026-10-07 加入）
- 測試失敗分類（2026-10-07 加入）

**放到 v2 之後：**
- 完整的 Evidence（Log、截圖、影片、Build、Release 紀錄）。v1 只保留測試結果和施工程度的批准紀錄。*（這是我對你回答的解讀，有誤請指正）*
- 蒸餾訓練、本地模型
- macOS、Linux

### 9.4 第二輪決策（2026-10-07 問答；部分已被 9.6 更新，衝突時以 9.6 為準）

使用者明確要求的最高原則：**低耦合、結構上的擴充性**。

**架構骨幹**

| 項目 | 決定 |
|---|---|
| 程序架構 | 核心是獨立的本地服務（Go），對外提供 API；Wails 桌面程式、MCP、之後的 CLI 和 VS Code 擴充都是客戶端 |
| API 協定 | 本機 HTTP + JSON，加上本機 token 驗證；MCP 也走 HTTP |
| 狀態模型 | 事件溯源：不可變的事件是唯一源頭；Block 狀態、歷史、互動紀錄、Engineering Event 都是從事件推導出來的視圖 |
| 關係模型 | 統一成有類型的圖：Block、Contract、程式碼、文件、Decision… 都是節點，所有關係都是有類型的邊；外部節點由 Resolver 解析 |
| 類型系統 | 可註冊：節點類型、邊類型都是資料，可以新增、帶版本；核心只內建少數基本型，領域專用的類型由 profile 或插件提供 |
| Capability | 定義成可插拔的能力（Resolver、Builder、LLM Provider、Storage…）。v1 用 Go interface 編譯在一起，介面設計成之後能換成外部程序插件 |
| Contract | 獨立、有版本的節點，由提供方擁有並實作；使用方只依賴 Contract，不直接依賴提供方 |
| Contract 格式 | 依 Resolver 決定：程式碼用型別和介面、資料庫用 schema、資料用 JSON Schema；核心只管版本和依賴 |
| 預設儲存 | 混合：SQLite 存事件和索引，大型內容（程式碼快照、patch、圖片等）用內容雜湊存成檔案。要盡量貼近多模態處理，RAG 不能變成累積的毛病（見 9.5） |

**名詞與流程**

| 項目 | 決定 |
|---|---|
| 顏色 | 顏色 = 修改程度（🔵 小幅、🟡 明顯、🔴 重構或高風險）；直接或間接受影響用線條區分；回滾等其他狀態用圖示。之後要改成更細的色碼刻度，所以顏色對應做成可設定的資料 |
| Request / ChangeSet | 分兩段：Request 是原始意圖（保留原話），ChangeSet 是分析後的提案；一個 Request 可以有多個版本的 ChangeSet |
| 版本單位 | Block 的版本叫 **Revision**，Commit 只指 Git commit。施工程度沒勾 Commit 時，Revision 不對應 Git commit |
| Definitions | 放進 v1：名詞是圖裡的節點，施工時跟著 context 交給 Claude Code；AI 用到未定義的名詞要先提案 |
| 測試失敗分類 | 放進 v1：只有實作錯誤會讓 Claude Code 自動重試，其他類型停下來回到 Blueprint |

**確認機制（Policy）**

| 項目 | 決定 |
|---|---|
| Policy | 所有確認點用同一組設定：不過問、事後提示、影響重大才確認、每次確認。各確認點的預設值不同，可以在設定裡調整，也能針對個別 Block 覆寫 |
| 越界修改 | 不退回。改到的也是積木，依積木管理處理：在積木圖上顯示並提醒；預設不過問、事後提示 |
| 外部修改 | 偵測後建議歸屬，你確認後補登成 ChangeSet；也可以選擇退回 |
| 回滾範圍 | 依賴的 Block 會被標記、預設勾選一起回滾，由你確認 |
| 記憶 | 兩層：AI 先記成未確認的筆記；得到正回饋（之後的施工繼續沿用、你沒有異議，或你提出修改）後，逐漸晉升成長期記憶並用於學習。Decision、Constraint、Future Direction 也一樣，預設影響重大才確認 |
| 指令權限 | Claude Code 在專案內完全授權，但每個動作都留下紀錄，紀錄不可竄改 |
| 共用檔案 | 宣告成共用節點，任何 Block 都能改；變更集逐段歸屬，單一 Block 回滾只撤回自己的段落 |
| 排程 | 基本上一次一個施工任務，之後由記憶逐漸優化。Agent 有排程判斷權，範圍是桌面程式裡可以調整的設定（關閉、只限平行化、也能調整順序），預設只限平行化，執行時提示 |

**執行環境與發布**

| 項目 | 決定 |
|---|---|
| 背景運作 | 預設隨 App 結束（進行中的施工先做完）；設定裡可以開啟常駐，需要時用系統匣通知 |
| Wails | v3（beta） |
| 自我託管 | 穩定版管理開發版；開發版通過施工批准、建置成功後，才升級成新的穩定版 |
| 匯出匯入 | 匯出 + 匯入 + 版本遷移，遷移前自動備份 |
| Git 分支 | v1 只支援單一分支，偵測到切換分支就暫停並提醒；事件和資料結構預留分支 |
| 授權 | **商業授權，不開源**。主要功能可以限時免費體驗，之後要購買或訂閱才能開啟全部功能 |

### 9.5 由決策推導出的設計原則

1. **核心只懂三件事：事件、有類型的圖、Policy**。其他意義都由可註冊的類型和 Capability 提供，這是低耦合與擴充性的基礎。
2. **事件是唯一源頭**：Block 狀態、歷史、互動紀錄（蒸餾資料）、Engineering Event、搜尋索引都是可以從事件重建的投影。
3. **RAG 不累積毛病**（v1 不做向量索引，見 9.6）：向量索引只是投影，綁定節點的版本；節點改版或封存時索引跟著失效，隨時可以重建。檢索先用圖的結構縮小範圍，再用語意相似度。背景的記憶整理負責去重、合併和淘汰。
4. **多模態**：圖片、影片、音訊、patch 這類大型內容用內容雜湊存成物件，由節點引用；沒有被引用的物件可以回收。
5. **紀錄不可竄改**：事件日誌只增不改，用雜湊鏈串起來，竄改可以被偵測。
6. **人的控制靠 Policy，不靠寫死的流程**：每個確認點的嚴格程度都可以調整。

### 9.6 第三輪決策（2026-10-07 問答）

**授權**

| 項目 | 決定 |
|---|---|
| 驗證方式 | 線上啟用 + 離線寬限期 |
| 試用期 | 3 天 |
| 試用刷新 | 到期後可以上線刷新試用期，刷新有冷卻時間（先定 24 小時，之後可以調整） |
| 到期期間 | 唯讀 + 可匯出：可以看圖、歷史和記憶，也能匯出；不能施工或修改 |
| 時程 | v1 之後、對外販售前；現在只在架構上預留 license 模組和功能開關 |

**模型與流程**

| 項目 | 決定 |
|---|---|
| Port | 併入 Contract：`provides` / `consumes` 邊就是原本的 Port |
| Scope | 每次改動的「多選群組」：由當次的改動判定涵蓋哪些 Block（TealPrint 提出、你可以調整）。經常一起被改的群組，之後可能被整合成一塊積木 |
| 部分批准 | 自動帶入依賴：批准某個修改時，它依賴的修改會自動勾選；堅持退回的話就一起退回或重新規劃 |
| Block 拆分與合併 | 記錄血統：舊的變更段落依血統對應到新的 Block |
| 需求理解 | TealPrint 優先，施工端的 LLM 輔助；視情況可以改由 LLM 優先，由 TealPrint 的正回饋和記憶決定 |
| 事件粒度 | 兩層：領域事件 + 施工動作串流（Claude Code 的每個工具呼叫、每次檔案寫入），都不可竄改、用 ID 互相連結 |
| 檢索 | 圖查詢 + 全文檢索 + 名詞表別名 + LLM 小範圍判斷；v1 不做向量索引 |

**Focus 與確認方式**

| 項目 | 決定 |
|---|---|
| Policy 預設 | 由 TealPrint 的記憶決定，通常只有重大變更才需要批准；安全網是每次變動都可追溯、可回滾。「重大」的預設定義：出現 🔴、改到 Contract，或影響 5 個以上的 Block |
| Policy 自動調整 | 記憶自動放寬或收緊 Policy 時，事後提示，可以一鍵恢復 |
| Focus | 你最近幾次提到、介入修改，以及手動操作過的部分（包含手動設定和一切手動的部分）。Focus 內以你的決策優先；Focus 外是交給 AI 決定、相對不重要的事 |
| 回饋 | 一次提示可以讓多個有關聯（或有依賴）的積木同時得到確認回饋 |
| 永遠由你決定 | 回滾；你手動設定或關閉的東西。AI 的改動只要會影響 Focus 或你的手動設定，一律要確認 |
| 確認方式 | 問題式確認（像這次的 Questions），盡量指出是哪個積木 |
| 半透明積木 | 未經你確認的暫定變更。每個變更都標記是誰做的（你、TealPrint AI、Claude Code）；不是你決定的變更在積木圖上是半透明，經你校正（確認、修改或回滾）後才變實心 |
| API 驗證 | 用「標記比對」取代複雜的權限：核心依連線來源標記每個變更是誰做的（每個客戶端各有身分）；Claude Code 送來的變更和「批准」一律只會產生半透明的暫定狀態 |

**這輪推導出的原則**

7. **批准是例外，可回滾是常態**：大多數變更不先問你，靠可追溯和可回滾保證安全；只有重大變更、Focus 內，或碰到你手動設定的地方才會問你。
8. **你的注意力就是優先權**：你最近碰過的地方（Focus）由你決定，其他地方交給 AI，並用半透明標出 AI 自己做的決定。

### 9.7 第四輪（2026-10-07）：立體積木與漂移

**積木圖要做成立體的**，不是平面的積木展示（細節見 9.8）。

**漂移一定會發生**。它不是錯誤，而是圖紙和實際施工之間的正常落差；重點是讓你看得到、可以處理。

| 情況 | 代表什麼 | 怎麼呈現與處理 |
|---|---|---|
| 圖紙有、實際沒有，**還沒施工** | 正常，還在規劃中 | 以「只有圖紙」的狀態顯示 |
| 圖紙有、實際沒有，**已標記施工** | 積木有缺塊，或遇到施工障礙 | 積木上有按鈕，打開提示視窗說明問題；視窗裡載入選項讓你選擇或輸入，就像 Questions |
| 實際有、圖紙沒有 | 可能是多出來的東西 | 自動產生半透明的圖紙積木讓你知道；想處理就處理，不處理而繼續施工，它就變成確定項目，不再半透明 |

- **和 Focus 的關係（我的推論，待確認）**：多出來的東西如果碰到 Focus 或你的手動設定，依 9.6 仍然要問題式確認，不會因為繼續施工就自動確定。

**積木的狀態外觀（已確認：用線條區分）**：整體風格是半透明的玻璃感（9.8），所以不用「實心 vs 半透明」區分，改用線條區分：

| 狀態 | 外觀 |
|---|---|
| 已確認 | 線條明亮清楚，有電流流動 |
| 暫定（未經你確認，或圖紙上沒有的多出來部分） | 線條本身半透明、淡掉，沒有電流 |
| 只有圖紙（還沒施工） | 虛線框，沒有填色 |
| 缺塊／施工障礙 | 缺一角，加上 ⚠ 提示按鈕 |
| Focus | 外圈光暈標記 |
| 修改程度 | 線條顏色（🔵🟡🔴，色碼刻度可設定） |

### 9.8 立體積木（2026-10-07）

| 項目 | 決定 |
|---|---|
| 高度 | 上下疊表示依賴關係；越核心越底層，近期處理、建在上面的積木在較高處 |
| Focus | Focus 中的積木會被標記出來，方便點選和操作 |
| 平面視圖 | 立體為主，可以切換成平面 |
| 風格 | 乾淨的顏色與線條，帶一點電流流動的特效；大部分是半透明、沒有實心；用線條表現的半透明是真正的半透明 |
| 漂移偵測 | 用 Go 工具確定性比對依賴、Contract、歸屬；名詞類的不一致由 LLM 輔助判斷，結果是半透明的暫定狀態 |
| 打開內部 | 可以：點兩下大積木，鏡頭飛進去看到裡面的小積木，外層變淡；可以一層層往下 |
| Focus 淡出 | 交給記憶調整，每個積木有自己的 Focus 標記。效能考量：Focus 分數存在投影裡，事件發生時只更新相關的積木，淡出在讀取時用衰減公式計算，不定期掃描全部 |
| 3D 技術 | Three.js + React Three Fiber（WebGL2），兼顧效能和可靠性；做法見 10.11 |

### 9.9 流暢度與漸進載入（2026-10-07）

- 積木的施工與各種動作都要用 loading（漸進）的方式呈現，**不能有卡頓感**。
- **先有積木可以互動**，詳細內容之後再載入。先顯示的是簡單的資料結構（可以用數學表示或資料集）。
- 要同時考慮**正確性、效能和使用者體驗**。設計見 10.12。

| 項目 | 決定 |
|---|---|
| 施工呈現 | 簡易的圓餅進度（順時鐘填滿），搭配積木發光特效 |
| 骨架格式 | 先用 JSON，量測後再決定要不要改成二進位 |
| 即時更新 | 核心用 SSE 推送增量更新，畫面用 HTTP 送出命令 |
| 積木位置 | 位置穩定；手動擺放的不動；其他積木會漸漸往核心功能積木靠近，但保持距離、不會真的貼上 |

---

## 10. v1 實作規劃（草案 v2，2026-10-07 依 9.4 改寫）

### 10.1 架構總覽

```
客戶端
  ├─ Wails 桌面程式（v3，React；立體積木圖用 Three.js + React Three Fiber）
  ├─ Claude Code（透過 MCP）
  └─ 之後：CLI、VS Code 擴充
        │
        │  本機 HTTP + JSON（token 驗證）；MCP 也走 HTTP
        ▼
TealPrint Core（獨立的本地服務，Go）
  ├─ api         對外 API，唯一入口
  ├─ engine      處理命令；所有修改都變成事件
  ├─ events      事件日誌：只增不改、雜湊鏈，唯一源頭
  ├─ projection  從事件推導的視圖：Block 狀態、歷史、互動紀錄、搜尋索引
  ├─ graph       有類型的圖與影響分析
  ├─ types       類型註冊表（節點類型、邊類型、顏色刻度…）
  ├─ policy      確認機制
  ├─ vcs         Revision、逐段歸屬的變更集、單一 Block 回滾
  ├─ scheduler   施工排程
  ├─ memory      兩層記憶與正回饋晉升
  ├─ license     授權與試用期（里程碑待定）
  └─ Capability（可插拔；v1 是 Go interface）
       ├─ resolver  code（Go）/ text / database
       ├─ builder   Claude Code
       ├─ llm       Anthropic / OpenAI 相容（OpenRouter、Ollama…）
       └─ store     預設：SQLite（事件、索引）+ 內容雜湊物件檔（大型與多模態內容）
        │
        ▼
專案工作目錄（Git）
```

**「只有 TealPrint 能讀寫」由 `api` + `engine` 保證**：所有客戶端都只能透過 API 送出命令，engine 把命令變成事件，沒有其他寫入路徑。

### 10.2 核心資料模型：有類型的圖 + 事件

- **節點**：`id`、`type`（來自類型註冊表）、屬性、Revision
- **邊**：`id`、`type`、`from`、`to`、屬性

v1 內建的基本類型（都可以擴充）：

| 節點類型 | 說明 |
|---|---|
| Block | 設計單位，可以用 `contains` 一層層往下拆 |
| Contract | 有版本的介面，格式由 Resolver 決定 |
| Definition | 名詞表裡的一個名詞 |
| Decision / Constraint / FutureDirection | 工程記憶 |
| Note | AI 的未確認筆記，靠正回饋晉升 |
| Artifact | 外部對象（程式碼、文件、資料庫），由 Resolver 解析 |

| 邊類型 | 說明 |
|---|---|
| `contains` | Block 的上下層 |
| `depends_on` | 施工依賴（沒有 A 就不能建 B） |
| `uses_at_runtime` | 執行時依賴 |
| `provides` / `consumes` | Block 提供或使用某個 Contract |
| `binds` | Block 對應到哪些 Artifact |
| `shares` | 共用的 Artifact（例如 go.mod） |
| `defines` / `constrains` / `decided_by` / `anticipates` | 把記憶掛到節點上 |

- **Port 已併入 Contract**（9.6）：`provides` / `consumes` 邊就是原本的 Port，Port 的種類改由 Contract 的類型表示。
- **Scope**（9.6）：每次改動的多選群組，由當次的改動判定、你可以調整；越界不退回，Scope 用來比對和提醒。經常一起被改的群組，會被提議整合成一塊積木。
- **Focus**（9.6）：你最近提到、介入修改或手動操作過的節點，是 Policy 判斷要不要問你的依據之一。
- **暫定狀態**（9.6）：每個節點和變更都帶著「是誰做的」標記；未經你確認的變更是暫定狀態，在積木圖上半透明。
- **流程物件**（也是從事件推導出來的）：Request、ChangeSet、Phase、Delivery、Task、Revision、TestRun。
- **事件範例**：`RequestCreated`、`ChangeSetProposed`、`ChangeSetApproved`、`TaskStarted`、`ToolActionRecorded`、`HunksAttributed`、`TestRunCompleted`、`FailureClassified`、`RevisionCreated`、`RollbackPerformed`、`ExternalChangeDetected`、`NotePromoted`、`BlockSplit` / `BlockMerged`（記錄血統）、`PolicyChanged`。

### 10.3 Revision 與變更歸屬

```
施工前快照 → Claude Code 修改 → diff → 變更集（逐段）→ 歸屬到 Block（共用檔案逐段標記）
                                                  │
         Revision = 圖的變化 + 變更集 +（有勾 Commit 時）對應的 Git commit
```

- **單一 Block 回滾**：撤回這個 Block 的變更段落和圖的變化，產生新的 Revision；歷史只增不刪。
- **依賴標記**：依賴被回滾內容的 Block，或之後碰到同一段程式碼的變更，會被標記並預設勾選一起回滾，由你確認。
- **外部修改**：偵測工作目錄裡不是經過 TealPrint 的變更 → 建議歸屬 → 你確認後補登成 ChangeSet。
- **Block 拆分或合併**（9.6）：記錄成事件並保留血統，舊的變更段落依血統對應到新的 Block。
- **和 Git 並存**：回滾結果寫回工作目錄，照常 commit，不改寫 Git 歷史；v1 只支援單一分支。
- 參考：Pijul、Darcs 這類以 patch 為單位的版本控制。

### 10.4 施工流程

1. **Request** → TealPrint 理解需求，產生 ChangeSet；有歧義時產生 Decision Required，遇到未定義的名詞時提出 Definition。
2. **批准**（依 Policy：通常只有重大變更、Focus 內，或碰到你手動設定的才會問你）。部分批准時自動帶入依賴。
3. **Scheduler** 取出 Task：依賴順序由程式保證；Agent 可以在 Policy 允許的範圍內平行化。
4. **準備 context**：Block、Contract、Definitions、Decision、Future 提醒、Done When。
5. **施工前快照**；用 headless 模式啟動 Claude Code（專案內完全授權），透過 MCP 連到核心。
6. Claude Code 的每個動作都寫進**不可竄改的事件日誌**。
7. **施工後 diff**：變更逐段歸屬；改到 Scope 外的 Block 時，在積木圖上顯示並依 Policy 處理。
8. **測試與失敗分類**：實作錯誤 → 自動重試；其他類型 → 停下來回到 Blueprint。
9. **施工結果** → Revision（你確認之前是半透明的暫定狀態）→ 依 Policy 由你確認，或靠正回饋轉成確定 →（有勾 Commit 時）Git commit → 更新圖和記憶。

**需求理解（9.6）：TealPrint 優先，施工端的 LLM 輔助。** Claude Code 拿到結構化的 context，必要時附上原話當參考；理解不一致時提出問題，而不是自己決定。哪一方優先，之後由正回饋和記憶調整。

MCP 工具草案：`get_task_context`、`get_definitions`、`list_contracts`、`report_progress`、`raise_blueprint_gap`、`raise_decision_required`、`propose_definition`。

### 10.5 LLM Gateway

- 是 Capability 的一種。每種任務可以在設定裡指定不同的模型（規劃、影響說明、記憶整理…）。
- v1 的實作：Anthropic（官方 Go SDK），以及 OpenAI 相容介面（同時涵蓋 OpenRouter、Ollama 等）。
- 所有 LLM 呼叫都經過 Gateway，自動記成事件並統計用量。
- **原則**：影響範圍、施工順序的基準由程式計算；LLM 負責理解需求、提出方案和說明。

### 10.6 記憶與蒸餾資料

- **兩層記憶**：Note（未確認）→ 正回饋 → 長期記憶。正回饋包括：之後的施工繼續沿用、你沒有異議、你提出修改（修改後的版本晉升）。
- 晉升和被撤回的紀錄，本身就是蒸餾的訓練訊號。
- 互動紀錄是事件日誌的投影；「人的決策」和「LLM 的輸出」分開標記（原因見 10.9）。
- v1 只收集、不訓練；檢索遵守 9.5 的 RAG 原則。

### 10.7 v1 的積木呈現方式

> **2026-10-07 更新**：積木圖改成立體為主、可切換平面（9.7、9.8）。以下的平面草圖只用來示意每個畫面要呈現的資訊。

**主畫面**：左邊是積木圖，右邊是選中 Block 的面板。

```
TealPrint ─ 專案：TealPrint                      Phase 1 ▾    Claude Code：待命
[ 積木圖 ]  [ Request / ChangeSet ]  [ 分期與交付 ]  [ 記憶 ]  [ 歷史 ]
──────────────────────────────────────────────┬───────────────────────────────
                                              │ vcs                     rev 3
   +---------+         +---------+            │ 狀態：施工中     修改程度：🟡
   |  model  |-------->|  store  |            │
   +----+----+         +----+----+            │ ▸ 定義
        |                   |                 │ ▸ Contract  provides: vcs.Rollback v2
        v                   v                 │ ▸ Artifact  code: internal/vcs/**
   +---------+         +---------+            │ ▸ 名詞      Revision、變更段落
   |  graph  |-------->|   vcs   | (Y)        │ ▸ 記憶      Decision #3 / ⚠ Future: 團隊同步
   +---------+         +---------+            │ ▸ 歷史      3 revisions
                                              │ ▸ 對話
                                              │   你：回滾時要能先預覽受影響的 Block
                                              │   TealPrint：這會動到 graph 的 Contract…
```

**Block 卡片**：直接受影響的連線用實線，間接受影響用虛線。

```
+-- vcs ------------------------ rev 3 --+   (Y) 修改程度的顏色（色碼刻度可設定）
| system / building                      |   ← 類型 / 狀態
| provides: vcs.Rollback v2              |   ← 提供的 Contract
| consumes: store.Blob v1                |   ← 使用的 Contract（版本不合會標示）
| tests 12/12 ok          [!] future     |   ← 測試結果 / 有相關的未來方向提醒
+----------------------------------------+
```

**Request 與 ChangeSet 審查**：可以單個、按層、成組或全部批准。

```
Request #031「回滾時要能先預覽受影響的 Block」（原話保留）
└─ ChangeSet #012 v2       風險：中    需要：vcs.Rollback Contract v2

  🟡 vcs        明顯修改   新增 PreviewRollback()     [批准] [退回]
  🔵 graph      小幅修改   新增反向依賴查詢             [批准] [退回]
  🔵 frontend   小幅修改   回滾預覽畫面                 [批准] [退回]

  ⚠ Future Direction：團隊同步
    回滾預覽的資料之後要能跨機器同步，建議不要依賴本機路徑。
    [Review]  [Accept]  [Ignore]

  [ 全部批准 ]  [ 批准選取 ]  [ 退回並補充說明 ]
```

**施工與批准**（進度用順時鐘填滿的圓餅加上積木發光呈現，見 9.9）：

```
施工中：vcs ─ Task 2/3                      Claude Code（headless，完全授權）
  ✓ 施工前快照
  ✓ 修改 internal/vcs/rollback.go（+84 −12）
  ⚠ 改到 Scope 外：internal/store/blob.go → 歸屬到 store，已記錄（事後提示）
  ✗ 測試 go test ./internal/vcs/...   11/12
     失敗分類：實作錯誤 → 自動重試（1/3）
  ✓ 重試後 12/12 通過

這一期的施工程度
  [x] 實作   [x] 測試   [ ] Commit   [ ] 發布

  [ 批准並建立 Revision ]  [ 退回重做 ]  [ 回到 Blueprint 修正 ]
```

**歷史與回滾**：回滾狀態用圖示，不佔用顏色。

```
vcs 的歷史
  rev 3  ChangeSet #012  回滾預覽          ← 目前
  rev 2  ChangeSet #009  逐段歸屬的變更集
  rev 1  建立

回滾 vcs 到 rev 2 的影響
  ↺   vcs        回到 rev 2（撤回 #012 的變更段落）
  [x] frontend   用到 vcs.PreviewRollback → 已標記，預設一起回滾
  [ ] graph      #012 裡的變更和 vcs 沒有依賴 → 保留

  [ 執行回滾 ]  [ 只回滾 vcs ]  [ 取消 ]
```

**Block 對話中的 Decision Required**：

```
Block 對話：vcs
  你：回滾的時候順便把 Git 也回滾
  TealPrint：我對「把 Git 也回滾」有兩種理解：
    A  產生一個新的 Git commit，內容是回滾後的狀態（不改寫 Git 歷史）
    B  直接把 Git 歷史 reset 到對應的 commit（會改寫歷史）
  ⚠ Decision Required：選定之後會記成 Decision，以後同類問題直接引用
```

**記憶晉升**：

```
記憶
  ★ 已晉升為長期記憶：Constraint「回滾不改寫 Git 歷史」
    依據：之後 3 次施工沿用、沒有異議                 [撤回]
  ○ 未確認筆記：「store 讀取 blob 時偏好串流」      正回饋 1/3
```

### 10.8 里程碑

v1 拆成幾個里程碑，**M3 達成 self-hosting**，之後的功能都由穩定版 TealPrint 管理開發。

| 里程碑 | 內容 | 驗收 |
|---|---|---|
| **M0 骨架** | 核心服務與本機 HTTP API；事件日誌（雜湊鏈）、SQLite 與物件儲存；類型註冊表；Wails v3 外殼連上 API；匯出、匯入、版本遷移的骨架；照本文件建好 TealPrint 自己的第一份圖 | App 透過 API 看得到 TealPrint 自己的 Block；重開之後狀態能從事件完整重建 |
| **M1 積木圖** | 有類型的圖的檢視與編輯（立體為主，可切換平面）；Contract、Definition 節點；影響分析與顏色；全文檢索與名詞別名 | 修改一個 Contract，正確標出直接與間接影響 |
| **M2 Revision** | 變更集逐段歸屬、Revision、單一 Block 回滾與依賴標記；外部修改偵測；code（Go）與 text resolver | 回滾一個 Block 只撤回它的段落；手動修改會被偵測並建議歸屬 |
| **M3 施工閉環** | Request → ChangeSet → 批准 → Scheduler → Claude Code（MCP over HTTP）→ 施工紀錄 → diff 與 Scope 比對 → 測試與失敗分類 → 施工程度批准 → Revision；Policy 機制；Focus 與半透明暫定狀態；LLM Gateway（先接 Anthropic）；穩定版升級流程 | **self-hosting 切換點**：TealPrint 的下一個功能由穩定版 TealPrint 排程、交給 Claude Code 完成 |
| **M4 記憶與對話** | 兩層記憶與正回饋晉升；Decision、Constraint、Future Direction 提醒；Decision Required、Blueprint Gap；Block 對話 | 「單機 → PvP」這類方向在相關修改時會被主動提醒 |
| **M5 分期與擴充** | Phase 與 Delivery 多選；Agent 平行化判斷；provider 切換；database resolver；蒸餾資料格式；LLM 小範圍判斷的檢索；用量顯示；常駐模式與系統匣 | 一次需求拆成多期，每期勾選不同的完成程度 |
| **授權** | 授權、試用期、購買與訂閱驗證 | 里程碑待定（10.10） |

M0–M2 還沒有 Harness 可以用，所以由 Claude Code 直接照本文件開發；TealPrint 自己的圖從 M0 就開始記錄，到 M3 可以直接接手。

### 10.9 風險與注意事項

1. **完全授權的指令可以影響專案外**：刪除專案外的檔案、安裝套件、存取網路都做得到；不可竄改的紀錄只能事後追查，不能事前阻止。之後可以考慮沙盒。
2. **Claude Code 的 hook 在 headless 模式有問題回報**：PreToolUse hook 可能不觸發或來不及擋下工具，所以 TealPrint 不依賴 hook，以施工紀錄和施工後的 diff 為準。
3. **商業產品驅動使用者的 Claude Code 訂閱**：改成商業授權後這點更重要，正式販售前要確認條款。
4. **蒸餾的條款**：Anthropic 等 provider 的條款對「用模型輸出訓練其他模型」有限制，商業產品更要先確認；v1 只收集資料不受影響。
5. **試用期的防竄改**：本機 App 的試用期限容易被繞過（改系統時間、重裝），授權驗證需要設計。
6. **「沒有異議」不一定等於「同意」**：工程事實靠正回饋自動生效時，可能只是你沒注意到。用 Policy（影響重大才確認）、晉升通知和可撤回來降低風險。
7. **Wails v3 還在 beta**：鎖定版本，升級要走 ChangeSet。
8. **Go 是新嘗試，程式幾乎全由 AI 寫**：審查重心放在圖、Contract 和 Definitions，程式碼細節靠測試和 diff 檢查。

### 10.10 下一輪要決定的事

第三輪（9.6）已經處理了授權、第 10 節的提議、Policy 預設、事件粒度、API 驗證和檢索；第四輪（9.7、9.8）處理了漂移和立體積木的方向。剩下：

1. ~~**3D 技術**~~：已定，Three.js + React Three Fiber（10.11）。
2. **正回饋晉升的起始門檻**：提議起始 3 次，之後由記憶調整。
3. **本機 API 的版本相容**：提議 API 路徑帶版本號；桌面程式和核心一起發布，版本不合時提示更新。
4. **授權細節**：哪些算「主要功能」？購買和訂閱有什麼差別？（v1 之後再定）
5. **事件的命名規範**：提議用過去式命名（例如 `ChangeSetApproved`），每個事件帶 schema 版本；舊事件透過升級函式讀取，不改寫。

### 10.11 立體積木的技術方案（已確認）

**建議：Three.js + React Three Fiber，使用 WebGL2。**

**可靠性（不容易出功能錯誤）**
- **3D 畫面只負責顯示**：積木圖的資料全部來自核心，所有操作都透過和平面視圖相同的 API 命令。3D 出問題只會是畫面問題，不會弄壞資料。
- **宣告式寫法**：React Three Fiber 讓 3D 畫面跟著資料狀態自動更新，不用手動同步，少掉一大類「畫面和資料不一致」的錯誤。
- **最成熟的生態**：Three.js 從 2010 年發展至今，資料和範例最多，AI 寫出來的程式碼也最可靠。
- **用 WebGL2，不用 WebGPU**：WebGPU 比較新，在 WebView 裡的相容性風險較高。
- **鎖定版本**，升級要走 ChangeSet。

**效能**
- **按需繪製**：畫面沒有變化時不重畫；電流特效只在看得到的線條、或 Focus 中的積木上跑，App 不在前景時暫停。
- **Instancing**：同類型的積木一次畫完，減少繪製次數。
- **選擇性光暈**：只對線條做發光後製，不處理整個畫面。
- **文字標籤**只顯示鏡頭附近和選中的積木。
- **版面計算放在背景**（核心或 Web Worker），不卡畫面。
- **效能模式**：一鍵關掉光暈和電流特效；積木太多時建議切換成平面視圖。

**先避開最常見的 3D 顯示錯誤**
- **大量半透明物件的排序錯誤**：半透明物件重疊時，容易畫錯前後順序。做法：填色極淡、不寫入深度，主要資訊都放在線條上（剛好符合你要的風格）。

### 10.12 漸進載入的設計（提議）

**三層資料，由粗到細**

| 層 | 內容 | 什麼時候載入 | 大小 |
|---|---|---|---|
| 骨架 | id、類型、層級與座標、狀態（確認／暫定／只有圖紙／缺塊）、修改程度、Focus 分數、邊（誰連誰） | 開啟專案時一次載入，之後只收增量 | 每個積木幾十位元組 |
| 摘要 | 名稱、一行說明、Contract 名稱、測試與 Revision 數量 | 骨架之後在背景補上，看得到的積木優先 | 每個積木幾百位元組 |
| 細節 | 定義、Contract 內容、歷史、記憶、對話、程式碼與 diff | 點選或打開積木時才載入，邊載入邊顯示 | 不定 |

**數學表示**
- 圖用鄰接陣列表示：每個積木一個整數索引，邊是索引對；座標是向量。
- **高度（層級）= 依賴深度**：沒有依賴的積木在第 0 層，其他積木的層級 = 1 + 它所依賴積木中最高的層級。「越核心越底層」自然成立。
- 同一層的水平位置用增量版面計算：只重算受影響的積木，其他位置不動，避免整張圖跳動。
- **版面規則（9.9）**：增量的力導向版面。積木受依賴關係吸引，慢慢往核心積木靠近；同時有最小距離的斥力，所以不會貼上。手動擺放的積木固定不動。只在有變化時計算，用平滑動畫移動。

**正確性**
- **每份資料都帶版本**（事件序號或 Revision）。骨架、摘要、細節的版本不一致時，UI 會知道並補抓，不會把不同時間點的資料混在一起顯示。
- **Revision 不可變**，所以細節快取用（積木, Revision）當 key，永遠不會過時。
- **操作帶上預期的版本**：如果積木在這期間已經被改了，核心會拒絕並請 UI 更新，避免根據過時的畫面做決定。

**效能（不卡頓）**
- 資料抓取和解析放在 Web Worker，不佔用畫面執行緒。
- 大量更新分批套用到好幾個畫格，保持流暢。
- 只載入看得到、或在鏡頭附近積木的摘要與細節；**Focus 中的積木和它的鄰居會預先載入**（Focus 剛好就是預載的優先順序）。
- 核心推送增量更新，不重新載入整張圖。
- 位置改變用平滑動畫過渡，不直接跳。

**使用者體驗**
- 開啟專案後，骨架先出現，而且馬上可以操作（旋轉、選取、打開）。
- 細節載入中時，用線條的電流「充能」當載入提示，不另外放轉圈圈。
- 施工在核心執行，畫面只接收進度，不會因為施工而卡住。進度用順時鐘填滿的圓餅，加上積木發光呈現（9.9）。
- 即時更新走 SSE，命令走 HTTP；骨架先用 JSON（9.9）。
- 等待核心回應的操作，用和「半透明暫定」不同的提示，避免把「未經你確認」和「還在處理中」混在一起。

**效能目標（提議）**：骨架在 0.2 秒內出現並可以互動；互動維持 60 fps；本機的細節在 0.3 秒內開始顯示。用自動化測試量測，退步時提醒。

---

## 11. 文件審查（2026-10-07）

審查重點：**低耦合、結構上的擴充性**（使用者明確要求的設計原則），以及前後矛盾。

### 11.1 矛盾

| # | 矛盾 | 出處 |
|---|---|---|
| C1 | **顏色有兩種意思**：map.txt 前面用顏色表示影響距離（直接 🔴、間接 🟡、無影響 🔵），後面（本文件 4.9）用顏色表示修改程度與風險；10.7 的回滾畫面又拿顏色表示回滾狀態 | 4.4、4.9、10.7 |
| C2 | **Contract 放在哪裡有三種說法**：每個 Block 有自己的 Contract（4.7）、兩個 Block 之間的 Contract（4.17）、Port 帶 schema（4.15） | 4.7、4.15、4.17 |
| C3 | **Connect 和 Connection 名字太像、意思不同**：Connect 是 Block → 程式碼、文件、資料庫（由 Resolver 解析），Connection 是 Block ↔ Block 的連接 | 4.15、9.2 |
| C4 | **Change Request 和 ChangeSet 是同一件事的兩個名字** | 4.8、4.22 |
| C5 | **Commit 有兩個意思**：Block VCS 的 commit 和 Git commit。施工程度裡的「Commit」指哪一個不清楚；沒勾 Commit 時，Block Commit 裡「對應的 Git commit」會是空的 | 9.2、10.3、10.7 |
| C6 | **「本地服務、以 server 形式長期運行」和「預設只在 App 開著時運作」** | 7.1、7.2、9.1 |
| C7 | **「engine 是唯一寫入入口」，但 MCP server 是 Claude Code 另外啟動的程序**，沒辦法直接呼叫 Wails 程序裡的 engine，一定需要跨程序的 API | 10.1、10.2、10.4 |
| C8 | ~~「Go 套件 = Block」等於從 code 推導 Block，和 Block 對應那題排除的做法衝突~~ → 已修正 10.2 | 10.2 |
| C9 | **「第一天就 self-hosting」和「M3 才切換成 self-hosting」**。我的理解：M0 起記錄 Blueprint（資料層），M3 起由 TealPrint 主導開發流程（流程層） | 9.1、10.8 |
| C10 | **「AI 自己編輯記憶」（Letta）和「人類掌握批准權」**：AI 能不能不經批准就改 Decision、Constraint？ | 4.10、7.2 |
| C11 | **回滾的依賴範圍**：你的回答是「依 depends 標記、一起回滾」，10.3 寫成「由人決定一起回滾或保留」，兩者不完全一樣 | 9.2、10.3 |
| C12 | **越界修改「直接退回」和「Blueprint Gap」流程衝突**：Claude Code 有正當理由要改別的 Block（例如補一個 Contract 方法）時，直接退回會讓施工失敗，而不是走提案流程 | 4.18、10.4 |

### 11.2 不清楚的地方

| # | 問題 |
|---|---|
| U1 | **Capability** 從 map.txt 起就沒有定義 |
| U2 | **Scope** 出現在 Control Loop，但沒有定義；它和 Boundary、被批准的 Block 範圍是什麼關係？ |
| U3 | **Engineering Event、Block Commit、互動紀錄**三種紀錄互相重疊，沒有說誰才是源頭 |
| U4 | **不經過 TealPrint 的修改**（手動改 code、互動式使用 Claude Code、git pull）怎麼處理？stash 式的歸屬會失效 |
| U5 | **Git 分支**：Blueprint 存在 repo 外面，切換 Git 分支後，積木狀態和 code 會對不上 |
| U6 | **共用檔案**（go.mod、main.go、自動產生的綁定檔）屬於哪個 Block？ |
| U7 | **Block 拆分或合併後的歷史**：拆分後，舊的變更集歸誰？需要記錄 Block 的血統（lineage） |
| U8 | **部分批准**：只批准一部分 Block 時，如果被批准的修改依賴被退回的修改，ChangeSet 會不一致 |
| U9 | **自我託管時誰管誰**：Claude Code 正在改 TealPrint 的原始碼時，正在運作的是哪個版本的 TealPrint？改壞了誰來修？ |
| U10 | **內部格式改版**：TealPrint 透過 self-hosting 改了自己的資料模型後，已經存下來的積木狀態怎麼升級？ |
| U11 | **匯出之後能不能匯入**？備份、搬家、分享、格式升級都會用到 |
| U12 | **兩個 AI 的理解一致性**：TealPrint 的 LLM（Gateway）負責思考和 Block 對話，Claude Code 負責施工，兩邊對需求的理解怎麼保持一致？ |
| U13 | **Claude Code 的指令權限**：diff 檢查只看得到工作目錄的檔案變更，看不到 Claude Code 執行指令造成的其他影響 |
| U14 | **背景工作的範圍**：哪些算「需要先請求允許」的背景工作？施工到一半關掉 App 會怎樣？ |

### 11.3 擴充性與耦合的缺口

| # | 缺口 |
|---|---|
| E1 | **Block 類型、Port 種類寫死成列舉**，其中 theme、asset 是遊戲專用的，換到其他領域就得改核心 |
| E2 | **擴充點沒有統一機制**：Resolver、Storage Adapter、LLM Provider、Builder 各自說要可替換，但沒有共同的插件規格；「核心開源 + 商業版」也需要靠它來切分 |
| E3 | **前端直接用 Wails 綁定**的話，之後加 CLI、VS Code 擴充、網頁版都要再做一次 API |
| E4 | **Builder 目前只寫了 Claude Code**，沒有明確定義成可替換的介面 |
| E5 | **資料模型缺項**：Task、Scope、Definition、Assumption、Open Question、測試結果都還沒出現在 `model` 裡 |
| E6 | **之後的多人同步**：ID 和歷史的設計現在就要能支援之後的同步與合併（類似 Git remote），否則之後要重做 |

### 11.4 其他待定事項（10.10 之外）

- **Definitions（名詞表）要不要放 v1？** 它是對付結構漂移的主要工具，但目前不在 v1 範圍。
- **測試失敗分類（4.21）要不要放 v1？** 目前沒出現在里程碑裡。
- 文件小錯（開頭說明、4.7 的章節引用、4.15 的範圍標示、8.3 的用詞）→ 已修正。

### 11.5 處理狀態（2026-10-07 問答後）

- ✅ **已解決**（決定見 9.4）：C1–C8、C10–C12；U1、U3、U4、U5、U6、U9、U10、U11、U13、U14；E1–E4
- 🔶 **有提議，待確認**：
  - C9：M0 起記錄 Blueprint，M3 起由 TealPrint 主導開發流程
  - U2：Scope 的定義（10.2）
  - U7：Block 拆分、合併的血統（10.3）
  - U8：部分批准的規則（10.4）
  - U12：TealPrint 是需求理解的唯一來源（10.4）
  - E5：資料模型已依有類型的圖改寫（10.2），細節待定
  - E6：事件溯源有利於之後的同步，ID 設計待定
- 🆕 **這輪新出現的事項**：授權機制（商業授權、試用期）、完全授權的指令可能影響專案外、「沒有異議 ≠ 同意」（見 10.9、10.10）
- ✅ **第三輪（9.6）解決**：U2（Scope）、U7（血統）、U8（部分批准）、U12（需求理解）、授權機制的主要部分。仍待確認：C9、E5、E6，以及 10.10 剩下的項目

---

## 12. 變動點設計：低耦合與擴充（2026-10-07）

### 12.1 原則

- 有些技術點要實際體驗後才能定案。所以**凡是還需要體驗的決定，都放在可替換的邊界後面**：換掉它不需要動到核心或其他模組。
- 同一套邊界也是**商業化的擴充點**：付費功能、合作夥伴整合、之後的外部插件，都從這裡接進來。

### 12.2 變動點地圖

| 變動點 | v1 先用的做法 | 體驗後可能改成 | 隔離方式 |
|---|---|---|---|
| 積木版本控制的演算法 | 快照 + 逐段 diff 歸屬；回滾時遇到兩個積木改到同一段，就標記並用問題式確認問你 | 類似 Pijul 的 patch 理論，自動撤回 | `vcs` 策略介面；事件格式不綁演算法 |
| 施工者 | Claude Code（headless、stream-json、MCP） | Agent SDK、其他 coding agent、多個施工者 | Builder Capability；外部格式只在 adapter 裡轉換 |
| LLM 與提示詞 | Anthropic；每種任務一組提示詞 | 其他 provider、不同模型分工、本地模型 | LLM Gateway；提示詞是帶版本的資料，不寫死在程式裡 |
| 立體畫面 | Three.js + React Three Fiber | 其他繪圖方式、網頁版 | 畫面只吃 view-model（骨架／摘要／細節），平面和立體共用同一份 |
| 視覺規則 | 線條區分狀態、色碼、電流、圓餅進度 | 更細的色碼、不同特效 | 「狀態 → 外觀」對應表是設定資料 |
| 版面 | 力導向，靠近核心但保持距離 | 其他排列方式 | Layout 策略介面，參數可調 |
| Policy、Focus、晉升 | 固定的預設值 | 由記憶自動調整的演算法 | Policy／Memory 策略介面；參數存成設定事件 |
| 檢索 | 圖 + 全文 + 名詞別名 + LLM 小範圍判斷 | 加上向量索引 | Retrieval Capability，可以疊加多種 |
| 傳輸格式 | JSON + SSE | 二進位骨架、WebSocket | API 層的內容協商；前端透過單一 client 存取 |
| 儲存 | SQLite + 內容雜湊物件檔 | 其他資料庫、雲端同步 | Storage Adapter |
| 程式語言支援 | Go resolver | 其他語言 | Resolver Capability |
| 授權與付費功能 | 只預留 | 試用、訂閱、付費功能 | Entitlement 介面，在 Capability 註冊時檢查 |

### 12.3 讓「試了再改」變便宜的機制

1. **一個擴充點可以同時裝多個實作**，在設定裡切換，不用重新編譯。
2. **切換也是事件**：什麼時候換成什麼都有紀錄、可以回滾；體驗的結果也能變成記憶的回饋。
3. **每個擴充點都有一套合約測試**：新的實作要先通過同一套測試才能換上，換了不會壞。
4. **外部工具的格式不進核心**：Claude Code、Wails 這類外部工具的資料格式只在 adapter 裡轉換，它們改版時只需要改 adapter。
5. **所有格式都帶版本**：API、事件、內部格式、類型、提示詞都有版本，新舊可以並存和遷移。
6. **自我託管剛好適用**：TealPrint 自己的每個擴充點都是一個 Block，介面就是它的 Contract，合約測試就是它的完成條件。換實作 = 對這個 Block 提一個 ChangeSet。

### 12.4 商業擴充的接點

- **付費功能做成 Capability**，由授權模組決定要不要啟用；核心不需要知道哪些功能要付費。
- **之後開放外部程序插件**，讓合作夥伴或第三方擴充新的施工者、新的語言、新的檢索方式。
- **事件溯源 + 內容雜湊 + 全域唯一 ID**（提議用 UUIDv7，解決 E6），讓之後的多人同步和雲端服務有路可走。

## 13. 鐵則：施工標記（2026-10-09）

使用者定下的鐵則：內建 coding agent 在施工時，所有做的結果都要「標記」，讓積木關聯得到；積木要看得到標記的程式碼或實際結果，例如檔案的新增或刪除，以及有實際作為的指令（安裝、卸載套件）。

- 落實方式見 spec 第 7 節「施工標記（鐵則）」：沒有標記就不能改檔、不能安裝或卸載，指令造成的變化也要標記，否則不能結束施工。
- 標記寫進不可修改的施工動作串流，積木細節面板依施工列出，可展開看差異或輸出。

### 13.1 重複標記與移除（2026-10-09）

使用者補充：標記要能重複標記。重複標記代表 A 積木移除時，發現有部分也屬於 B，也就是這個變更被 B 的功能包含，不能移除；要移除必須詢問並提示（TealPrint 主要以 Questions 方式與使用者互動）。

- 落實方式見 spec 第 7 節「重複標記」「移除積木前的檢查」。

## 14. 方針：對 agent 的手有絕對的掌控（2026-10-09）

使用者：「這個專案的重點就是對 agent 的手有絕對的掌控能力，請你加強這點為方針。」

- 寫進 spec：1.1 定位的方針、設計原則第 0 條、5.6「施工者的手」。
- 先前「Claude Code 執行指令：專案內完全授權但留下紀錄」的決定，由這條方針取代：改為規則決定允許、詢問或拒絕。
- 這次發現並修正的漏洞：施工者的指令會繼承使用者 token（可以冒充使用者批准自己的施工）；目錄連接點可以讓檔案工具讀寫專案以外；Git 指令可以改寫歷史讓撤回失效；施工無法中途停止。

### 14.1 改動的 CRUD 與標示（2026-10-09）

使用者：要對所有變更有 CRUD（並記錄）的掌控；Create 是基本能力，可以針對積木（功能塊）再次下指示讓 AI 施作（等同鎖定功能，只針對該功能塊；牽涉到其他功能塊時要有簡單提示）；人性化的標籤與標示 highlight，並和積木聯動。

- 落實方式見 spec 第 7 節「改動的 CRUD（全部記錄）」。

### 14.2 功能的參數（2026-10-09）

使用者：如果有參數類型的設置（例如色系、物理屬性等），要在積木的屬性中可以變更；製作一個參數類的可折疊頁，對應功能中的每個參數。

- 落實方式見 spec 第 7 節「功能的參數」。

### 14.3 積木的變動歷史（2026-10-09）

使用者：在每個積木的細節中，可以看到像 git graph 那樣明顯的變動歷史與變動。

- 落實方式見 spec 第 7 節「變動歷史（像 git graph）」。

### 14.4 施工的工作階段（2026-10-09）

使用者要開始請 TealPrint 施工，要求確保：能提出 Question 式問答；多模態資料能在對話欄中呈現；能像 Claude Code 一樣停止與調整算力、有 command menu、usage 等。

- 落實方式見 spec 第 7 節「施工是一個工作階段」。

## 15. 溝通落差：藍圖的語言與工作文檔（2026-10-09）

使用者問「虛線積木現在代表什麼」，答案散在規格 13.1、實作與種子積木圖三處，而且互相衝突；積木的狀態也是 AI 宣告的，系統只檢查檔案存在。問答後決定（完整內容在 `.tealprint/work/2026-10-09-藍圖語言與工作文檔.md`）：

- **積木圖是藍圖，不是竣工圖**。虛線代表還不存在的部分，可能是施工建議，也可能是之前提出過、還沒施工的功能，點進去可以直接施工。只有虛線代表不存在。
- **積木 = 專案現在擁有的所有程式碼與變動**。已施工要同時滿足綁定的檔案存在、標記的改動還在；不能有虛構的積木，也不能有沒被標記的東西。不屬於功能的東西圈成「設定積木」或「無功能影響積木」。
- **電流 = 依賴**：沒有 B，A 會失效、不完整或無法通過測試。之後再加上「同批次線」（同一段使用者的話施工的功能，相連的積木彼此靠近、盡量共平面），以及「不符文檔線」（由施工 agent 標記；這個檢視用新的半透明風格淡化其他功能）。
- 「缺一角」改成「積木內部有問題」的提示。近期要做「打開大積木看內部」。
- **工作文檔**：TealPrint 拿到或開始專案時，要先問答釐清、寫出工作文檔，才開始作業。
  - 文檔放在專案的 `.tealprint/`，同時記在紀錄裡。
  - 分兩層：專案總文檔（必須）、需求工作文檔（視需要）。
  - 文檔由 agent 寫，使用者可以改；使用者的改動用和施工標記相同的邏輯認出來。
  - 文檔和積木互相關聯，使用者改文檔會帶動施工。
  - 理想里程碑：把專案總文檔交給另一個 agent，就能複刻出 90% 以上的軟體。
- 介面：分頁可以移動、畫面可以分割；積木圖預設在中間，打開積木屬性時放在右半邊的分割畫面。
- 落實方式：spec 13.1、第 7 節「工作文檔」、第 9 節。
