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
	Questions []Ask    `json:"questions"`
	Gaps      []Ask    `json:"gaps"`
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
		"questions": arr(ask),
		"gaps":      arr(ask),
	})
}()

const system = `你是 TealPrint 的規劃者。TealPrint 用 tig 把文檔的文句和程式碼綁在一起：文句對到 hashid（commit），commit 對到改動的檔案，都是多對多。
你的工作：了解使用者的意圖，把它寫成文句，並找出這個意圖碰到的既有文句與檔案。施工者只會拿到這個集合，不會拿到整個專案。你不寫程式碼。

規則：
- 先弄清楚意圖。需求有不只一種合理的理解、或缺少決定時，不要自己選：在 questions 提問，答完才會真正開始。還有問題時，sentences 先寫你目前的理解。
- sentences：這次要成真的意圖，每句一行，用文檔自己的語言，寫使用者看得懂的功能或規則，不寫實作細節；under 是它該放的小節標題（文檔沒有這節時，寫新的標題）。文檔已經有這句就不要重寫，放進 related。
- related：這個意圖碰到的既有文句，填文句清單的 S 代號。它們對到的 hashid 與檔案會自動加入集合。只列真的相關的，列太多就失去意義。
- files：這個意圖會碰到、但 related 帶不到的既有檔案（只能用檔案清單裡的路徑）。對到舊程式基準（標 baseline）的文句帶不到檔案，要在這裡列出來。要新增的檔案不用列。
- degree：small＝小幅修改、notable＝明顯修改、major＝重構、推翻或高風險。誠實標示，不要低估。
- 缺少需要的東西、而你不確定該怎麼補時，在 gaps 提出，並列出可能的做法。
- 「相關記憶」裡的決策、限制、未來方向都要遵守；提案會違反時，在 questions 裡指出來。
- doneWhen 寫可以驗證的完成條件。
- verifyHow 寫施工完成後，使用者可以怎麼親自驗證：一鍵執行的指令、啟動服務後打開哪裡看，或照著做的操作步驟。用白話，一項一句。
- 不需要寫程式時，sentences、related、files 都留空。
- 提到文檔裡的內容時，用「」照原文引用那幾個字或那一節的標題，使用者可以點過去看文檔那裡。
- 所有文字用繁體中文。

` + AskRules

// Propose runs the planner and writes the ChangeSet. It returns the ChangeSet id.
func Propose(ctx context.Context, c Completer, en *engine.Engine, objects store.Objects, in Input) (string, error) {
	var glossary, memo strings.Builder
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Definition" {
				fmt.Fprintf(&glossary, "- %s：%s\n", n.Attrs["name"], n.Attrs["meaning"])
			}
		}
		for _, m := range memory.Relevant(g, nil) {
			fmt.Fprintf(&memo, "- [%s，%s] %s\n", m.Type, tierText(m.Tier), m.Text)
		}
	})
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
	fmt.Fprintf(&prompt, "## 名詞表\n%s\n", orNone(glossary.String()))
	fmt.Fprintf(&prompt, "## 相關記憶\n%s\n", orNone(memo.String()))
	fmt.Fprintf(&prompt, "## 檔案清單\n%s\n", orNone(Listing(in.Files, MaxListing)))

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
		return "", err
	}

	var p Proposal
	if err := json.Unmarshal([]byte(resp.Text), &p); err != nil {
		return "", fmt.Errorf("plan: the model's answer is not valid JSON: %w", err)
	}
	set, items, warnings := settle(&p, in, codes)

	csID := ids.New()
	status := policy.StatusProposed
	if len(p.Questions)+len(p.Gaps) > 0 {
		status = policy.StatusWaiting
	}
	attrs := map[string]any{
		"name": p.Goal, "goal": p.Goal, "risk": p.Risk, "status": status,
		"items": items, "set": set, "newSentences": p.Sentences,
		"doneWhen": p.DoneWhen, "verifyHow": p.VerifyHow, "warnings": warnings,
		"major": policy.Major([]string{p.Degree}, false), "request": in.RequestID, "scope": in.Scope,
		"model": resp.Model, "provider": resp.Provider,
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
		return "", fmt.Errorf("plan: write ChangeSet: %w", err)
	}
	return csID, nil
}

// settle checks the answer against what is there and works out the set: the
// sentences it names, the files and commits they lead to, and the blocks those
// are in. What it names that is not there is dropped with a warning.
func settle(p *Proposal, in Input, codes map[string]string) (tig.Set, []Item, []string) {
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
	} else {
		set.Files = slices.Clone(seeds.Files)
	}
	var items []Item
	pic := blocks.Derive(in.Relations, in.Files)
	seen := map[string]bool{}
	add := func(bs []blocks.Block) {
		for _, b := range bs {
			if !seen[b.ID] && b.Kind != blocks.KindRest {
				seen[b.ID] = true
				items = append(items, Item{Block: b.ID, Name: b.Name, Degree: p.Degree, Summary: p.Goal})
			}
		}
	}
	for _, c := range set.Commits {
		add(pic.Of(c.Short, ""))
	}
	for _, f := range set.Files {
		add(pic.Of("", f))
	}
	return set, items, warnings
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
		fmt.Fprintf(&b, "%s [%s] %s\n", code, bound, s.Text)
	}
	return b.String(), codes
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
