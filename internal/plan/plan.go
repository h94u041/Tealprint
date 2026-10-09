// Package plan turns a Request into a ChangeSet proposal (spec 7, step 1). It
// shows the LLM the current blueprint, memory and definitions, asks for a
// strict JSON proposal, validates every reference, and records the call for
// the distillation data (spec 6). It never writes code.
package plan

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"tealprint/internal/drift"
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
	// Files are the project's source files (repo-relative), for binding new blocks.
	Files []string
	// Images go with the request (screenshots, designs).
	Images []llm.Image
	// Scope locks the request to these blocks (and the features inside them):
	// the AI works on them only; anything it touches elsewhere is flagged.
	Scope []string
}

// Proposal is the LLM's answer, validated.
type Proposal struct {
	Goal            string     `json:"goal"`
	Risk            string     `json:"risk"`
	Items           []Item     `json:"items"`
	NewBlocks       []NewBlock `json:"newBlocks"`
	NewDependencies []Dep      `json:"newDependencies"`
	DoneWhen        []string   `json:"doneWhen"`
	Questions       []Ask      `json:"questions"`
	Gaps            []Ask      `json:"gaps"`
}

// Item is a change to one existing block.
type Item struct {
	Block   string `json:"block"` // B-code from the model, block id after validation
	Name    string `json:"name,omitempty"`
	Degree  string `json:"degree"`
	Summary string `json:"summary"`
	// TargetStatus is no longer asked of the model (statuses are derived);
	// kept so older proposals still read.
	TargetStatus string `json:"targetStatus,omitempty"`
	// Outside is a block beyond the request's locked scope (a simple warning).
	Outside bool `json:"outside,omitempty"`
	// Minor is the planner's judgment that a change outside the locked scope
	// is small enough not to ask about, in one sentence (D9: the agent may
	// judge; the user still sees it). Empty means ask.
	Minor string `json:"minor,omitempty"`
}

