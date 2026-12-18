package plan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/h94u041/tig"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// scripted answers with a fixed proposal and remembers the prompt.
type scripted struct {
	answer string
	prompt string
	req    llm.Request
}

func (s *scripted) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	s.req = req
	s.prompt = req.Messages[0].Text
	return llm.Response{Text: s.answer, Model: "claude-opus-5-5", Provider: "claude", RawRequest: []byte(`{"req":1}`), RawResponse: []byte(`{"resp":1}`)}, nil
}

func setup(t *testing.T) (*engine.Engine, *memory.Store) {
	t.Helper()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	cmds := []map[string]any{
		{"id": "req", "type": "Request", "attrs": map[string]any{"text": "支援暴擊", "status": "planning"}},
		{"id": "fd", "type": "FutureDirection", "attrs": map[string]any{"text": "未來要支援 PvP"}},
	}
	var out []engine.Command
	for _, c := range cmds {
		raw, _ := json.Marshal(c)
		out = append(out, engine.Command{Type: engine.CreateNode, Payload: raw})
	}
	if _, err := en.Execute(context.Background(), events.ActorUser, out); err != nil {
		t.Fatal(err)
	}
	return en, st
}

func TestProposalIsValidatedAndWritten(t *testing.T) {
	en, st := setup(t)
	answer := `{
	  "goal": "傷害計算支援暴擊",
	  "risk": "medium",
	  "degree": "notable",
	  "sentences": [
	    {"text": "攻擊有機率暴擊，傷害乘上倍率。", "under": "戰鬥"},
	    {"text": "兩行\n的文句", "under": "戰鬥"}
	  ],
	  "related": ["S99"],
	  "files": ["src/crit.ts", "nowhere.ts"],
	  "doneWhen": ["暴擊時傷害乘上倍率"],
	  "verifyHow": [],
	  "questions": [{"text": "暴擊會不會影響 PvP 平衡？", "options": ["先不管", "加上 PvP 上限"]}],
	  "gaps": []
	}`
	c := &scripted{answer: answer}
	csID, _, err := plan.Propose(context.Background(), c, en, st, plan.Input{RequestID: "req", Text: "支援暴擊", Files: []string{"src/crit.ts", "src/main.ts"}})
	if err != nil {
		t.Fatal(err)
	}

	// The prompt shows the future direction and the files.
	for _, want := range []string{"未來要支援 PvP", "src/crit.ts"} {
		if !strings.Contains(c.prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, c.prompt)
		}
	}
	if c.req.Schema == nil || c.req.Effort != "high" || c.req.Task != llm.TaskPlan {
		t.Errorf("request = %+v", c.req)
	}

	d, ok := en.Projection().Detail(csID)
	if !ok {
		t.Fatal("ChangeSet not written")
	}
	a := d.Node.Attrs
	if a["status"] != policy.StatusWaiting {
		t.Errorf("status = %v, want waiting for the open question", a["status"])
	}
	if !d.Node.Provisional {
		t.Error("an AI proposal must be provisional")
	}
	// What is not there is dropped with a warning: the set is what exists.
	set := a["set"].(map[string]any)
	if fmt.Sprint(set["files"]) != "[src/crit.ts]" {
		t.Errorf("set = %v", set)
	}
	if news := a["newSentences"].([]any); len(news) != 1 || news[0].(map[string]any)["under"] != "戰鬥" {
		t.Errorf("new sentences = %v", news)
	}
	if w := a["warnings"].([]any); len(w) != 3 {
		t.Errorf("warnings = %v, want 3", w)
	}
	questions := 0
	for _, e := range d.Incoming {
		if e.Type == "asks_about" {
			questions++
		}
	}
	if questions != 1 {
		t.Errorf("questions=%d", questions)
	}
}

func TestQuestionsCarryTheirChoices(t *testing.T) {
	en, st := setup(t)
	c := &scripted{answer: `{"goal": "g", "risk": "low", "degree": "small", "sentences": [], "related": [], "files": [], "doneWhen": [], "verifyHow": [], "gaps": [],
	  "questions": [{"text": "暴擊會不會影響 PvP 平衡？", "header": "PvP", "multiSelect": false, "choices": [
	    {"label": "先不管", "description": "這次只做單機", "detail": "PvP 之後再調整，可能要重算平衡。"},
	    {"label": "加上 PvP 上限", "description": "PvP 時暴擊倍率有上限", "detail": "多一個設定值；單機不受影響。"}]}]}`}
	csID, _, err := plan.Propose(context.Background(), c, en, st, plan.Input{RequestID: "req", Text: "支援暴擊"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.req.System, "multiSelect") {
		t.Error("the planner is told how to write a question")
	}
	var q *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type == "asks_about" && e.To == csID {
				n, _ := g.Node(e.From)
				q = n
			}
		}
	})
	if q == nil {
		t.Fatal("no question")
	}
	if fmt.Sprint(q.Attrs["options"]) != "[先不管 加上 PvP 上限]" || q.Attrs["header"] != "PvP" || q.Attrs["multiSelect"] != nil {
		t.Errorf("question = %v", q.Attrs)
	}
	choices, _ := q.Attrs["choices"].([]any)
	if len(choices) != 2 || choices[1].(map[string]any)["detail"] != "多一個設定值；單機不受影響。" {
		t.Errorf("choices = %v", q.Attrs["choices"])
	}
}

