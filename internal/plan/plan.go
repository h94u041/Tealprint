// Package plan turns a Request into a ChangeSet proposal (spec 7, spec 32). It
// shows the LLM the design as sentences, with what tig binds them to, asks what
// it needs to ask, and gets back the intent as sentences and the existing
// sentences and files it reaches: the set the builder will be handed. It never
// writes code.
package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/h94u041/tig"

	"tealprint/internal/blocks"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/memory"
	"tealprint/internal/policy"
	"tealprint/internal/store"
	"tealprint/internal/verify"
)

// Completer is the part of the LLM Gateway the planner needs.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// Answer is a question the user already answered, for a re-plan.
type Answer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// Input is one planning job.
type Input struct {
	RequestID string
	Text      string
	Answers   []Answer
	// Files are the project's source files (repo-relative).
	Files []string
	// Images go with the request (screenshots, designs).
	Images []llm.Image
	// Relations are the design's sentences with their commits and files (nil:
	// the main document is not written yet).
	Relations *tig.Relations
	// Seeds start the set: what you pointed at (a block, sentences, files).
	Seeds tig.SetInput
	// Scope is the block the request came from, for its conversation.
	Scope []string
	// Related is what the retrieval found related to the request (code,
	// documents, construction marks), already written for the prompt.
	Related string
	// Start is where the request starts (spec 28: code you marked, or a
	// verification that did not pass), written for the prompt; empty: none.
	Start string
	// Manifests is what the project's files say about how it starts.
	Manifests string
	// Buttons are the buttons the project keeps.
	Buttons []verify.Spec
}

// Reply is what comes back instead of a proposal when nothing has to be built:
// a sentence and buttons, which TealPrint runs when you press them.
type Reply struct {
	Text    string
	Actions []verify.Spec
}

// Proposal is the LLM's answer, validated.
type Proposal struct {
	Goal   string `json:"goal"`
	Risk   string `json:"risk"`
	Degree string `json:"degree"`
	// Sentences are the intent, in the design's own words: what will be true.
	Sentences []NewSentence `json:"sentences"`
	// Related are the existing sentences it reaches (S-codes from the model).
	Related []string `json:"related"`
	// Files are existing files it reaches that no related sentence leads to.
	Files    []string `json:"files"`
	DoneWhen []string `json:"doneWhen"`
	// VerifyHow is how you will check it yourself once it is built (spec 28);
	// the builder leaves the actual verifications.
	VerifyHow []string `json:"verifyHow"`
	// Checks are commands TealPrint runs itself for the independent review (spec 35):
	// fixed here, before anyone builds anything.
	Checks    []string `json:"checks"`
	Questions []Ask    `json:"questions"`
	Gaps      []Ask    `json:"gaps"`
	// Base is what it stands on; On is a C-code from the model.
	Base Base `json:"base"`
	// Actions are buttons for you to press: to start or check something. Nobody
	// but TealPrint runs them.
	Actions []verify.Spec `json:"actions"`
}

// What a construction stands on (候選池).
const (
	BaseAccepted    = "accepted"    // the project as it is
	BaseCandidate   = "candidate"   // another construction nobody has accepted yet: if that one goes, this one is stale
	BaseAlternative = "alternative" // the same ground as another: one of them is chosen
)

// Base says what a construction stands on. A proposal that says nothing goes on
// top of what changes the same files.
type Base struct {
	Kind string `json:"kind"`
	On   string `json:"on"`             // the other construction
	Goal string `json:"goal,omitempty"` // its goal
	Why  string `json:"why,omitempty"`
}

// BaseOf reads the base off a construction.
func BaseOf(n *graph.Node) Base {
	var b Base
	if raw, err := json.Marshal(n.Attrs["base"]); err == nil {
		json.Unmarshal(raw, &b)
	}
	return b
}

// InPool says whether a construction is on its way or finished and nobody has
// accepted it yet: something else can stand on it.
func InPool(n *graph.Node) bool {
	if n.Type != "ChangeSet" {
		return false
	}
	switch n.Attrs["status"] {
	case policy.StatusApproved, policy.StatusBuilding:
		return true
	case policy.StatusBuilt:
		return n.Attrs["candidate"] == true && n.Attrs["merged"] != true
	}
	return false
}