// NewBlock is a feature the proposal adds.
type NewBlock struct {
	Ref         string   `json:"ref"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Parent      string   `json:"parent"` // existing block id, "N…" for a new block, or "" for a new area
	Files       []string `json:"files"`
	Status      string   `json:"status"`
}

// Dep is a new depends_on between blocks (ids or N-refs).
type Dep struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Ask is a question or blueprint gap with options.
type Ask struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
}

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
	ask := obj(map[string]any{"text": str, "options": strs})
	return obj(map[string]any{
		"goal": str,
		"risk": enum("low", "medium", "high"),
		"items": arr(obj(map[string]any{
			"block": str, "degree": enum("small", "notable", "major"), "summary": str,
			"minor": str,
		})),
		"newBlocks": arr(obj(map[string]any{
			"ref": str, "name": str, "description": str, "parent": str, "files": strs,
		})),
		"newDependencies": arr(obj(map[string]any{"from": str, "to": str})),
		"doneWhen":        strs,
		"questions":       arr(ask),
		"gaps":            arr(ask),
	})
}()

const system = `你是 TealPrint 的規劃者。TealPrint 是一個 AI 工程 harness：AI 在有結構、可以驗證的工程狀態裡工作。
你的工作：把使用者的需求，對照目前的積木圖，整理成一份 ChangeSet 提案。你不寫程式碼。

規則：
- 積木代表「功能」（系統為使用者做的一件事），不是程式碼裡的套件、檔案或 class 名稱。
- 只能引用清單裡存在的積木代號（B1、B2…）。需要新的功能時放進 newBlocks，代號用 N1、N2…。
- parent：新積木放在哪個功能區底下，填 B 或 N 代號；要建立新的功能區就填空字串。
- files：新積木對應的程式碼，只能用「檔案清單」或積木清單裡出現的路徑，或這些路徑所在的資料夾。
  檔案很多時用資料夾對應（例如 src/combat），不要逐一列檔案；清單裡寫成「資料夾/（N 個檔案）」的是整個資料夾。
  一個檔案只能屬於一個積木：同一個資料夾裡的檔案分屬不同功能時，才列個別檔案。
- 不要宣告積木的狀態：存在與否由 TealPrint 檢查程式碼得出（有對應的檔案就存在，沒有就是虛線）。
- degree：small＝小幅修改、notable＝明顯修改、major＝重構、推翻或高風險。誠實標示，不要低估。
- 需求有不只一種合理的理解時，不要自己選：在 questions 提出問題和選項。
- 積木圖缺少需要的東西、而你不確定該怎麼補時，在 gaps 提出，並列出可能的做法。
- 「相關記憶」裡的決策、限制、未來方向都要遵守；提案會違反時，在 questions 裡指出來。
- doneWhen 寫可以驗證的完成條件。
- 只是建立或整理積木圖、不需要寫程式時，items 留空。
- 所有文字用繁體中文。`

// Propose runs the planner and writes the ChangeSet. It returns the ChangeSet id.
func Propose(ctx context.Context, c Completer, en *engine.Engine, objects store.Objects, in Input) (string, error) {
	var (
		refs                    = map[string]string{} // B-code -> block id
		names                   = map[string]string{} // block id -> name
		listing                 strings.Builder
		glossary, memo, unowned strings.Builder
		locked                  = map[string]bool{} // the scope and everything inside it
		lockedLines             []string
	)
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		describe(g, refs, names, &listing)
		if len(in.Scope) > 0 {
			parents := g.Parents()
			for _, n := range g.Nodes() {
				for cur, i := n.ID, 0; cur != "" && i < 64; i++ {
					for _, s := range in.Scope {
						if cur == s {
							locked[n.ID] = true
						}
					}
					cur = parents[cur]
				}
			}
			for code, id := range refs {
				for _, s := range in.Scope {
					if id == s {
						lockedLines = append(lockedLines, fmt.Sprintf("%s「%s」", code, names[id]))
					}
				}
			}
			sort.Strings(lockedLines)
		}
		for _, n := range g.Nodes() {
			if n.Type == "Definition" {
				fmt.Fprintf(&glossary, "- %s：%s\n", n.Attrs["name"], n.Attrs["meaning"])
			}
		}
		for _, m := range memory.Relevant(g, nil) {
			fmt.Fprintf(&memo, "- [%s，%s] %s\n", m.Type, tierText(m.Tier), m.Text)
		}
		owners := drift.Owners(g, in.Files)
		var free []string
		for _, f := range in.Files {
			if _, ok := owners[f]; !ok {
				free = append(free, f)
			}
		}
		unowned.WriteString(Listing(free, MaxListing))
	})

	var prompt strings.Builder
	fmt.Fprintf(&prompt, "## 需求\n%s\n\n", in.Text)
	if len(lockedLines) > 0 {
		fmt.Fprintf(&prompt, "## 鎖定範圍\n這次只針對 %s（以及它裡面的功能）。items 盡量只列這些積木；真的必須改到其他積木時才列，並在 doneWhen 之外用一句話說明為什麼（使用者會看到提示）。範圍外的修改預設會先問使用者；如果它很小、不值得打擾使用者（例如只改一行共用設定），在那個 item 的 minor 填一句理由，使用者會看到這個理由；其他情況 minor 留空字串。\n\n", strings.Join(lockedLines, "、"))
	}
	if len(in.Answers) > 0 {
		prompt.WriteString("## 已回答的問題\n")
		for _, a := range in.Answers {
			fmt.Fprintf(&prompt, "- 問：%s\n  答：%s\n", a.Question, a.Answer)
		}
		prompt.WriteString("\n")
	}
	fmt.Fprintf(&prompt, "## 積木圖\n%s\n", orNone(listing.String()))
	fmt.Fprintf(&prompt, "## 名詞表\n%s\n", orNone(glossary.String()))
	fmt.Fprintf(&prompt, "## 相關記憶\n%s\n", orNone(memo.String()))
	fmt.Fprintf(&prompt, "## 還沒有積木擁有的檔案\n%s\n", orNone(unowned.String()))

	resp, err := c.Complete(ctx, llm.Request{
		Task:      llm.TaskPlan,
		System:    system,
		Messages:  []llm.Message{{Role: "user", Text: prompt.String(), Images: in.Images}},
		MaxTokens: 32000,
		Effort:    "high", // planning is intelligence-sensitive
		Schema:    Schema,
	})
	record(ctx, en, objects, in.RequestID, resp, err)
	if err != nil {
		return "", err
	}

	var p Proposal
	if err := json.Unmarshal([]byte(resp.Text), &p); err != nil {
		return "", fmt.Errorf("plan: the model's answer is not valid JSON: %w", err)
	}
	warnings := validate(&p, refs, names, in.Files)
	// A locked request: items beyond the scope are kept, with a simple warning.
	for i := range p.Items {
		if len(locked) == 0 || locked[p.Items[i].Block] {
			p.Items[i].Minor = "" // only changes outside a locked scope are judged
		}
	}
	if len(locked) > 0 {
		for i := range p.Items {
			if !locked[p.Items[i].Block] {
				p.Items[i].Outside = true
				warnings = append(warnings, fmt.Sprintf("牽涉其他功能塊「%s」（不在這次鎖定的範圍內）", p.Items[i].Name))
			}
		}
	}

	csID := ids.New()
	degrees := make([]string, 0, len(p.Items))
	scope := make([]string, 0, len(p.Items))
	for _, it := range p.Items {
		degrees = append(degrees, it.Degree)
		scope = append(scope, it.Block)
	}
	var indirect []string
	en.Projection().Read(func(g *graph.Graph, _ int64) { indirect = g.Impact(scope) })

	status := policy.StatusProposed
	if len(p.Questions)+len(p.Gaps) > 0 {
		status = policy.StatusWaiting
	}
	attrs := map[string]any{
		"name": p.Goal, "goal": p.Goal, "risk": p.Risk, "status": status,
		"items": p.Items, "newBlocks": p.NewBlocks, "newDependencies": p.NewDependencies,
		"doneWhen": p.DoneWhen, "warnings": warnings, "indirect": indirect,
		"major": policy.Major(degrees, false), "request": in.RequestID, "scope": in.Scope,
		"model": resp.Model, "provider": resp.Provider,
	}
	cmds := []engine.Command{
		command(engine.CreateNode, 0, map[string]any{"id": csID, "type": "ChangeSet", "attrs": attrs}),
		command(engine.CreateEdge, 0, map[string]any{"type": "proposes", "from": csID, "to": in.RequestID}),
	}
	for _, it := range p.Items {
		cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "affects", "from": csID, "to": it.Block, "attrs": map[string]any{"degree": it.Degree}}))
	}
	for kind, asks := range map[string][]Ask{"decision": p.Questions, "gap": p.Gaps} {
		for _, a := range asks {
			qid := ids.New()
			cmds = append(cmds,
				command(engine.CreateNode, 0, map[string]any{"id": qid, "type": "Question", "attrs": map[string]any{
					"kind": kind, "text": a.Text, "options": a.Options, "status": "open", "changeSet": csID,
				}}),
				command(engine.CreateEdge, 0, map[string]any{"type": "asks_about", "from": qid, "to": csID}),
			)
		}
	}
	if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
		return "", fmt.Errorf("plan: write ChangeSet: %w", err)
	}
	return csID, nil
}

// Describe lists the blueprint with short B-codes (see describe) and returns
// the codes: B-code → block id.
func Describe(g *graph.Graph) (string, map[string]string) {
	refs, names := map[string]string{}, map[string]string{}
	var out strings.Builder
	describe(g, refs, names, &out)
	return out.String(), refs
}

// Record keeps a model call's usage and answer on record (see record).
func Record(ctx context.Context, en *engine.Engine, objects store.Objects, requestID string, resp llm.Response, callErr error) {
	record(ctx, en, objects, requestID, resp, callErr)
}

// describe lists blocks with short B-codes, areas first with their features indented.
func describe(g *graph.Graph, refs, names map[string]string, out *strings.Builder) {
	parents := g.Parents()
	statuses := g.Statuses()
	children := map[string][]*graph.Node{}
	var areas []*graph.Node
	code := map[string][]string{}
	for _, e := range g.Edges() {
		if e.Type == "binds" {
			if a, ok := g.Node(e.To); ok {
				if p, _ := a.Attrs["path"].(string); p != "" {
					code[e.From] = append(code[e.From], p)
				}
			}
		}
	}
	for _, n := range g.Nodes() {
		if n.Type != "Block" {
			continue
		}
		if p, ok := parents[n.ID]; ok {
			children[p] = append(children[p], n)
		} else {
			areas = append(areas, n)
		}
	}
	i := 0
	var write func(n *graph.Node, depth int)
	write = func(n *graph.Node, depth int) {
		i++
		ref := fmt.Sprintf("B%d", i)
		refs[ref] = n.ID
		name, _ := n.Attrs["name"].(string)
		names[n.ID] = name
		desc, _ := n.Attrs["description"].(string)
		fmt.Fprintf(out, "%s%s %s（%s）— %s", strings.Repeat("  ", depth), ref, name, statusText(statuses[n.ID]), desc)
		if paths := code[n.ID]; len(paths) > 0 {
			fmt.Fprintf(out, " | 程式碼：%s", strings.Join(paths, "、"))
		}
		if missing, _ := n.Attrs["missing"].([]any); len(missing) > 0 {
			parts := make([]string, len(missing))
			for k, m := range missing {
				parts[k] = fmt.Sprint(m)
			}
			fmt.Fprintf(out, " | 還缺：%s", strings.Join(parts, "、"))
		}
		out.WriteString("\n")
		for _, c := range children[n.ID] {
			write(c, depth+1)
		}
	}
	for _, a := range areas {
		write(a, 0)
	}
}

// validate maps B-codes to block ids and drops anything that points nowhere.
func validate(p *Proposal, refs, names map[string]string, files []string) []string {
	var warnings []string
	newRefs := map[string]bool{}
	for _, nb := range p.NewBlocks {
		newRefs[nb.Ref] = true
	}
	resolve := func(ref string) (string, bool) {
		if id, ok := refs[ref]; ok {
			return id, true
		}
		return ref, newRefs[ref]
	}

	items := p.Items[:0]
	for _, it := range p.Items {
		id, ok := refs[it.Block]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("提案引用了不存在的積木 %s，已略過", it.Block))
			continue
		}
		it.Block, it.Name = id, names[id]
		items = append(items, it)
	}
	p.Items = items

	known := map[string]bool{}
	for _, f := range files {
		known[f] = true
		for dir := f; strings.Contains(dir, "/"); {
			dir = dir[:strings.LastIndex(dir, "/")]
			known[dir] = true
		}
	}
	for i := range p.NewBlocks {
		nb := &p.NewBlocks[i]
		if nb.Parent != "" {
			if id, ok := resolve(nb.Parent); ok {
				nb.Parent = id
			} else {
				warnings = append(warnings, fmt.Sprintf("新積木「%s」的上層 %s 不存在，改成新的功能區", nb.Name, nb.Parent))
				nb.Parent = ""
			}
		}
		kept := nb.Files[:0]
		for _, f := range nb.Files {
			f = strings.TrimSuffix(strings.TrimPrefix(f, "./"), "/")
			if known[f] {
				kept = append(kept, f)
			} else {
				warnings = append(warnings, fmt.Sprintf("新積木「%s」的路徑 %s 不在專案裡，已略過", nb.Name, f))
			}
		}
		nb.Files = kept
		// Never declared (spec 9): code that exists makes it exist; otherwise it is dashed.
		nb.Status = "planned"
		if len(nb.Files) > 0 {
			nb.Status = "constructed"
		}
	}

	deps := p.NewDependencies[:0]
	for _, d := range p.NewDependencies {
		from, ok1 := resolve(d.From)
		to, ok2 := resolve(d.To)
		if !ok1 || !ok2 {
			warnings = append(warnings, fmt.Sprintf("依賴 %s → %s 指向不存在的積木，已略過", d.From, d.To))
			continue
		}
		deps = append(deps, Dep{From: from, To: to})
	}
	p.NewDependencies = deps
	if warnings == nil {
		warnings = []string{}
	}
	return warnings
}

// record writes the LLM call to the action stream, with the full request and
// response stored as objects for the distillation data (spec 6).
func record(ctx context.Context, en *engine.Engine, objects store.Objects, requestID string, resp llm.Response, callErr error) {
	payload := map[string]any{
		"task": llm.TaskPlan, "provider": resp.Provider, "model": resp.Model,
		"usage": resp.Usage, "request": requestID, "source": "llm",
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