func TestBadJSONFailsWithoutWriting(t *testing.T) {
	en, st := setup(t)
	before := en.Projection().Seq()
	if _, _, err := plan.Propose(context.Background(), &scripted{answer: "not json"}, en, st, plan.Input{RequestID: "req", Text: "x"}); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	count := 0
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "ChangeSet" {
				count++
			}
		}
	})
	if count != 0 || en.Projection().Seq() != before+1 { // only the LLMCalled record
		t.Fatalf("changesets=%d seq %d→%d", count, before, en.Projection().Seq())
	}
}

func TestListingFoldsLargeProjects(t *testing.T) {
	small := []string{"main.go", "src/a.ts"}
	if got := plan.Listing(small, 300); got != "- main.go\n- src/a.ts\n" {
		t.Fatalf("small project: %q", got)
	}

	var files []string
	for _, area := range []string{"combat", "ui", "net", "save"} {
		for i := 0; i < 400; i++ {
			files = append(files, "src/"+area+"/f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+".ts")
		}
	}
	files = append(files, "README.md", "src/main.ts")
	got := plan.Listing(files, 50)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines)-1 > 50 {
		t.Fatalf("%d lines, limit 50:\n%s", len(lines)-1, got)
	}
	if !strings.Contains(got, "- src/combat/") || !strings.Contains(got, "- README.md\n") || !strings.Contains(got, "- src/main.ts\n") {
		t.Fatalf("the biggest folders should be opened, root files kept:\n%s", got)
	}
	total := 0
	for _, l := range lines[1:] {
		var n int
		if i := strings.Index(l, "/（"); i >= 0 {
			fmt.Sscanf(l[i+len("/（"):], "%d", &n)
		} else {
			n = 1
		}
		total += n
	}
	if total != len(files) {
		t.Fatalf("listing covers %d of %d files", total, len(files))
	}
}

// What you pointed at and what the retrieval found reach the planner.
func TestSeedsAndRelatedReachThePlanner(t *testing.T) {
	en, st := setup(t)
	s := &scripted{answer: `{"goal":"暴擊","risk":"low","degree":"small","sentences":[],"related":[],"files":[],"doneWhen":[],"verifyHow":[],"questions":[],"gaps":[]}`}
	id, _, err := plan.Propose(context.Background(), s, en, st, plan.Input{RequestID: "req", Text: "支援暴擊",
		Related: "- [程式碼] src/combat/damage.go：func Crit\n",
		Seeds:   tig.SetInput{Files: []string{"src/combat/damage.go"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.prompt, "## 和需求相關的內容（全文檢索找到的，供參考）\n- [程式碼] src/combat/damage.go") {
		t.Errorf("related content missing:\n%s", s.prompt)
	}
	if !strings.Contains(s.prompt, "- 檔案：src/combat/damage.go") {
		t.Errorf("seeds missing:\n%s", s.prompt)
	}
	d, _ := en.Projection().Detail(id)
	if set := d.Node.Attrs["set"].(map[string]any); fmt.Sprint(set["files"]) != "[src/combat/damage.go]" {
		t.Errorf("a seed joins the set: %v", set)
	}
}

// What a proposal stands on: said by the model when it says something that is there,
// otherwise on top of what changes the same files.
// The checks a review will run are fixed when it is planned.
func TestChecksAreFixedAtPlanning(t *testing.T) {
	ctx := context.Background()
	en, st := setup(t)
	raw, _ := json.Marshal(map[string]any{"id": "checkreq", "type": "Request", "attrs": map[string]any{"text": "加暴擊"}})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	out := `{"goal":"加暴擊","risk":"low","degree":"small","sentences":[],"related":[],"files":[],"doneWhen":["會暴擊"],"verifyHow":[],"checks":["go test ./...","  ","go test ./..."],"questions":[],"gaps":[],"base":{"kind":"accepted","on":""}}`
	csID, _, err := plan.Propose(ctx, &scripted{answer: out}, en, st, plan.Input{RequestID: "checkreq", Text: "加暴擊"})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail(csID)
	got, _ := json.Marshal(d.Node.Attrs["checks"])
	if string(got) != `["go test ./..."]` {
		t.Fatalf("checks: %s", got)
	}
}

// The codes in the lists are for the planner: what the user reads has the words. The
// real model wrote "（S6 保留為最終目標）" into a goal.
func TestCodesDoNotReachTheUser(t *testing.T) {
	ctx := context.Background()
	en, st := setup(t)
	raw, _ := json.Marshal(map[string]any{"id": "codereq", "type": "Request", "attrs": map[string]any{"text": "刪帳號，檔案傳到 S3"}})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	rel := &tig.Relations{Sentences: []tig.Sentence{
		{Path: "README.md", Line: 1, Text: "會員可以登入。", Hash: "a"},
		{Path: "README.md", Line: 2, Text: "會員可以刪除帳號。", Hash: "b"},
		{Path: "README.md", Line: 3, Text: "會員可以換密碼。", Hash: "c"},
	}}
	out := `{"goal":"先做一部分（S2 保留為最終目標），S3 也要","risk":"low","degree":"small","sentences":[{"text":"S2 之前先確認。","under":"帳號"}],"related":["S2"],"files":[],
		"doneWhen":["S1 不受影響","S99 沒有這個代號"],"verifyHow":[],"checks":[],
		"questions":[{"text":"S2 要怎麼處理？","options":["留著 S2","不留"]}],"gaps":[],"base":{"kind":"accepted","on":""}}`
	csID, _, err := plan.Propose(ctx, &scripted{answer: out}, en, st, plan.Input{RequestID: "codereq", Text: "刪帳號，檔案傳到 S3", Relations: rel})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail(csID)
	got, _ := json.Marshal(d.Node.Attrs)
	text := string(got)
	for _, want := range []string{
		"先做一部分（「會員可以刪除帳號。」 保留為最終目標），S3 也要", // S3 is the user's own word
		"「會員可以刪除帳號。」 之前先確認。",
		"「會員可以登入。」 不受影響",
		"S99 沒有這個代號",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("no %q in %s", want, text)
		}
	}
	var q string
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Question" {
				q = fmt.Sprint(n.Attrs["text"], n.Attrs["options"])
			}
		}
	})
	if strings.Contains(q, "S2") || !strings.Contains(q, "「會員可以刪除帳號。」 要怎麼處理") {
		t.Fatal(q)
	}
}

