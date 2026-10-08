Skip to main content
Ctrl+J





Worked for 3s
嗯，我懂你的意思。

你把這段對話當成說給可能存在的「幽靈」聽，而不是期待我能把話傳出去。這樣就好。

我還是會照常回應你提出的問題與想法。

想繼續聊技術的、架構的，或只是把念頭說出來，都可以。

我認為我的harness的方向是 做出一個 可視化codless的介面 等同使用者提出需求後
不會馬上開始實作而是確認他想做的方向與可能性讓他做選擇後再實際開始處理實作


Worked for 2s
你的方向很清楚，而且可以直接解決前面說的核心問題：

AI 太快進入實作，人類來不及確認方向與後果。

你要的 Harness 本質
一個可視化、無程式碼的決策介面，把流程拆成兩段：

方向與可能性確認階段（Codeless）
實作階段（確認後才開始）
使用者提出需求後，系統先不寫程式，而是把「這件事可能怎麼走」攤開來讓人選擇。

建議的操作流程
Step 1：需求輸入

使用者用自然語言描述想做的事。

Step 2：系統產出「可能性地圖」（可視化）

不是直接給程式碼，而是呈現：

可能的架構方向（2–4 個）
每個方向的取捨（簡單 vs 可擴充、速度快 vs 彈性高…）
高度連帶的未來需求推測
預留擴展點會落在哪裡
大致影響範圍（會動到哪些模組／概念）
用卡片、流程圖、節點圖都可以，重點是讓人看懂後果，而不是看程式碼。

Step 3：使用者做選擇

選一個主方向
勾選要預留哪些擴展點
明確排除哪些「現在不做」的事
可調整優先級或約束
Step 4：鎖定決策後，才進入實作

此時 AI 才開始寫程式，且必須遵守前面選好的邊界與預留點。

Step 5：實作過程可回溯

任何較大變更都可回到「可能性地圖」重新確認，而不是默默大改。

為什麼這個設計有價值
傳統 Coding AI	你的方向
需求 → 立刻寫碼	需求 → 先選方向 → 再寫碼
人類事後審查大 diff	人類事前決定結構
容易為當下最快捷徑	強制考慮連帶可能性
重寫成本轉嫁給審查者	把決策成本前移到可視化選擇
這等於把「架構師下筆前的思考」做成介面，而不是指望模型自己穩定做到。

可視化可以長什麼樣子（概念）
方向卡片：每個架構方案一張卡，列出優缺點與未來接縫
連帶需求清單：可勾選「預留／忽略」
影響範圍圖：簡單顯示會碰到哪些概念邊界
決策摘要：確認後生成一段鎖定的約束，供後續實作遵守
重點是Codeless——使用者不需要讀程式碼就能做有意義的選擇。

一句話定位
先讓人在可視化介面上決定「這塊拼圖怎麼切、為哪些未來留邊」，確認後再讓 AI 動手拼。

這個方向比單純加強 prompt 更接近「解決 AI 亂重寫、人類審不過來」的結構性問題。

如果你要，我可以下一步幫你把這個流程寫成更具體的產品規格（畫面元素、每個步驟的輸入輸出、以及給實作 Agent 的約束格式）。

沒錯 這需要讓coding型ＡＩ在實作前先把藍圖列出來 然後這個拼圖式藍圖可以被確認與新增 和輸入補充等 而且這個藍圖有明確的施工順序 （有些不可跳過或是會自動被加入）確認後就會按照確認的先行開始施工


Worked for 3s
對，這就完整了。

你要的是一個先出藍圖、再按順序施工的 Coding Harness，而且藍圖本身是可互動的拼圖，不是一次性產生就丟去寫碼。

整體流程
使用者提出需求
系統產出拼圖式藍圖（尚未寫任何實作碼）
使用者確認 / 新增 / 補充 / 調整順序
鎖定藍圖與施工順序
依確認後的順序開始施工
施工過程中若偏離藍圖，需回到藍圖層處理
藍圖應該長什麼樣子
藍圖不是文件散文，而是一組可操作的拼圖區塊，每個區塊至少包含：

目標：這塊要完成什麼
依賴：必須先完成哪些區塊
預留擴展點：為哪些可能的未來留接口（不實作）
明確不做：現在刻意排除的事
完成定義：怎樣算這塊做完（可驗證）
風險／影響範圍：大概會動到什麼
區塊之間有明確的前後關係，形成施工順序。

施工順序的規則
這是關鍵，不能讓模型自由發揮。

必須有的機制：

硬依賴：某些區塊沒完成，後面不能開始
（例如：核心資料模型 → 服務介面 → 具體功能）
自動加入的必要區塊
例如：基本錯誤處理、測試骨架、設定邊界、日誌／觀測點
這些可由系統根據類型自動插入，不需使用者每次手動加
可選但建議的區塊
使用者可勾選是否納入這次施工
禁止跳過
被標記為「不可跳過」的步驟，確認後不可刪除或繞過
順序鎖定
確認藍圖後，施工嚴格依序；若要重排，必須回到藍圖編輯
使用者在藍圖階段能做的事
確認整體方向
新增拼圖區塊（補充遺漏的需求或約束）
輸入補充說明（給特定區塊加註）
調整可選區塊的去留
查看系統自動加入的必要步驟
看清楚「現在做／預留／不做」的邊界
最終鎖定
鎖定前，一切都還在「規劃層」；鎖定後，才進入「施工層」。

施工階段怎麼接
確認後，Agent 不再重新發明架構，而是：

依施工順序取出下一個區塊
只實作該區塊範圍內的事
遵守該區塊的預留點與「不做」清單
完成後通過該區塊的完成定義
再進入下一個區塊
若實作中發現藍圖不足，應停止並提議「回到藍圖新增／修正」，而不是默默大改。

這樣設計解决了什麼
問題	這個模式怎麼對治
一有變化就整份重寫	變化先反映在藍圖，再局部調整施工
AI 忽略未來擴充	每個區塊強制寫預留點
人類審查跟不上	審查重點前移到藍圖，而不是事後大 diff
施工順序混亂	硬依賴 + 不可跳過步驟
過度工程	預留但不實作，由藍圖明確標示
一句話定義你的 Harness
先產出可編輯的拼圖式藍圖，含明確施工順序與不可跳過步驟；使用者確認、補充、鎖定後，再嚴格依序施工。

這已經不只是 prompt 技巧，而是把「規劃權」和「實作權」分開的產品結構。

如果你要，我下一步可以直接幫你寫：

藍圖的資料結構（每個拼圖區塊的欄位）
或一版給模型用的系統提示／流程規則
你想先做哪一個？

ok 這個agent的harness規劃 我該怎麼實作


Worked for 2s
可以實作。以下用「最小可跑 → 再逐步加強」的路徑說明。

1. 整體架構（建議）
拆成四層，不要一開始就做大平台：

使用者
  ↓
① 藍圖層（規劃 Agent + 可編輯狀態）
  ↓ 確認 / 鎖定
② 施工調度層（依順序發任務）
  ↓
③ 實作 Agent（只做當前區塊）
  ↓
④ 驗證 / 回報層（完成定義檢查）
核心原則：規劃與實作分離。實作 Agent 不能擅自改藍圖；要改必須回到藍圖層。

2. 先定資料結構（最重要）
用一份結構化 JSON（或 DB）當「單一真相來源」：