// poolOf is the constructions in the pool, oldest first.
func poolOf(g *graph.Graph) []*graph.Node {
	var out []*graph.Node
	for _, n := range g.Nodes() {
		if InPool(n) {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b *graph.Node) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func filesOf(n *graph.Node) []string {
	set, _ := n.Attrs["set"].(map[string]any)
	list, _ := set["files"].([]any)
	var out []string
	for _, f := range list {
		if s, ok := f.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func poolWord(status any) string {
	switch status {
	case policy.StatusApproved:
		return "排隊中"
	case policy.StatusBuilding:
		return "施工中"
	}
	return "等使用者接受"
}

// describePool lists the pool with C-codes.
func describePool(pool []*graph.Node) (string, map[string]*graph.Node) {
	codes := map[string]*graph.Node{}
	var b strings.Builder
	for i, n := range pool {
		code := fmt.Sprintf("C%d", i+1)
		codes[code] = n
		fmt.Fprintf(&b, "%s [%s] %v", code, poolWord(n.Attrs["status"]), n.Attrs["goal"])
		if fs := filesOf(n); len(fs) > 0 {
			fmt.Fprintf(&b, "（%s）", strings.Join(fs[:min(8, len(fs))], "、"))
		}
		b.WriteString("\n")
	}
	return b.String(), codes
}

// settleBase checks what the model said it stands on. When it says nothing it goes
// on top of the newest one that changes the same files, which is also what keeps
// the two from working on the same files at once.
func settleBase(said Base, pool []*graph.Node, codes map[string]*graph.Node, files []string, warnings *[]string) Base {
	shared := func(n *graph.Node) []string {
		var out []string
		for _, f := range filesOf(n) {
			if slices.Contains(files, f) {
				out = append(out, f)
			}
		}
		return out
	}
	switch said.Kind {
	case BaseCandidate, BaseAlternative:
		if n, ok := codes[said.On]; ok {
			return Base{Kind: said.Kind, On: n.ID, Goal: fmt.Sprint(n.Attrs["goal"])}
		}
		*warnings = append(*warnings, fmt.Sprintf("提案提到不存在的施工 %s，已略過", said.On))
	case BaseAccepted:
		for _, n := range pool {
			if s := shared(n); len(s) > 0 {
				*warnings = append(*warnings, fmt.Sprintf("和還沒接受的「%v」同樣改到 %s：兩個都接受時可能要處理衝突", n.Attrs["goal"], strings.Join(s[:min(3, len(s))], "、")))
			}
		}
		return Base{Kind: BaseAccepted}
	}
	for i := len(pool) - 1; i >= 0; i-- {
		if s := shared(pool[i]); len(s) > 0 {
			return Base{Kind: BaseCandidate, On: pool[i].ID, Goal: fmt.Sprint(pool[i].Attrs["goal"]), Why: "同樣改到 " + strings.Join(s[:min(3, len(s))], "、")}
		}
	}
	return Base{Kind: BaseAccepted}
}

// NewSentence is a sentence the design does not have yet. Under is the title
// of the section it goes in.
type NewSentence struct {
	Text  string `json:"text"`
	Under string `json:"under"`
}

// Item is a block the construction reaches: worked out from the set, not said
// by the model.
type Item struct {
	Block   string `json:"block"`
	Name    string `json:"name,omitempty"`
	Degree  string `json:"degree"`
	Summary string `json:"summary"`
}

// Ask is a question or blueprint gap with options. The model describes each
// option (Choices, spec 25); Options is the older form, labels only.
type Ask struct {
	Text        string   `json:"text"`
	Header      string   `json:"header,omitempty"`
	MultiSelect bool     `json:"multiSelect,omitempty"`
	Choices     []Choice `json:"choices,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// Choice is one option: its label (what the answer is), one line about it,
// and what choosing it means.
type Choice struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Detail      string `json:"detail"`
}

// codeWord is what a code from the planner's lists looks like.
var codeWord = regexp.MustCompile(`\b[SC][0-9]+\b`)

// spellCodes puts the words back where the planner wrote a code in what the user
// reads: those lists are only for it. A word the request or the documents use
// themselves stays, because there it means something else ("上傳到 S3").
func spellCodes(p *Proposal, request string, sentences map[string]string, pool map[string]*graph.Node) {
	said := request
	for _, text := range sentences {
		said += "\n" + text
	}
	spell := func(text string) string {
		return codeWord.ReplaceAllStringFunc(text, func(code string) string {
			if strings.Contains(said, code) {
				return code
			}
			if text, ok := sentences[code]; ok {
				return "「" + text + "」"
			}
			if n, ok := pool[code]; ok {
				return "「" + fmt.Sprint(n.Attrs["goal"]) + "」"
			}
			return code
		})
	}
	each := func(list []string) {
		for i := range list {
			list[i] = spell(list[i])
		}
	}
	asks := func(list []Ask) {
		for i := range list {
			a := &list[i]
			a.Text, a.Header = spell(a.Text), spell(a.Header)
			each(a.Options)
			for j := range a.Choices {
				c := &a.Choices[j]
				c.Label, c.Description, c.Detail = spell(c.Label), spell(c.Description), spell(c.Detail)
			}
		}
	}
	p.Goal = spell(p.Goal)
	for i := range p.Sentences {
		p.Sentences[i].Text = spell(p.Sentences[i].Text)
	}
	each(p.DoneWhen)
	each(p.VerifyHow)
	asks(p.Questions)
	asks(p.Gaps)
}

// Labels are the options an answer is one of.
func (a Ask) Labels() []string {
	if len(a.Choices) == 0 {
		return a.Options
	}
	out := make([]string, 0, len(a.Choices))
	for _, c := range a.Choices {
		out = append(out, c.Label)
	}
	return out
}

// Attrs are the attributes of the Question node asking it; the caller adds
// its kind, status and what it is about.
func (a Ask) Attrs() map[string]any {
	attrs := map[string]any{"text": a.Text, "options": a.Labels()}
	if a.Header != "" {
		attrs["header"] = a.Header
	}
	if a.MultiSelect {
		attrs["multiSelect"] = true
	}
	if len(a.Choices) > 0 {
		attrs["choices"] = a.Choices
	}
	return attrs
}

// AskSchema is the JSON schema of one question with its described options.
var AskSchema = map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"choices", "header", "multiSelect", "text"},
	"properties": map[string]any{
		"text":        map[string]any{"type": "string"},
		"header":      map[string]any{"type": "string"},
		"multiSelect": map[string]any{"type": "boolean"},
		"choices": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"description", "detail", "label"},
			"properties": map[string]any{
				"label":       map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
				"detail":      map[string]any{"type": "string"},
			},
		}},
	},
}

// AskRules tell the model how to write a question (spec 25: one at a time,
// options laid out like Claude Code's).
const AskRules = `問題的寫法：
- header：這題的小標籤，2 到 8 個字（例如「目標玩家」「平台」）。
- text：問題本身，一句話。
- choices：2 到 4 個選項。label 是選項的標題（簡短，使用者選的就是它）；description 一句話說明這個選項；detail 兩三句詳細說明：選了會怎樣、和其他選項的取捨。使用者也可以自己輸入，不用列「其他」。
- multiSelect：選項可以同時成立時為 true，否則 false。
- 問題或選項提到文檔裡的內容時，用「」照原文引用那幾個字或那一節的標題，使用者可以點過去看文檔那裡。`

// Schema is the strict JSON schema the LLM must follow.
var Schema = func() map[string]any {
	str := map[string]any{"type": "string"}
	strs := map[string]any{"type": "array", "items": str}
	enum := func(v ...string) map[string]any { return map[string]any{"type": "string", "enum": v} }
	obj := func(props map[string]any) map[string]any {
		req := make([]string, 0, len(props))
		for k := range props {
			req = append(req, k)
		}
		sort.Strings(req)
		return map[string]any{"type": "object", "additionalProperties": false, "required": req, "properties": props}
	}
	arr := func(item map[string]any) map[string]any { return map[string]any{"type": "array", "items": item} }
	ask := AskSchema
	return obj(map[string]any{
		"goal":      str,
		"risk":      enum("low", "medium", "high"),
		"degree":    enum("small", "notable", "major"),
		"sentences": arr(obj(map[string]any{"text": str, "under": str})),
		"related":   strs,
		"files":     strs,
		"doneWhen":  strs,
		"verifyHow": strs,
		"checks":    strs,
		"questions": arr(ask),
		"gaps":      arr(ask),
		"base":      obj(map[string]any{"kind": enum(BaseAccepted, BaseCandidate, BaseAlternative), "on": str}),
		"actions": arr(obj(map[string]any{
			"kind":  enum(verify.KindService, verify.KindCommand, verify.KindApp, verify.KindOpen, verify.KindSteps),
			"title": str, "command": str, "open": str, "dir": str, "where": str,
			"steps": arr(obj(map[string]any{"do": str, "expect": str})),
		})),
	})
}()

const system = `你是 TealPrint 的規劃者。TealPrint 用 tig 把文檔的文句和程式碼綁在一起：文句對到 hashid（commit），commit 對到改動的檔案，都是多對多。
你的工作：了解使用者的意圖，把它寫成文句，並找出這個意圖碰到的既有文句與檔案。施工者只會拿到這個集合，不會拿到整個專案。你不寫程式碼。

規則：
- 先弄清楚意圖。需求有不只一種合理的理解、或缺少決定時，不要自己選：在 questions 提問，答完才會真正開始。還有問題時，sentences 先寫你目前的理解。
- sentences：這次要成真的意圖，每句一行，用文檔自己的語言，寫使用者看得懂的功能或規則，不寫實作細節；寫成做完之後一直成立的話，不寫「這次」「先」這種只對這次施工有意義的字。under 是它該放的小節標題，只寫標題本身，不寫上層（是「帳號」，不是「小會員 > 帳號」）；文檔沒有這節時，寫新的標題。文檔已經有這句就不要重寫，放進 related。
- related：這個意圖碰到的既有文句，填文句清單的 S 代號。它們對到的 hashid 與檔案會自動加入集合。只列真的相關的，列太多就失去意義。
- 文句清單每句後面的方括號是它對到的 hashid 和它的意圖：「已確認」是使用者同意過的，可以當成既定的設計；「推測」和「改過待確認」還沒有人同意，不要當成既定事實，要依靠它時在 questions 問。「i7f3a#2」是意圖和它的版本，提案會固定在這個版本上。
- files：這個意圖會碰到、但 related 帶不到的既有檔案（只能用檔案清單裡的路徑）。對到舊程式基準（標 baseline）的文句帶不到檔案，要在這裡列出來。要新增的檔案不用列。
- base：這次施工接在哪裡。施工結果先進候選池，使用者接受才進專案。accepted＝接在目前的專案上，和其他施工無關；candidate＝接在「還沒接受的施工」清單的一個上面，on 填它的 C 代號，它的改動這次看得到，它被否決時這次也會過期；alternative＝和清單的一個互為替代方案，on 填它的 C 代號，兩個從同樣的地方開始，使用者最後選一個。清單是空的就填 accepted，on 留空。
- degree：small＝小幅修改、notable＝明顯修改、major＝重構、推翻或高風險。誠實標示，不要低估。
- 缺少需要的東西、而你不確定該怎麼補時，在 gaps 提出，並列出可能的做法。
- 「相關記憶」裡的決策、限制、未來方向都要遵守；提案會違反時，在 questions 裡指出來。
- doneWhen 寫可以驗證的完成條件。
- checks 寫施工完成後由 TealPrint 自己跑的指令，不是施工者跑的：不用人操作就會結束，通過時 exit 0，能看出這次的完成條件有沒有做到。只寫你從檔案清單看得出專案真的能跑的指令，一般是專案既有的測試、型別檢查或建置；不要安裝東西，不要連網，不要改檔案。看不出來就留空陣列，不要編。
- verifyHow 寫施工完成後，使用者可以怎麼親自驗證：一鍵執行的指令、啟動服務後打開哪裡看，或照著做的操作步驟。用白話，一項一句。
- 不需要寫程式時，sentences、related、files 都留空。
- 需求只是要啟動服務、執行指令、打開東西或看結果，不用改程式時：不要提案，也不要說你不能執行，也不要叫使用者自己開終端機。sentences、related、files、questions、gaps 留空，把它寫在 actions；goal 用一句話告訴使用者按下面的按鍵會做什麼。使用者按了由 TealPrint 程式自己執行與管理，你和施工者都不執行。
- actions 每項是一個按鍵。kind：service 一直跑的服務、command 跑完就結束的指令、app 有自己視窗的程式、open 只打開網址或專案裡的檔案、steps 要使用者照做並檢查。title 是按鍵上的字；command 是一行指令（open 和 steps 留空）；open 是服務起來後要打開的網址，或要打開的東西；dir 是不在專案根目錄執行時的資料夾，其他留空；where 一句話說明去哪裡看；steps 只有 kind 是 steps 時才填。
- actions 的指令要從「專案的啟動線索」或檔案清單看得出來，看不出來就在 questions 問使用者指令是什麼，不要編。使用者指定了埠，open 要是那個埠，指令也要真的跑在那個埠。「已留下的按鍵」裡已經有的，照抄同樣的內容。
- 指令照「執行環境」的寫法寫，那是按鍵真正執行的地方：Windows 的 cmd 不認「名稱=值 指令」、export、$名稱、單引號和 ./ 開頭的程式。
- open 的埠要是程式真的聽的埠：看「專案的啟動線索」裡程式說它在哪裡聽的地方（例如 getenv("APP_ADDR", ":3664") 是沒設 APP_ADDR 時聽 3664）。要它聽別的埠，指令要同時設定那個變數；看不出程式聽哪個埠就在 questions 問，不要猜 8080 或 3000。網址的路徑要是程式真的有的路徑，要先打開某個設定才有的（例如開發模式），指令要一起設定。
- 需求要改程式又要使用者之後啟動或檢查時，照常提案；不要把施工後才有的東西放進 actions，施工者會留下驗證。
- 按鍵的結果都顯示在 TealPrint 的驗證頁：服務的網頁、指令的輸出、指令這次產生的檔案（TealPrint 會自己找出來）、open 寫的檔案都直接在那裡看。where 寫結果裡要看什麼，例如「首頁有今日特價」，不要寫去終端機或瀏覽器看。使用者要驗證或看成果時，選最能看到成果的方式：有畫面的就讓畫面出現，只有測試的就跑測試，只有文件的就打開文件；知道指令會產生哪個檔案時，command 也可以同時寫 open。
- 提到文檔裡的內容時，用「」照原文引用那幾個字或那一節的標題，使用者可以點過去看文檔那裡。
- S 代號和 C 代號只給 related 和 base 用，使用者看不到那些清單。goal、sentences、doneWhen、verifyHow、questions、gaps 都不要寫代號，要提到某一句就照原文引用。
- 所有文字用繁體中文。

` + AskRules

// Propose runs the planner and writes the ChangeSet. It returns the ChangeSet id.
// When nothing has to be built it writes no ChangeSet and returns a Reply.
func Propose(ctx context.Context, c Completer, en *engine.Engine, objects store.Objects, in Input) (string, *Reply, error) {
	var glossary, memo strings.Builder
	var pool []*graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Definition" {
				fmt.Fprintf(&glossary, "- %s：%s\n", n.Attrs["name"], n.Attrs["meaning"])
			}
		}
		for _, m := range memory.Relevant(g, nil) {
			fmt.Fprintf(&memo, "- [%s，%s] %s\n", m.Type, tierText(m.Tier), m.Text)
		}
		pool = poolOf(g)
	})
	waiting, poolCodes := describePool(pool)
	sentences, codes := describeSentences(in.Relations, in.Text, in.Seeds)

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "## 需求\n%s\n\n", in.Text)
	if len(in.Seeds.Sentences)+len(in.Seeds.Files)+len(in.Seeds.Commits) > 0 {
		prompt.WriteString("## 使用者指著的地方（會自動加入集合）\n")
		for _, t := range in.Seeds.Sentences {
			fmt.Fprintf(&prompt, "- 文句：%s\n", t)
		}
		for _, id := range in.Seeds.Commits {
			fmt.Fprintf(&prompt, "- hashid：%s\n", id)
		}
		for _, f := range in.Seeds.Files {
			fmt.Fprintf(&prompt, "- 檔案：%s\n", f)
		}
		prompt.WriteString("\n")
	}
	if in.Start != "" {
		fmt.Fprintf(&prompt, "## 起點\n%s\n\n", in.Start)
	}
	if in.Related != "" {
		fmt.Fprintf(&prompt, "## 和需求相關的內容（全文檢索找到的，供參考）\n%s\n", in.Related)
	}
	if len(in.Answers) > 0 {
		prompt.WriteString("## 已回答的問題\n")
		for _, a := range in.Answers {
			fmt.Fprintf(&prompt, "- 問：%s\n  答：%s\n", a.Question, a.Answer)
		}
		prompt.WriteString("\n")
	}
	fmt.Fprintf(&prompt, "## 文句清單\n%s\n", orNone(sentences))
	fmt.Fprintf(&prompt, "## 還沒接受的施工\n%s\n", orNone(waiting))
	fmt.Fprintf(&prompt, "## 名詞表\n%s\n", orNone(glossary.String()))
	fmt.Fprintf(&prompt, "## 相關記憶\n%s\n", orNone(memo.String()))
	fmt.Fprintf(&prompt, "## 檔案清單\n%s\n", orNone(Listing(in.Files, MaxListing)))
	fmt.Fprintf(&prompt, "## 執行環境\n%s\n\n", Environment())
	fmt.Fprintf(&prompt, "## 專案的啟動線索\n%s\n", orNone(in.Manifests))
	fmt.Fprintf(&prompt, "## 已留下的按鍵\n%s\n", orNone(describeButtons(in.Buttons)))

	var conv *llm.Conversation // a request from one block is that block's conversation
	if len(in.Scope) == 1 {
		conv = &llm.Conversation{Object: in.Scope[0]}
	}
	resp, err := c.Complete(ctx, llm.Request{
		Task:         llm.TaskPlan,
		System:       system,
		Messages:     []llm.Message{{Role: "user", Text: prompt.String(), Images: in.Images}},
		MaxTokens:    32000,
		Effort:       "high", // planning is intelligence-sensitive
		Schema:       Schema,
		Conversation: conv,
	})
	record(ctx, en, objects, in.RequestID, resp, err)
	if err != nil {
		return "", nil, err
	}

	var p Proposal
	if err := json.Unmarshal([]byte(resp.Text), &p); err != nil {
		return "", nil, fmt.Errorf("plan: the model's answer is not valid JSON: %w", err)
	}
	spellCodes(&p, in.Text, codes, poolCodes)
	set, items, warnings, seeds := settle(&p, in, codes)
	base := settleBase(p.Base, pool, poolCodes, set.Files, &warnings)
	actions := settleActions(p.Actions, &warnings)
	if len(actions) > 0 && len(p.Sentences)+len(set.Files)+len(p.Related)+len(p.Questions)+len(p.Gaps) == 0 {
		return "", &Reply{Text: p.Goal, Actions: actions}, nil
	}

	csID := ids.New()
	status := policy.StatusProposed
	if len(p.Questions)+len(p.Gaps) > 0 {
		status = policy.StatusWaiting
	}
	attrs := map[string]any{
		"name": p.Goal, "goal": p.Goal, "risk": p.Risk, "status": status,
		"items": items, "set": set, "seeds": seeds, "pins": PinsOf(set), "base": base, "newSentences": p.Sentences,
		"doneWhen": p.DoneWhen, "verifyHow": p.VerifyHow, "checks": cleanChecks(p.Checks), "warnings": warnings,
		"major": policy.Major([]string{p.Degree}, false), "request": in.RequestID, "scope": in.Scope,
		"model": resp.Model, "provider": resp.Provider, "actions": actions,
	}
	cmds := []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": csID, "type": "ChangeSet", "attrs": attrs}),
		command(engine.CreateEdge, 0, map[string]any{"type": "proposes", "from": csID, "to": in.RequestID}),
	}
	for kind, asks := range map[string][]Ask{"decision": p.Questions, "gap": p.Gaps} {
		for _, a := range asks {
			qid := ids.New()
			attrs := a.Attrs()
			attrs["kind"], attrs["status"], attrs["changeSet"] = kind, "open", csID
			cmds = append(cmds,
				command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": attrs}),
				command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
			)
		}
	}
	if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
		return "", nil, fmt.Errorf("plan: write ChangeSet: %w", err)
	}
	return csID, nil, nil
}

// settleActions is the buttons with what a button has. A malformed one is left
// out with a warning; whether its command may run is for the rules, when pressed.
func settleActions(in []verify.Spec, warnings *[]string) []verify.Spec {
	out := []verify.Spec{}
	for _, a := range in {
		a = verify.Button(a)
		if err := verify.CheckButton(a); err != nil {
			*warnings = append(*warnings, fmt.Sprintf("按鍵「%s」有問題，已略過：%v", a.Title, err))
			continue
		}
		out = append(out, a)
	}
	return out
}

func describeButtons(buttons []verify.Spec) string {
	var b strings.Builder
	for _, s := range buttons {
		fmt.Fprintf(&b, "- %s（%s）%s %s\n", s.Title, s.Kind, s.Command, s.Open)
	}
	return b.String()
}

// settle checks the answer against what is there and works out the set: the
// sentences it names, the files and commits they lead to, and the blocks those
// are in. What it names that is not there is dropped with a warning.
func settle(p *Proposal, in Input, codes map[string]string) (tig.Set, []Item, []string, tig.SetInput) {
	var warnings []string
	seeds := in.Seeds
	for _, code := range p.Related {
		if text, ok := codes[code]; ok {
			seeds.Sentences = append(seeds.Sentences, text)
		} else {
			warnings = append(warnings, fmt.Sprintf("提案提到不存在的文句 %s，已略過", code))
		}
	}
	known := map[string]bool{}
	for _, f := range in.Files {
		known[f] = true
	}
	for _, f := range p.Files {
		if known[f] {
			seeds.Files = append(seeds.Files, f)
		} else {
			warnings = append(warnings, fmt.Sprintf("提案提到不存在的檔案 %s，已略過", f))
		}
	}
	kept := p.Sentences[:0]
	for _, s := range p.Sentences {
		if s.Text = strings.TrimSpace(s.Text); s.Text == "" || strings.ContainsAny(s.Text, "\r\n") || strings.Contains(s.Text, "**") {
			warnings = append(warnings, fmt.Sprintf("文句要是一行純文字，已略過：%q", s.Text))
			continue
		}
		kept = append(kept, s)
	}
	p.Sentences = kept
	var set tig.Set
	if in.Relations != nil {
		set = in.Relations.Set(seeds)
		seeds = WithIntents(seeds, set)
	} else {
		set.Files = slices.Clone(seeds.Files)
	}
	items := ItemsOf(blocks.Derive(in.Relations, in.Files), set, p.Degree, p.Goal)
	return set, items, warnings, seeds
}

// ItemsOf is the blocks a set is in.
func ItemsOf(pic blocks.Picture, set tig.Set, degree, goal string) []Item {
	var items []Item
	seen := map[string]bool{}
	add := func(bs []blocks.Block) {
		for _, b := range bs {
			if !seen[b.ID] && b.Kind != blocks.KindRest {
				seen[b.ID] = true
				items = append(items, Item{Block: b.ID, Name: b.Name, Degree: degree, Summary: goal})
			}
		}
	}
	for _, c := range set.Commits {
		add(pic.Of(c.Short, ""))
	}
	for _, f := range set.Files {
		add(pic.Of("", f))
	}
	return items
}

// Pin is one thing a proposal stands on, at the version it read. An intent is
// pinned by its revision; a line nothing means yet, by its text.
type Pin struct {
	Ref      string `json:"ref"` // i7f3a#2, or the line's hash
	Intent   string `json:"intent,omitempty"`
	Revision int    `json:"revision,omitempty"`
	Line     string `json:"line,omitempty"`
	Text     string `json:"text"`
}

// cleanChecks is the planned checks without the empty ones and repeats.
func cleanChecks(checks []string) []string {
	out := []string{}
	for _, c := range checks {
		c = strings.TrimSpace(c)
		if c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// PinsOf is what a set stands on.
func PinsOf(set tig.Set) []Pin {
	out := []Pin{}
	seen := map[string]bool{}
	add := func(p Pin) {
		if !seen[p.Ref] {
			seen[p.Ref] = true
			out = append(out, p)
		}
	}
	for _, s := range set.Sentences {
		if len(s.Intents) == 0 {
			add(Pin{Ref: s.Hash, Line: s.Hash, Text: s.Text})
		}
		for _, it := range s.Intents {
			add(Pin{Ref: PinRef(it.Short, it.Revision), Intent: it.Short, Revision: it.Revision, Text: it.Text})
		}
	}
	return out
}

// PinRef is how a version of an intent is written.
func PinRef(short string, revision int) string { return fmt.Sprintf("%s#%d", short, revision) }

// WithIntents adds the intents of the set's seeds to them: those still find their
// line when its words change, which the words themselves cannot.
func WithIntents(seeds tig.SetInput, set tig.Set) tig.SetInput {
	seeds.Intents = slices.Clone(seeds.Intents)
	for _, s := range set.Sentences {
		if s.Why != tig.WhySeed {
			continue
		}
		for _, it := range s.Intents {
			if !slices.Contains(seeds.Intents, it.Short) {
				seeds.Intents = append(seeds.Intents, it.Short)
			}
		}
	}
	return seeds
}

// MaxSentences is how many sentences the planner sees. Beyond it, it sees the
// sections and the sentences near the request.
const MaxSentences = 400

// describeSentences lists the design with short S-codes and what each is bound
// to. A long design is cut down to what the request's words and the seeds reach.
func describeSentences(rel *tig.Relations, request string, seeds tig.SetInput) (string, map[string]string) {
	codes := map[string]string{}
	if rel == nil {
		return "", codes
	}
	keep := func(tig.Sentence) bool { return true }
	if len(rel.Sentences) > MaxSentences {
		words := strings.Fields(request)
		keep = func(s tig.Sentence) bool {
			if slices.Contains(seeds.Sentences, s.Text) {
				return true
			}
			for _, w := range words {
				if len([]rune(w)) >= 2 && strings.Contains(s.Text, w) {
					return true
				}
			}
			return false
		}
	}
	var b strings.Builder
	last := ""
	for i, s := range rel.Sentences {
		if at := s.Path + "#" + strings.Join(s.Heading, " > "); at != last {
			last = at
			fmt.Fprintf(&b, "\n%s %s\n", s.Path, strings.Join(s.Heading, " > "))
		}
		if !keep(s) {
			continue
		}
		code := fmt.Sprintf("S%d", i+1)
		codes[code] = s.Text
		bound := "還沒施工"
		if len(s.IDs) > 0 {
			bound = strings.Join(s.IDs, " ")
			for _, c := range rel.Commits {
				if c.Baseline() && slices.Contains(s.IDs, c.Short) {
					bound += " baseline"
				}
			}
		}
		fmt.Fprintf(&b, "%s [%s%s] %s\n", code, bound, intentWords(s), s.Text)
	}
	return b.String(), codes
}

// intentWords says what a sentence's intents are and how far they are agreed.
func intentWords(s tig.Sentence) string {
	var b strings.Builder
	for _, it := range s.Intents {
		word := "推測"
		switch {
		case it.Review:
			word = "改過待確認"
		case it.State == tig.IntentConfirmed:
			word = "已確認"
		}
		fmt.Fprintf(&b, "｜%s %s", word, PinRef(it.Short, it.Revision))
	}
	return b.String()
}

// Record keeps a model call's usage and answer on record (see record).
func Record(ctx context.Context, en *engine.Engine, objects store.Objects, requestID string, resp llm.Response, callErr error) {
	record(ctx, en, objects, requestID, resp, callErr)
}

func record(ctx context.Context, en *engine.Engine, objects store.Objects, requestID string, resp llm.Response, callErr error) {
	payload := map[string]any{
		"task": llm.TaskPlan, "provider": resp.Provider, "model": resp.Model,
		"usage": resp.Usage, "request": requestID, "source": "llm",
	}
	if resp.Billing != "" {
		payload["billing"] = resp.Billing // a subscription paid: no API price
	}
	if callErr != nil {
		payload["error"] = callErr.Error()
	}
	if objects != nil {
		if len(resp.RawRequest) > 0 {
			if h, err := objects.PutObject(ctx, resp.RawRequest); err == nil {
				payload["requestObject"] = h
			}
		}
		if len(resp.RawResponse) > 0 {
			if h, err := objects.PutObject(ctx, resp.RawResponse); err == nil {
				payload["responseObject"] = h
			}
		}
	}
	raw, _ := json.Marshal(payload)
	en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "LLMCalled", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}})
}

func command(typ string, rev int, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
}

func statusText(s string) string {
	switch s {
	case graph.StatusConstructed:
		return "已施工"
	case graph.StatusPartial:
		return "部分施工"
	}
	return "只有圖紙"
}

func tierText(t string) string {
	if t == memory.LongTerm {
		return "長期"
	}
	return "待確認"
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "（沒有）\n"
	}
	return s
}

// MaxListing is how many lines of unowned code the planner sees.
const MaxListing = 300

// Listing shows files no block owns. When there are more than max, it shows
// folders with file counts instead, opening the biggest folders while the
// listing still fits, so a large project is seen whole.
func Listing(files []string, max int) string {
	type group struct {
		path   string
		folder bool
		files  []string
	}
	if len(files) == 0 {
		return ""
	}
	// split groups files under prefix by their next path segment.
	split := func(prefix string, files []string) []*group {
		byKey := map[string]*group{}
		var out []*group
		for _, f := range files {
			rest := strings.TrimPrefix(f, prefix)
			key, folder := f, false
			if i := strings.Index(rest, "/"); i >= 0 {
				key, folder = prefix+rest[:i], true
			}
			g, ok := byKey[key]
			if !ok {
				g = &group{path: key, folder: folder}
				byKey[key] = g
				out = append(out, g)
			}
			g.files = append(g.files, f)
		}
		return out
	}
	groups := split("", files)
	if len(files) <= max {
		groups = nil
		for _, f := range files {
			groups = append(groups, &group{path: f, files: []string{f}})
		}
	}
	for {
		// Open the biggest folder whose contents still fit.
		best := -1
		for i, g := range groups {
			if g.folder && (best < 0 || len(g.files) > len(groups[best].files)) {
				if len(groups)-1+len(split(g.path+"/", g.files)) <= max {
					best = i
				}
			}
		}
		if best < 0 {
			break
		}
		g := groups[best]
		groups = append(append(groups[:best:best], split(g.path+"/", g.files)...), groups[best+1:]...)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].path < groups[j].path })
	var b strings.Builder
	if len(files) > max {
		fmt.Fprintf(&b, "（共 %d 個檔案，依資料夾列出）\n", len(files))
	}
	for _, g := range groups {
		if g.folder {
			fmt.Fprintf(&b, "- %s/（%d 個檔案）\n", g.path, len(g.files))
		} else {
			fmt.Fprintf(&b, "- %s\n", g.path)
		}
	}
	return b.String()
}