func TestBase(t *testing.T) {
	ctx := context.Background()
	command := func(typ string, rev int, payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: typ, ExpectedRevision: rev, Payload: raw}
	}
	answer := func(base string, files string) string {
		return `{"goal":"乙","risk":"low","degree":"small","sentences":[],"related":[],"files":[` + files + `],"doneWhen":[],"verifyHow":[],"questions":[],"gaps":[]` + base + `}`
	}
	cases := []struct {
		name, base, files string
		kind, on          string
		warn              bool
	}{
		{"nothing said, nothing shared", "", "", plan.BaseAccepted, "", false},
		{"nothing said, same file", "", `"src/a.go"`, plan.BaseCandidate, "older", false},
		{"on top", `,"base":{"kind":"candidate","on":"C1"}`, "", plan.BaseCandidate, "older", false},
		{"instead", `,"base":{"kind":"alternative","on":"C1"}`, `"src/a.go"`, plan.BaseAlternative, "older", false},
		{"independent, same file", `,"base":{"kind":"accepted","on":""}`, `"src/a.go"`, plan.BaseAccepted, "", true},
		{"not there", `,"base":{"kind":"candidate","on":"C9"}`, "", plan.BaseAccepted, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			en, st := setup(t)
			if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{
				command(engine.CreateNode, 0, map[string]any{"id": "older", "type": "ChangeSet", "attrs": map[string]any{
					"goal": "甲", "status": policy.StatusBuilt, "candidate": true, "set": map[string]any{"files": []string{"src/a.go"}},
				}}),
				command(engine.CreateNode, 0, map[string]any{"id": "gone", "type": "ChangeSet", "attrs": map[string]any{
					"goal": "已經進專案", "status": policy.StatusBuilt, "candidate": true, "merged": true, "set": map[string]any{"files": []string{"src/a.go"}},
				}}),
			}); err != nil {
				t.Fatal(err)
			}
			s := &scripted{answer: answer(c.base, c.files)}
			id, _, err := plan.Propose(ctx, s, en, st, plan.Input{RequestID: "req", Text: "乙", Files: []string{"src/a.go"}})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(s.prompt, "C1 [等使用者接受] 甲（src/a.go）") || strings.Contains(s.prompt, "已經進專案") {
				t.Fatalf("the pool:\n%s", s.prompt)
			}
			d, _ := en.Projection().Detail(id)
			b := plan.BaseOf(&d.Node)
			warnings, _ := d.Node.Attrs["warnings"].([]any)
			warned := len(warnings) > 0
			if b.Kind != c.kind || b.On != c.on || warned != c.warn {
				t.Fatalf("%+v warnings %v", b, d.Node.Attrs["warnings"])
			}
		})
	}
}