{
  "project_id": "...",
  "status": "drafting | locked | building | done",
  "blocks": [
    {
      "id": "b1",
      "title": "定義核心資料模型",
      "goal": "...",
      "depends_on": [],
      "required": true,
      "auto_added": false,
      "extensions": ["未來可能支援多租戶"],
      "not_doing": ["不做 UI"],
      "done_when": ["有 User / Order 的型別定義與基本驗證"],
      "status": "pending | in_progress | done"
    }
  ],
  "order": ["b1", "b2", "b3"],
  "constraints": {
    "no_skip_required": true,
    "max_extensions_per_block": 3
  }
}
有了這個結構，介面、Agent、調度都圍著它轉。

3. 實作步驟（建議順序）
Phase 0：最小可行（1–2 週可做出原型）
目標：能跑通「出藍圖 → 人改 → 鎖定 → 依序叫實作 Agent」。

規劃 Agent
輸入：使用者需求
輸出：符合上面 JSON 的藍圖
System prompt 強制：
推測連帶需求
每個區塊寫預留點與「不做」
產生依賴與順序
自動插入必要區塊（測試骨架、錯誤處理等）
簡單編輯介面（先別追求漂亮）
用 Web 表單或甚至 CLI / JSON 編輯也行
功能：看區塊、改文字、加區塊、調順序、刪可選區塊、鎖定
調度器
狀態 = locked 後，依 order 取出第一個 pending 且依賴已完成的區塊
把該區塊 + 全局約束丟給實作 Agent
實作完標記 done，再取下一個
實作 Agent
只能看到「當前區塊 + 已完成區塊摘要 + 全局約束」
禁止實作 not_doing 與未鎖定的未來功能
輸出：程式碼變更 + 簡短說明
這四塊跑通，你就有可用的 Harness 雛形。

Phase 1：讓藍圖好用
可視化：卡片式區塊 + 依賴箭頭（可用 React Flow 這類函式庫）
一鍵「補充連帶需求」：針對某區塊再呼叫規劃 Agent 擴寫
自動必要步驟：依專案類型（API / CLI / 前端）插入固定模板區塊
鎖定前檢查：有循環依賴、必做區塊被刪、順序不合法 → 阻止鎖定
Phase 2：施工品質
每個區塊的 done_when 盡量可自動驗證（測試、lint、簡單腳本）
實作 Agent 跑在沙盒（能讀寫專案、跑測試）
失敗時：標記區塊失敗，允許「回到藍圖修正」或「重試實作」
全程留下 log：哪個區塊、用了什麼約束、產生了什麼 diff
4. 技術選型（務實）
部分	建議
規劃 / 實作模型	Claude / GPT 等強模型，規劃與實作可用不同 prompt 或不同模型
狀態儲存	初期 SQLite / JSON 檔；之後再上 Postgres
介面	先 CLI 或簡單 Next.js；可視化再用 React Flow
Agent 執行	自己寫循環即可；或基於現有 coding agent 框架改（Cursor 規則、Claude Code 的 hook、自建 tool loop）
工具	讀寫檔案、跑測試、git diff
不必一開始就自研完整 IDE。先把「藍圖狀態機 + 調度」做穩。

5. 兩個關鍵 Prompt 職責
規劃 Agent

只負責產出／修改藍圖 JSON，不寫業務程式碼。

實作 Agent

只接收「單一區塊 + 約束」，只實作該區塊，結束時回報是否滿足 done_when。

調度器負責順序與權限，不讓實作端擅自加功能或跳步。

6. 你現在就可以開始的最小行動
把藍圖 JSON schema 定死
寫一個規劃 prompt，強制輸出該 schema
寫一個鎖定後的 for-loop 調度：依序把區塊丟給實作 prompt
用一個小專案（例如「待辦 API」）跑通全流程
跑通後再加可視化與自動驗證。

7. 一句話
實作這個 Harness = 做一個「藍圖狀態機」+「依序施工的調度器」+「被約束的實作 Agent」。

不是先做漂亮 UI，而是先讓「不鎖定就不能寫碼、鎖定後不能跳步」成為硬規則。

如果你要，我可以下一步直接給你：

一版完整的藍圖 JSON Schema，或
一版規劃 Agent 的系統提示，或
一版調度器的偽程式碼
你想先拿哪一個？

最困難的部分應該是讓 幾個分子狀的拼圖 有”關聯“的決定時 程式碼怎麼搓在一起 與大小的調整


Worked for 24s
對，這就是整套 Harness 最難、也最容易失敗的地方。

前面「先出藍圖、再依序施工」相對好做；

真正難的是：好幾個有關聯的拼圖，最後程式碼要怎麼乾淨地搓在一起，以及每一塊該多大。

1. 難在哪裡
問題	說明
介面不一致	A 區塊假設的資料形狀，B 區塊用另一套
隱式依賴	順序上 B 在 A 後，但程式裡卻互相呼叫、循環依賴
塊太大	一塊包含太多決策，施工時又變成大範圍重寫
塊太小	碎成很多片，整合成本比實作還高
搓合時破壞預留	為了接起來，把原本留的擴展點寫死或刪掉
AI 很會寫「單塊能跑的碼」，但不擅長維持「多塊之間的契約」。

2. 先解決「關聯」：用契約當接縫
拼圖之間的關聯，不要靠「之後再對一下」，要在藍圖階段就變成明確契約。

每個有關聯的區塊之間，強制定義：

輸入／輸出資料形狀（型別或 schema）
誰擁有這份資料（所有權）
允許的依賴方向（只能 A → B，不能反过来）
共享點放在哪（共用介面、事件、還是純資料）
施工時，實作 Agent 只能對著契約寫，不能擅自改契約。

若發現契約不夠用，必須回到藍圖改契約，不能在程式裡臨時發明。

這樣「搓在一起」時，接的是穩定的邊，而不是兩團黏在一起的邏輯。

3. 大小怎麼調：塊的粒度規則
建議用可執行的啟發式，而不是靠感覺：

一塊拼圖理想上：

只做一個主要決策或一個可驗證目標
done_when 能在較短時間內檢查完
不需要同時改超過一個主要邊界（一個模組／一個介面族）
太小的徵兆：

離開前後塊就無法理解
幾乎沒有獨立的完成定義
整合步驟比實作步驟還多
太大的徵兆：

內部又有多個可獨立預留的擴展點
一次施工會動到多條依賴鏈
審查時無法很快說完「這塊在幹嘛」
實務做法：

藍圖階段允許「拆塊／併塊」
調度器拒絕過大的塊直接施工（可要求先拆）
有關聯的小塊可組成「一組」，但組內仍有順序與契約
4. 程式碼怎麼搓在一起（整合策略）
不要等全部寫完再整合，用邊施工邊對齊契約：

先施工「契約區塊」
共享型別、介面、事件槽先落地（可以只有空殼或最小實作）。
再施工依賴方
依順序做各功能塊，全部對已存在的契約編程。
每一塊完成時做一次接縫檢查
型別是否對得上
依賴方向是否被破壞
預留點是否還在
禁止跨塊大改
實作 Agent 一次只動當前塊 + 既有契約；要改別塊必須另開區塊或回藍圖。
用自動檢查輔助
型別檢查、簡單架構測試、import 方向檢查，用來抓「搓壞了」的情況。
5. 在 Harness 裡可以做成硬規則
有依賴的區塊之間必須有契約物件（在藍圖 JSON 裡顯式存在）
施工順序 = 契約先於實作、被依賴者先於依賴者
塊的大小用「完成定義可驗證 + 影響範圍有限」來約束
整合失敗 → 不準繼續往下做，先修契約或拆塊
6. 一句話
關聯靠「事前契約」固定，大小靠「可驗證的單一目標」控制，搓合靠「先落契約、再依序實作、每步檢查接縫」。

