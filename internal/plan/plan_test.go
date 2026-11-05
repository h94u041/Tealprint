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
	csID, err := plan.Propose(context.Background(), c, en, st, plan.Input{RequestID: "req", Text: "支援暴擊", Files: []string{"src/crit.ts", "src/main.ts"}})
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
	csID, err := plan.Propose(context.Background(), c, en, st, plan.Input{RequestID: "req", Text: "支援暴擊"})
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
	if _, err := plan.Propose(context.Background(), &scripted{answer: "not json"}, en, st, plan.Input{RequestID: "req", Text: "x"}); err == nil {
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
	id, err := plan.Propose(context.Background(), s, en, st, plan.Input{RequestID: "req", Text: "支援暴擊",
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