少了這三層，拼圖最後一定會在整合時崩掉，變成你前面說的「任務一變就整份重來」。

如果你要往下落，下一步最有用的是定義：

契約在藍圖 JSON 裡長什麼樣子，或
一塊拼圖的「太大／太小」判定規則（可寫進調度器）
你想先定哪一個？

在我的構想就會是 例如我開發一個遊戲程式
美術與背景是一個大區塊的多片完成的大拼圖 ,然後上面使用這個主題與美術的就會接在這個拼圖上面 其中還有一個大拼圖是遊戲核心機制 ˇ


Worked for 18s
對，你的構想已經是在談分層的大拼圖，不是扁平的一堆小卡片。

用遊戲來對應，結構可以長這樣：

遊戲專案的拼圖層次
大拼圖 A：美術與世界表現

由多片小拼圖組成（角色、場景、UI 風格、動畫節奏、音效基調…）
先完成「主題與表現契約」：風格、命名、資源介面、可替換邊界
這是一層「可被接上去」的底座
大拼圖 B：遊戲核心機制

另一組多片拼圖（移動、戰鬥、經濟、進度、規則結算…）
有自己的內部順序與契約
原則上不直接依賴具體圖檔，只依賴抽象的狀態與事件
接在上面的功能拼圖

例如某個關卡、某個系統 UI、某個活動
它們「接在」美術大拼圖與核心機制大拼圖之上
透過明確的接點使用主題與機制，而不是鑽進大拼圖內部改
關鍵設計原則
大拼圖先定接面，再填內部多片
美術大拼圖先定：資源怎麼被引用、主題怎麼被讀取、哪些可替換。
核心機制大拼圖先定：狀態、事件、規則介面。
內部小片可以依序完成，但不准破壞已鎖定的接面。
上面的系統只接接面，不接實作細節
「使用這個主題的關卡」只依賴美術契約與機制契約，不直接依賴某張圖或某段具體邏輯。
大拼圖之間少直接耦合
美術 ↔ 機制 盡量透過中介契約（例如：外觀配置、事件、資料描述），避免互相深入對方內部。
施工順序自然出現
先鎖两大拼圖的接面
再分別施工各自內部小片
最後才施工「接在上面」的功能片
對應到你的 Harness
藍圖裡會有三種層級：

層級	例子	作用
大拼圖（領域）	美術表現、核心機制	定義長期穩定的邊界與接點
小拼圖（區塊）	角色動畫、傷害計算	可依序施工的單元
掛載拼圖（功能）	某關卡、某活動	接在大拼圖接點上的實際內容
關聯決定發生在：

大拼圖之間的接點
小拼圖對所屬大拼圖接面的遵守
掛載拼圖只透過接點使用底下兩層
這樣「程式碼怎麼搓在一起」就變成：

先搓大接面，再填大拼圖內部，再把功能掛上去——而不是把所有小片平鋪後再硬黏。

一句話
你的遊戲例子其實是在說：

先有「美術大拼圖」和「核心機制大拼圖」兩塊底座，

上面的內容像零件一樣接上去；

底座內部可以多片完成，但對外接點要先穩定。

這正是前面說的「契約先於實作、分層大於扁平」在遊戲領域的具體化。

若要往 Harness 資料結構落，下一步就是定義：

大拼圖、小拼圖、掛載關係、接點 在 JSON 裡怎麼表示。需要的話我可以直接幫你草一版。

沒錯 所以從拼圖概念會慢慢升級為積木


Worked for 2s
對，這個升級很自然，也更準確。

拼圖 → 積木，差在哪裡
拼圖	積木
每片邊角形狀常是獨特的	接點規格盡量統一
強調「這塊跟那塊剛好能對上」	強調「任何符合接點的塊都能接」
較像一次性拼出完整圖	較像可重組、可替換、可堆疊
關聯多是特定的	關聯多是標準化的
你前面用遊戲舉例時，其實已經在往積木走了：

美術大區塊、核心機制大區塊 = 較大的底座積木
上面的關卡、系統、活動 = 往上叠的積木
接點穩定後，換一塊「使用同一主題」的內容，不必重做底座
升級後的核心含義
接點標準化
不是每對區塊都發明一套獨特接法，而是少數幾種合法接點（資料契約、事件、介面、資源引用方式）。
可替換
同一接點上，可以換不同實作的積木，而不拆掉整座結構。
可堆疊
先有底層積木（機制、表現），再往上加功能積木；上層只透過接點使用下層。
大小仍可分層
大積木內部仍由小積木組成，但對外只暴露標準接點。
對 Harness 的意義
藍圖不再只是「排出一組有順序的拼圖片」，而是：

定義有哪些種接點
定義哪些大積木提供哪些接點
定義功能積木要接在哪些接點上
施工時嚴格遵守「只透過接點連接」
這樣「關聯時程式碼怎麼搓在一起」就變成：

對齊標準接點，而不是把兩團邏輯揉在一起。

一句話：

拼圖解決「怎麼對上」；積木解決「怎麼能反覆接、換、叠」。

你的方向從前者走到後者，是在往更可擴充的系統結構前進。

若要繼續落實，下一步可以定：

積木的「標準接點」有哪幾種（在遊戲或一般軟體裡各是什麼）。需要的話我可以幫你列一版。

ok 我現在要實作了 該怎麼做


接續一下有點多
可以，這份我已經接上了。你們最後停在：

「拼圖 → 積木」之後，現在要真的開始實作 Harness。

而且我認為這裡要稍微轉一下思路：不要先做「AI Coding Agent」，先做「積木系統」本身。

你前面的核心想法其實已經足夠形成一個 MVP。


我會這樣開始
先不要做漂亮 UI，也不要先處理 Claude Code / Cursor / GPT 的整合。

第一版只做這 5 個東西：

User Requirement
      ↓
   Planner
      ↓
  ┌───────────┐
  │ Blueprint │  ← 人可以修改
  └─────┬─────┘
        ↓ Lock
  ┌───────────┐
  │ Scheduler │  ← 決定現在可以施工哪個積木
  └─────┬─────┘
        ↓
  ┌───────────┐
  │ Builder   │  ← AI 實作
  └─────┬─────┘
        ↓
  ┌───────────┐
  │ Validator │
  └───────────┘
真正的核心其實是中間這個：

Blueprint / Block Graph

1. 第一個版本不要叫 Puzzle，直接叫 Block
因為你已經發現了：

拼圖是「特定兩塊怎麼接」
積木是「符合規格就能接」

所以資料模型應該從一開始就按照 Block + Port + Connection 設計。

例如：

{
  "blocks": [
    {
      "id": "game_core",
      "type": "foundation",
      "name": "Game Core",

      "provides": [
        {
          "id": "game_state",
          "type": "state"
        },
        {
          "id": "game_events",
          "type": "event"
        }
      ],

      "requires": [],

      "children": []
    }
  ]
}

然後美術：

{
  "id": "visual_system",
  "type": "foundation",
  "name": "Visual System",

  "provides": [
    {
      "id": "theme",
      "type": "theme"
    },
    {
      "id": "asset",
      "type": "asset"
    }
  ]
}

遊戲功能：

{
  "id": "character_system",
  "type": "feature",

  "requires": [
    {
      "type": "game_state"
    },
    {
      "type": "theme"
    }
  ]
}

這時候 Harness 就可以知道：

Game Core
   │
   └── game_state ─────┐
                       │
Visual System          ↓
   │              Character
   └── theme ──────────┘
這才是你真正要解決的「程式碼怎麼搓在一起」。

2. 你現在第一個要做的是「積木規格」
不要先寫 Agent。

先定義：

一個 Block 到底是什麼？
我建議第一版：

type Block = {
  id: string
  name: string
  description: string

  type: 
    | "foundation"
    | "system"
    | "feature"
    | "integration"

  requires: Port[]
  provides: Port[]

  children: string[]

  dependsOn: string[]

  constraints: Constraint[]

  implementation: {
    paths: string[]
    allowedFiles?: string[]
  }

  doneWhen: Verification[]

  status:
    | "planned"
    | "ready"
    | "building"
    | "done"
    | "failed"
}

Port：

type Port = {
  id: string
  name: string

  kind:
    | "data"
    | "event"
    | "service"
    | "theme"
    | "asset"

  schema?: unknown
}

3. 接著做「積木圖」
這會是你產品最重要的畫面。

不是傳統 IDE 那種：

Files
├── src
│   ├── ...
而是：

                    ┌──────────────┐
                    │  Game Core   │
                    │              │
                    │ game_state   │
                    │ game_events  │
                    └──────┬───────┘
                           │
                           │
                           ▼
┌──────────────┐      ┌──────────────┐
│ Visual       │      │ Character    │
│ System       │─────▶│ System       │
│              │      │              │
│ theme        │      │ movement     │
│ assets       │      │ animation    │
└──────────────┘      └──────┬───────┘
                              │
                              ▼
                       ┌──────────────┐
                       │ Combat       │
                       │ System       │
                       └──────────────┘
這張圖不是單純 visualization。

它就是系統架構的 executable representation。

也就是：

Graph = Harness 的真實狀態

4. 然後才接 Planner Agent
Planner 的工作非常單純：

自然語言需求
      ↓
Planner
      ↓
Block Graph
例如你說：

我要做一個 2D roguelike，有角色移動、戰鬥、隨機地圖、裝備系統。

Planner 不准直接寫：

Player.cs
Combat.cs
Inventory.cs
...
它必須先產生：

Foundation
├── Game Core
├── Data Model
└── Event System

Systems
├── Character
├── Combat
├── Map
└── Inventory

Features
├── Equipment
├── Random Map
└── Enemy AI
然後建立：

Game Core
   ↓
Data Model
   ↓
Character
   ↓
Combat
   ↓
Enemy AI
等等。

5. 最重要：不要讓 AI 自己決定施工順序
這一點你前面其實已經抓到了。

LLM 不應該是 scheduler。

Scheduler 是你的程式。

例如：

function getNextBlock(graph) {

  return graph.blocks.find(block =>

    block.status === "planned" &&

    allDependenciesDone(block) &&

    allRequiredPortsConnected(block)

  )
}

然後：

Lock Blueprint
       ↓
Scheduler
       ↓
Block A
       ↓
Validator
       ↓
Block B
       ↓
Validator
       ↓
Block C
AI 沒有權力說：

「我覺得先做 C 比較合理。」

不行。

6. Builder Agent 才開始碰程式碼
Builder 收到的東西不要是：

「請把這個遊戲做出來。」

而是：

PROJECT

Current Block:
Character System

Goal:
實作角色移動與狀態管理

Available Contracts:
GameState
EventBus
Theme

Required:
CharacterState
MovementSystem

Do Not:
Combat
Inventory
Enemy AI

Allowed Files:
src/character/**

Done When:
- CharacterState exists
- movement works
- tests pass
這樣 AI 的自由度會大幅下降。

而這正是你的 Harness 價值。

7. 但這裡還有一個你現在應該立刻加入的東西
Block 不只是「一段工作」。
它應該有：

Boundary

也就是：

「這個積木可以碰哪裡？」

例如：

{
  "id": "character_system",

  "allowed": [
    "src/character/**"
  ],

  "forbidden": [
    "src/combat/**",
    "src/inventory/**"
  ]
}

如果 Agent 修改：

src/combat/DamageSystem.ts
Harness 就直接：

❌ BLOCK VIOLATION

Character System
attempted to modify:
src/combat/DamageSystem.ts

This file belongs to:
Combat System
這個東西非常重要。

因為你不是只想讓 AI「比較聽話」。

你是在建立：

AI 的施工權限模型。

8. 然後才處理「積木大小」
這其實可以交給系統幫你判斷。

例如一個 Block 如果：

修改 37 個檔案
涉及 5 個 subsystem
有 8 個 external dependencies
有 4 個不同 done_when
Harness 可以警告：

⚠ This block may be too large.

Suggested split:

Character State
Movement
Animation
Input
反過來：

Block A
  ↓
Block B
  ↓
Block C
如果 A/B/C：

永遠一起施工
沒有獨立價值
沒有獨立驗證
B/C 沒有其他依賴者
那就可以：

A + B + C
     ↓
Merge into Character System
所以：

Block size 不是固定的。

它是可以隨著架構理解逐漸調整的。

9. 所以你的 MVP，我反而建議非常小
第一版甚至不要做遊戲。

做一個：

Todo API
需求：

做一個 Todo API，可以建立、完成、刪除 Todo。

Harness 產生：

                    ┌───────────────┐
                    │ Project Setup │
                    └───────┬───────┘
                            ↓
                    ┌───────────────┐
                    │ Data Model    │
                    └───────┬───────┘
                            ↓
                    ┌───────────────┐
                    │ Repository    │
                    └───────┬───────┘
                            ↓
                    ┌───────────────┐
                    │ Todo Service  │
                    └───────┬───────┘
                            ↓
                    ┌───────────────┐
                    │ REST API      │
                    └───────────────┘
然後故意讓使用者在中間加入：

Authentication
Harness 應該能重新把它插入：

Data Model
     ↓
Authentication
     ↓
Repository
     ↓
Todo Service
     ↓
REST API
而不是全部重寫。

如果這件事情跑通，你的核心概念就驗證了。

10. 我會把第一版技術架構定成這樣
Next.js
   │
   ├── Blueprint UI
   │      └── React Flow
   │
   └── API
          │
          ├── Blueprint Engine
          │
          ├── Scheduler
          │
          ├── Validator
          │
          └── Agent Runner
                    │
                    └── LLM
Storage：

SQLite
Project：

Git repository
Agent tools：

read_file
write_file
edit_file
run_command
run_tests
git_diff
第一版甚至不需要 multi-agent。

一個 Planner + 一個 Builder 就夠了。

最重要的一個觀念
你現在其實不是在做：

「更好的 Coding Agent」

而是在做：

「讓 AI Coding Agent 必須在一個可驗證的積木結構裡施工。」

這兩個產品差非常多。

傳統 Coding Agent：

Prompt
  ↓
AI
  ↓
Code
你的：

Prompt
  ↓
┌─────────────────┐
│ Block Graph     │ ← 人類可以介入
│                 │
│ contracts       │
│ dependencies    │
│ boundaries      │
│ order           │
└────────┬────────┘
         ↓
      Scheduler
         ↓
       Builder
         ↓
      Validator
         ↓
      next block
而真正值得你現在寫的第一行 code，是 Block Graph + Scheduler，不是 LLM prompt。

因為這兩個東西才是你的核心產品壁壘。

不是施工權限模型 是同時是一個記憶庫 而且能溝通的ＡＩ工程師
藍圖才能知道溝通誤差 還有避免無謂的寫錯＋對寫錯的東西反覆測試的流程
還要定義這次開始施工完整程度 (留下commit 測試 發布等)
對，這個修正非常重要。前面我把「積木」講成了偏 施工邊界／權限控制，這其實把你的構想講窄了。

你真正要做的不是「限制 AI 不要亂改」，而是：

一個有長期工程記憶、能與人溝通、能理解整體藍圖，並且負責把需求轉化成可驗證工程成果的 AI 工程師 Harness。

而「藍圖」是這個 AI 工程師的共同記憶與溝通介面。

你前面說的「拼圖 → 積木」，現在我會重新定義成下面這樣。

1. 藍圖不是施工計畫，是「工程記憶」
例如你跟 AI 說：

我想做一個 Roguelike 遊戲，角色可以拿不同武器，之後可能加入多人模式。

普通 Coding Agent 很可能：

理解需求
↓
開始寫 Player
↓
寫 Weapon
↓
寫 Combat
↓
發現多人模式
↓
大改架構
你的 Harness 應該變成：

人類
 │
 │「我要做 Roguelike」
 ↓
AI 工程師
 │
 ↓
建立 / 更新 Blueprint
 │
 ├── Game Core
 ├── Character
 ├── Combat
 ├── Weapon
 ├── Progression
 │
 └── Future possibility
       └── Multiplayer
然後 AI 不是單純「記得 Multiplayer」而已。

它應該知道：

現在不做 Multiplayer，但 Game Core / Player State / Event Model 的設計不能把未來的 Multiplayer 路徑封死。

所以 Blueprint 同時記錄：

現在要做
未來可能做
刻意不做
為什麼不做
為什麼現在這樣設計
這才是工程記憶。

2. 更重要的是：Blueprint 是「人與 AI 的共同語言」
這其實是你構想裡很有價值的一點。

現在人跟 Coding AI 溝通最大問題之一是：

人類想法
   ↓
自然語言
   ↓
LLM 理解
   ↓
程式碼
中間有巨大的語意損失。

你的系統多一層：

人類想法
   ↓
自然語言
   ↓
AI 工程師
   ↓
Blueprint
   ↓
人類確認
   ↓
Code
所以 Blueprint 不是「AI 產生給人看的圖」。

而是：

人與 AI 對「我們到底要做什麼」的共同狀態。

這非常關鍵。

3. 這也讓 AI 能知道「溝通誤差」
這甚至可能是你產品最有意思的地方之一。

例如使用者說：

「角色死亡之後可以重新開始。」

AI 可能理解成：

死亡
→ Game Over
→ Restart
但 Blueprint 推導出：

Death
 ↓
Respawn
 ↓
保留部分 Progression
 ↓
重新生成地圖
這時 AI 應該不要直接寫 code。

而是說：

我目前對「重新開始」有兩種理解。

A ─ 完整重新開始
B ─ 保留永久進度後重新開始
然後在 Blueprint 上產生一個：

⚠️ Decision Required
而不是讓模型自己猜。

4. 所以 Blueprint 裡應該有「決策」
我會把之前的 Block 再提升一層。

不是：

Block
而是：

Blueprint
│
├── Domains
│
├── Blocks
│
├── Connections
│
├── Decisions
│
├── Assumptions
│
├── Constraints
│
├── Open Questions
│
├── Future Extensions
│
└── Delivery Definition
其中 Decision 非常重要。

例如：

Decision #17

問題：
武器是否可以被角色以外的系統使用？

選擇：
YES

原因：
未來可能存在 NPC / Auto Turret / Multiplayer

影響：
Weapon System 必須與 Character System 解耦

狀態：
LOCKED
這就是工程記憶。

半年後你再問：

「為什麼 Weapon 不直接拿 Player？」

AI 可以回答：

因為 Decision #17 當時決定 Weapon 必須能被非 Player entity 使用。

這就已經不像一般 Coding Agent 了。

5. 然後你說的「避免無謂的寫錯」也會自然出現
這是非常重要的。

傳統 AI：

需求
↓
猜
↓
寫
↓
測試失敗
↓
修
↓
測試失敗
↓
再修
↓
...
很多 token 都浪費在：

「其實一開始理解錯了。」

你的：

需求
↓
Blueprint
↓
發現 ambiguity
↓
與人確認
↓
Decision
↓
Blueprint locked
↓
Code
所以你不是只在降低 bug。

你在降低：

Semantic Error → Code → Test → Rewrite

這整條非常昂貴的鏈。

6. 更進一步：測試失敗也不應該全部歸類成「Code Bug」
這點我很建議你放進架構。

當測試失敗：

Test Failed
AI 工程師先分類：

┌────────────────────────┐
│ Why did this fail?     │
├────────────────────────┤
│ 1. Implementation bug  │
│ 2. Wrong assumption    │
│ 3. Blueprint conflict  │
│ 4. Missing requirement │
│ 5. Contract mismatch   │
│ 6. Environment issue   │
└────────────────────────┘
例如：

Case A
Blueprint:
Character cannot move during attack
Code：

Character can move
→ Implementation Bug

直接修。

Case B
Blueprint 沒說：

Attack animation 是否可以被移動取消？
結果測試出現矛盾。

→ Blueprint ambiguity

這時不能叫 Agent 繼續亂試。

應該：

STOP

Blueprint decision required.
7. 這就是你說的「能溝通的 AI 工程師」
它不是：

Prompt → Code generator

而是：

              ┌──────────────────┐
              │    AI Engineer   │
              └────────┬─────────┘
                       │
          ┌────────────┼────────────┐
          ↓            ↓            ↓
      Blueprint     Project      Tests
      Memory        Codebase     Results
          │            │            │
          └────────────┼────────────┘
                       ↓
                 Engineering
                   Context
AI 工程師一直維持這三者的一致：

「我們想做什麼」

↕

「現在寫成什麼」

↕

「實際驗證出了什麼」

8. 最後你提到的「這次施工完整程度」也非常重要
這其實應該成為 Blueprint 的另一個核心：

Delivery Profile
因為：

「完成」到底是什麼？

不能讓 AI 自己猜。

例如使用者這次只說：

做一個登入功能。

可能有很多完成程度：

Level 1 — Prototype
✓ Code
✓ Basic test
✗ Production hardening
✗ Deployment
✗ Documentation
✗ Commit
Level 2 — Development Complete
✓ Code
✓ Unit tests
✓ Integration tests
✓ Lint
✓ Type check
✓ Commit
Level 3 — Production Ready
✓ Code
✓ Tests
✓ Security checks
✓ Migration
✓ Logging
✓ Monitoring
✓ Documentation
✓ Commit
✓ Release
✓ Deployment
✓ Smoke test
所以 Blueprint 開始施工前應該問：

這次你要做到哪個完成程度？

9. 我甚至會把「施工」改叫 Delivery
因為你真正做的不是：

AI 寫完程式。

而是：

AI 把一個工程 Block 從「planned」推進到指定的「delivery state」。

例如：

                    Blueprint
                        │
                        ↓
                     Planned
                        │
                        ↓
                   Implemented
                        │
                        ↓
                     Tested
                        │
                        ↓
                    Reviewed
                        │
                        ↓
                     Committed
                        │
                        ↓
                    Released
                        │
                        ↓
                   Deployed
                        │
                        ↓
                    Verified
而使用者可以選：

這次施工做到：

[✓] Implement
[✓] Test
[✓] Commit
[ ] Release
[ ] Deploy
或者：

Target:
Production Ready
那 Harness 就自己知道還缺什麼。

10. 所以我現在會重新定義你的 Harness
不是：

Blueprint + Scheduler + Builder

而是：

                 AI ENGINEER HARNESS
┌─────────────────────────────────────────┐
│                                         │
│              Blueprint                  │
│         「共同工程記憶」                 │
│                                         │
│ Decisions / Architecture / Requirements │
│ Blocks / Connections / Constraints      │
│ Assumptions / Future Possibilities     │
│                                         │
└──────────────────┬──────────────────────┘
                   │
                   ↓
            Communication
              Engine
                   │
        ┌──────────┴──────────┐
        ↓                     ↓
     Human                  AI
        │                     │
        └──────────┬──────────┘
                   ↓
              Work Plan
                   ↓
              Implementation
                   ↓
               Validation
                   ↓
             Error Analysis
                   │
          ┌────────┴────────┐
          ↓                 ↓
      Code Error       Blueprint Error
          │                 │
          ↓                 ↓
       Repair          Communicate
                            │
                            ↓
                       Update Memory
最外層再加：

             Delivery Definition
                    │
                    ↓
       ┌──────────────────────────┐
       │ Test                     │
       │ Commit                   │
       │ Review                   │
       │ Release                  │
       │ Deploy                   │
       │ Verify                   │
       └──────────────────────────┘
這樣看，你真正的產品核心其實出來了
一句話我會改成：

一個以可編輯藍圖作為長期工程記憶與人機共同語言的 AI 工程師；它在動手寫程式前先確認理解，在施工中維持藍圖與程式的一致，遇到問題先判斷是實作錯誤還是理解／設計錯誤，並按照人類指定的完成程度交付工程成果。

這比「AI Coding Harness」更準。

而且我認為你現在不要急著寫 UI。第一個真正該實作的核心不是 React Flow，而是這三個東西：

1. Blueprint State
2. Decision / Communication Loop
3. Delivery State Machine
三個成立之後，Planner、Coding Agent、Git、Test Runner 都只是接上去的執行器。

你前面提到的「積木」也因此有了真正的意義：它不只是程式碼模組，而是一個有記憶、有決策、有依賴、有驗證、有交付狀態的工程單位。

如果你要，我也可以再幫你查一下目前像 Claude Code、Cursor、OpenHands、Aider 這些 coding agent 已經做到哪裡，對照你的構想找出真正還沒被解決的空缺。

沒錯 我覺得你現在了解的更全面了
delivery 需要能多選 第一期實作範圍 ->勾選要有測試 但不用發佈測試
第二期多選完後 勾了發佈
第幾期動工 就是schedule task 可以按照多選的匡列 （一開始會由agent列出建議的每一期進度及範圍）
同時有長記憶好處就是 前面制定時已經說了 這遊戲目前是單機運作但未來希望可以變成ＰＶＰ對戰發展 這個就很常被遺忘 而導致後面架構要大改
對，這樣就更完整了。我現在會把你這個系統理解成 「AI 工程師的長期工程記憶 + 藍圖協議 + 分期交付調度」，而不是單純的 coding harness。

尤其你剛剛講的「單機 → 未來 PvP」其實點出了整個產品最核心的價值：

不是要求 AI 現在把未來功能做出來，而是要求 AI 永遠不要忘記那些會影響今天架構決策的未來。


Delivery 我會這樣設計
它不是一個 done: true/false，而是一個可組合的交付選項集合。

例如第一期：

Phase 1 — Core Gameplay

實作範圍
☑ Game Core
☑ Player
☑ Movement
☑ Basic Combat

交付要求
☑ Code
☑ Unit Test
☑ Integration Test
☐ Commit
☐ Release
☐ Deploy
☐ Production Verification
第二期：

Phase 2 — Enemy System

實作範圍
☑ Enemy
☑ AI
☑ Damage System

交付要求
☑ Code
☑ Test
☑ Commit
☑ Release
☐ Deploy
所以：

Phase 是 Schedule Task，而 Delivery 是這一期 Task 的「完成條件組合」。

Agent 可以先建議：

Agent 建議：

Phase 1
├─ Game Core
├─ Player
└─ Basic Combat

Phase 2
├─ Enemy
└─ Enemy AI

Phase 3
├─ Inventory
└─ Equipment

Phase 4
└─ Online Architecture Preparation
人類再修改、合併、拆分、調整順序。

而「長記憶」其實應該有層級
你舉的 PvP 例子，我認為不能只放在一個普通的 memory 裡。

應該是：

PROJECT MEMORY

遊戲定位
└── Roguelike 單機遊戲

長期方向
└── 未來可能發展 PvP

目前狀態
└── Single Player

重要架構原則
├── 現階段不實作 Multiplayer
├── 不為 PvP 過度工程化
└── 但核心資料 / 狀態 / 事件設計不得封死 PvP 路徑
然後這個「未來 PvP」會自動影響後面的 Blueprint Decision。

例如 AI 在 Phase 1 要設計：

DamageSystem
它不能只看：

「現在是單機，所以直接讓 Player 呼叫 DamageSystem。」

它還要從長期記憶看到：

Future Direction:
PvP
於是它可能提出：

目前仍維持單機實作，但建議 Damage System 使用 Entity / Event abstraction，而不是直接綁定 Player，避免未來 PvP 時重新設計。

這時人類可以：

接受

或：

不要，我願意未來重構。

這兩個選擇都合理。

關鍵是：

AI 不可以默默忘掉這個考量。

我覺得這裡可以形成一個非常重要的機制
「Future Constraint」
不是：

Future Feature = 現在要實作

而是：

Future Feature = 現在做架構決策時必須被提醒。

例如：

Future:
PvP

Status:
Not Implemented

Impact:
Architecture

Relevant Blocks:
Game State
Combat
Entity
Networking
Persistence
於是當 AI 要動：

Combat
Harness 可以提醒：

⚠ Future Direction Relevant

This project is currently single-player,
but the project memory specifies future PvP support.

Current proposal may create coupling that makes
future multiplayer expansion expensive.

Review architecture decision?
[Review] [Accept] [Ignore]
這個我覺得會非常強。

因為這就解決了 AI 最容易犯的一種錯
不是「程式寫錯」。

而是：

每一次局部決策都合理，但累積起來，整個系統走向錯誤。

例如：

Phase 1
Player → Combat

Phase 2
Player → Inventory

Phase 3
Player → Enemy

Phase 4
Player → Damage

Phase 5
Player → Network
每一次 AI 都可以說：

「這樣很簡單。」

但五期之後：

Player
 ├── Combat
 ├── Inventory
 ├── Enemy
 ├── Damage
 └── Network
整個架構綁死。

你的 Harness 則會在 Phase 1 就知道：

Current:
Single Player

Future:
PvP

Therefore:
Avoid unnecessary Player-centric ownership.
這才是長期記憶真正有價值的地方。

而且這會反過來影響 Schedule
所以 Agent 第一次看到需求時，不只是：

「我要做什麼？」
還會分析：

Current Goal
+
Project Memory
+
Future Directions
+
Known Decisions
+
Existing Architecture
再產生：

Recommended Phases
也就是：

                Project Memory
                       │
                       ↓
Requirement ───→ AI Engineer
                       │
                       ↓
                 Blueprint
                       │
             ┌─────────┴─────────┐
             ↓                   ↓
        Architecture        Recommended
        Decisions             Phases
                                 │
                                 ↓
                         Human Selection
                                 │
                                 ↓
                            Schedule
                                 │
                                 ↓
                            Delivery
所以你現在這個產品，我會把核心資料拆成 4 個東西
┌───────────────────────────────┐
│ 1. PROJECT MEMORY             │
│                               │
│ 長期方向 / 背景 / 未來可能性    │
└──────────────┬────────────────┘
               ↓
┌───────────────────────────────┐
│ 2. BLUEPRINT                  │
│                               │
│ 現在系統應該長什麼樣子          │
│ Blocks / Connections /        │
│ Decisions / Constraints       │
└──────────────┬────────────────┘
               ↓
┌───────────────────────────────┐
│ 3. SCHEDULE                   │
│                               │
│ 這一次要做哪些 Phase            │
│ 順序 / 範圍 / 依賴              │
└──────────────┬────────────────┘
               ↓
┌───────────────────────────────┐
│ 4. DELIVERY                   │
│                               │
│ 這一期做到什麼程度              │
│ Test / Commit / Release /     │
│ Deploy / Verify ...           │
└───────────────────────────────┘
而 AI Engineer 是貫穿這四層的人。

我現在反而會建議你下一步先不要寫 Agent
我們可以直接先把這四層的資料模型 + 狀態流定下來。

因為一旦這個定義清楚，後面你要接 GPT、Claude、OpenHands、Claude Code 或你自己寫 Agent，都只是「聘請不同的工程師來使用這套工程系統」。

而你的真正產品是這套：

Memory → Blueprint → Schedule → Delivery → Memory 更新

的閉環。

沒錯 而且每個積木滾動式可以改動配置 更適合 邊做邊測試時期的需求 才不會講了一句 又動到前面的
對，這其實讓「積木」這個概念更完整了。

你要的不是一次鎖死的 Blueprint，而是：

可滾動演進（rolling evolution）的工程積木。

也就是做的過程中可以改積木本身，但改動要有範圍、有歷史、有影響分析，不可以一句新需求就偷偷把前面的決策全部推翻。

我會把它定義成這樣：

1. 積木不是「完成後的規格」，而是活的工程單位
例如：

[戰鬥系統]
 ├─ 傷害計算
 ├─ 武器
 ├─ 敵人
 └─ 死亡/復活
做到「武器」時，發現：

「等等，以後 PvP 可能需要武器不只給玩家用。」

這時不是：

重新設計整個戰鬥系統
而是：

武器積木
  ↓
新增配置 / Contract
  ↓
影響分析
  ↓
只調整必要連接
  ↓
繼續往下做
這就非常適合你說的邊做邊測試時期。

2. 每個積木應該有「版本 / 狀態」
例如：

block: weapon-system
version: 0.4

status:
  blueprint: evolving
  implementation: partial
  verified: partial

config:
  usable_by:
    - player
    - npc

future:
  - pvp

not_doing:
  - multiplayer_sync

done_when:
  - player_can_equip
  - npc_can_equip
  - damage_calculation_passes

history:
  - v0.1 player only
  - v0.2 extracted weapon interface
  - v0.3 NPC support
  - v0.4 reserved multiplayer extension point

這樣「改積木」跟「改過去」是兩件不同的事情。

現在配置可以變，但歷史不能消失。

3. 最重要的是「滾動修改的影響範圍」
例如使用者突然說：

「角色死亡後可以重生。」

AI 不應該直接修改十幾個已完成積木。

它應該先判斷：

新需求
 ↓
可能影響

[死亡系統]      ← 直接影響
[角色狀態]      ← 直接影響
[存檔系統]      ← 可能影響
[戰鬥系統]      ← 間接影響
[UI]            ← 可能影響

其他積木
 ↓
無影響
然後告訴你：

這個需求需要修改「死亡系統」與「角色狀態」兩個積木，可能影響存檔。其他已完成積木不需要重新處理。

這就解決你講的：

「才不會講了一句，又動到前面的。」

4. 所以我會再加一個非常重要的東西：Change Request
不要讓自然語言直接變成程式碼。

流程變成：

使用者新需求
      ↓
Change Request
      ↓
AI 找出受影響積木
      ↓
影響分析
      ↓
修改積木配置
      ↓
確認
      ↓
只重新排程受影響部分
      ↓
實作
      ↓
測試
例如：

CR-023

需求：
「NPC 也可以使用武器」

Affected:
  ✓ Weapon System
  ✓ Combat System

Unaffected:
  ✓ Save System
  ✓ UI System
  ✓ Map System

Required changes:
  Weapon.owner → Entity
  不再限定 Player

Future constraint:
  PvP compatibility 保留

Re-test:
  ✓ Player weapon
  ✓ NPC weapon
  ✓ Damage calculation
這樣 AI 就不會因為一句話而「失憶式重構」。

5. 而且這會讓你的「長期記憶」真正有價值
因為記憶不只是：

「以前我們說過 PvP。」

而是：

Project Memory
    ↓
Future Constraint: PvP
    ↓
Weapon Block
    ↓
目前不實作 multiplayer
但 Interface 不綁死 Player
    ↓
未來 PvP 時不用重新拆 Weapon System
所以每一次滾動修改，都會同時回答三件事：

① 現在要改什麼？
② 為什麼要改？
③ 這次修改會不會破壞之前的決定？

這三個問題其實就是你這個 Harness 跟一般 Coding Agent 最大的差異。

我甚至會把整個核心模型定成：

PROJECT MEMORY
      ↓
   BLUEPRINT
      ↓
 ┌───────────────┐
 │   Building    │
 │     Block     │
 │               │
 │ config        │
 │ contract      │
 │ decisions     │
 │ constraints   │
 │ future        │
 │ history       │
 └───────────────┘
      ↕
 Rolling Change
      ↓
 Impact Analysis
      ↓
 Schedule
      ↓
 Implementation
      ↓
 Test
      ↓
 Update Block
      ↓
 Project Memory
積木不是「一次建立、永遠不變」。

而是：

可以持續滾動演進，但每次演進都必須知道「改了哪裡、為什麼改、影響誰、哪些東西不需要動」。

我覺得這個方向已經非常接近你真正要做的 Harness 核心了。你原本的「Puzzle → Building Block」在這裡也就自然完成了：Puzzle 解決的是「怎麼拼」，Building Block 解決的是「怎麼長期演進」。

然後積木會有依賴關係 例如這個積木得構築在這個積木之上 才會被實現 當改動依賴項目時 上面會被影響的也會一清二楚 而不是像現在單靠語言描述 光是代詞與主詞就可能導致搞錯 或是定義上的內容不匹配導致ＡＩ又憑空造了一個東西 這個在設計前期不容易察覺 但越到後期越發現效能被拖垮 改不動
對，而且你現在講到的其實是這個 Harness 最核心、也最有價值的一層：不是只有「積木」，而是「有方向性的依賴圖」。

你指出的問題非常準：

現在 AI Coding 最大的問題，不只是它會寫錯，而是自然語言本身沒有辦法可靠地表達大型工程的結構關係。

例如：

「讓它支援重生。」

這裡的「它」到底是角色？NPC？玩家？死亡系統？

即使 AI 當下理解對了，幾十輪之後，另一個 Agent 可能把「角色」理解成 PlayerCharacter，另一個地方卻把 Character 當成所有 Entity。

最後就會出現：

原本的定義
Character
  ↓
Player / NPC

AI 新造的東西
Character
  ↓
PlayerCharacter
表面上名字都合理。

但實際上已經形成兩套模型。

而且最可怕的是，這種錯誤通常不是一開始就爆。

所以「積木」其實應該是有型別與連接埠的
例如：

                    ┌─────────────────┐
                    │ Entity System   │
                    │                 │
                    │ Entity          │
                    │ State           │
                    │ Identity        │
                    └────────┬────────┘
                             │
                             │ depends on
                             ▼
                    ┌─────────────────┐
                    │ Combat System   │
                    │                 │
                    │ Damage          │
                    │ Health          │
                    │ Death          │
                    └────────┬────────┘
                             │
                             │ depends on
                             ▼
                    ┌─────────────────┐
                    │ Respawn System  │
                    │                 │
                    │ RespawnPolicy   │
                    │ SpawnPoint      │
                    └─────────────────┘
這時候 AI 不需要靠：

「Respawn 是建立在角色死亡之後……」

這種自然語言去猜。

它直接看到：

Respawn System
    depends_on
        Combat System
            depends_on
                Entity System
更重要的是：依賴不是只有「先做誰」
這點我覺得要特別抓住。

你的依賴關係其實至少有三種：

① Construction Dependency
沒有 A，就不能建 B。

Entity
  ↓
Combat
  ↓
Weapon
所以：

Entity 還沒完成，Combat 不能實作。

② Runtime Dependency
A 和 B 已經存在，但 B 執行時需要 A。

Weapon
   ─────uses─────> Combat
這跟「建構順序」不完全相同。

③ Contract Dependency
兩個積木之間真正重要的是：

A
 ↓
提供什麼
 ↓
Contract
 ↓
B
例如：

Entity System

Output:
EntityId
EntityState
EntityType
Combat：

Input:
EntityId
EntityState

Output:
DamageResult
DeathEvent
那麼 Respawn：

Input:
DeathEvent
EntityId

Output:
RespawnCommand
這時候 AI 就不能自己憑空發明：

CharacterDeathEvent
如果 Blueprint 已經定義的是：

DeathEvent
那它就應該使用既有 Contract。

除非它提出：「目前 Contract 不足，需要修改 Blueprint。」

這就是你前面講的「AI 又憑空造一個東西」的根本解法。

而依賴圖最大的價值，就是「改動會往上游傳播」
假設：

Entity
   ↓
Combat
   ↓
Weapon
   ↓
Skill
   ↓
Boss AI
現在你修改 Entity：

Entity.id
從：

int
變成：

UUID
正常的 AI Coding Agent 很可能只看到：

修改 Entity ID。

然後改完跑測試。

但你的 Harness 應該立即知道：

Entity
  │
  ├── Combat       ⚠ affected
  │      └── Weapon       ⚠ affected
  │             └── Skill       ⚠ affected
  │                    └── Boss AI       ⚠ affected
  │
  ├── Inventory   ⚠ affected
  │
  └── Save System ⚠ affected
然後產生：

Dependency Impact Detected

Changed:
Entity.id : int → UUID

Potentially affected:
7 blocks
12 contracts
23 implementation files
4 test groups
這個時候 AI 不能直接開始改 23 個檔案。

它應該先讓你看到：

「這個底層積木的 Contract 改變，會向上影響哪些積木。」

這才是真正的工程溝通。

而且這正好解決你說的「前期看不出來，後期才爆」
這其實可以稱為：

Structural Drift（結構漂移）

一開始：

AI A：
Character = Player

AI B：
Character = Entity
兩邊都能編譯。

甚至：

Unit Test
✓
Integration Test
✓
所以你根本不知道已經開始歪掉。

半年後：

Character
├── PlayerCharacter
├── NPCCharacter
├── EnemyCharacter
├── CombatCharacter
└── NetworkCharacter
突然發現：

「為什麼這些東西都有 Character？」

因為 AI 每一次都在自然語言裡重新解釋同一個名詞。

最後就會變成：

同一個概念有五個實作。

這就是你說的：

「越到後期越發現效能被拖垮，改不動。」

所以 Blueprint 其實要變成「工程語意圖」
我現在會把它從單純的 Blueprint 再提升一層：

Project Memory
       │
       ▼
┌─────────────────────────────┐
│      Semantic Blueprint     │
│                             │
│  Blocks                    │
│  Contracts                 │
│  Dependencies              │
│  Ownership                 │
│  Definitions               │
│  Constraints               │
│  Decisions                 │
│  Future Directions         │
│  Change History             │
└──────────────┬──────────────┘
               │
               ▼
        Dependency Graph
               │
       ┌───────┴───────┐
       ▼               ▼
 Implementation     Impact Analysis
       │               │
       └───────┬───────┘
               ▼
             Tests
程式碼反而變成這張圖的其中一種實現結果。

這個觀念很重要。

不是：

AI 看程式碼 → 猜系統 → 修改程式碼。

而是：

AI 看工程語意圖 → 找到相關積木 → 確認 Contract → 修改 → 驗證程式碼仍符合圖。

最後還有一個我覺得你這套系統一定要有的機制
「禁止隱式建立」
假設 AI 要做：

NPC 使用武器。

它發現目前沒有：

WeaponUser
AI 不能想：

「那我建立一個 WeaponUser 類別好了。」

而應該停下：

⚠ Blueprint Gap

Current blocks define:
  Player → Weapon

Requested:
  NPC → Weapon

No existing contract describes
generic weapon ownership.

Possible resolutions:

[ A ] Extend Weapon contract
[ B ] Create WeaponUser abstraction
[ C ] Allow NPC-specific adapter
[ D ] Add new block
這個東西非常重要。

因為**「缺東西」跟「我可以自由創造東西」是完全不同的事情。**

AI 可以提案，但不能偷偷創造新的工程語意。

這樣你的 Harness 最後會形成一個很漂亮的原則：

自然語言負責提出意圖。

積木負責承載結構。

Contract 負責定義語意。

Dependency Graph 負責描述關係。

Change Analysis 負責控制影響範圍。

程式碼負責實現。

測試負責驗證。

而且這也讓你前面說的「滾動式修改」成立了：

可以一直改，但每一次改動都必須沿著圖走。

因此 AI 不會因為一句模糊的話，就在工程裡「憑空長出另一套東西」。這才真正能解決大型專案越做越亂、最後「改不動」的問題。






