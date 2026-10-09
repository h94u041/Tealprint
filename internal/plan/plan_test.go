package plan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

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
		{"id": "area", "type": "Block", "attrs": map[string]any{"name": "戰鬥"}},
		{"id": "dmg", "type": "Block", "attrs": map[string]any{"name": "傷害計算", "status": "constructed"}},
		{"id": "req", "type": "Request", "attrs": map[string]any{"text": "支援暴擊", "status": "planning"}},
		{"id": "fd", "type": "FutureDirection", "attrs": map[string]any{"text": "未來要支援 PvP"}},
	}
	var out []engine.Command
	for _, c := range cmds {
		raw, _ := json.Marshal(c)
		out = append(out, engine.Command{Type: engine.CreateNode, Payload: raw})
	}
	edge, _ := json.Marshal(map[string]any{"type": "contains", "from": "area", "to": "dmg"})
	out = append(out, engine.Command{Type: engine.CreateEdge, Payload: edge})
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
	  "items": [
	    {"block": "B2", "degree": "notable", "summary": "加入暴擊倍率", "targetStatus": "constructed"},
	    {"block": "B99", "degree": "small", "summary": "不存在的積木", "targetStatus": "unchanged"}
	  ],
	  "newBlocks": [{"ref": "N1", "name": "暴擊設定", "description": "暴擊機率與倍率", "parent": "B1", "files": ["src/crit.ts", "nowhere.ts"], "status": "constructed"}],
	  "newDependencies": [{"from": "N1", "to": "B2"}, {"from": "N9", "to": "B2"}],
	  "doneWhen": ["暴擊時傷害乘上倍率"],
	  "questions": [{"text": "暴擊會不會影響 PvP 平衡？", "options": ["先不管", "加上 PvP 上限"]}],
	  "gaps": []
	}`
	c := &scripted{answer: answer}
	csID, err := plan.Propose(context.Background(), c, en, st, plan.Input{RequestID: "req", Text: "支援暴擊", Files: []string{"src/crit.ts", "src/main.ts"}})
	if err != nil {
		t.Fatal(err)
	}

	// The prompt shows the blueprint with codes, the future direction, and unowned files.
	for _, want := range []string{"B1 戰鬥", "B2 傷害計算（已施工）", "未來要支援 PvP", "src/crit.ts"} {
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
	items := a["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["block"] != "dmg" {
		t.Errorf("items = %v (B99 must be dropped, B2 mapped to dmg)", items)
	}
	nb := a["newBlocks"].([]any)[0].(map[string]any)
	if nb["parent"] != "area" || len(nb["files"].([]any)) != 1 {
		t.Errorf("new block = %v", nb)
	}
	if deps := a["newDependencies"].([]any); len(deps) != 1 {
		t.Errorf("deps = %v (N9 must be dropped)", deps)
	}
	if w := a["warnings"].([]any); len(w) != 3 {
		t.Errorf("warnings = %v, want 3", w)
	}
	affects, questions := 0, 0
	for _, e := range d.Outgoing {
		if e.Type == "affects" {
			affects++
		}
	}
	for _, e := range d.Incoming {
		if e.Type == "asks_about" {
			questions++
		}
	}
	if affects != 1 || questions != 1 {
		t.Errorf("affects=%d questions=%d", affects, questions)
	}

	// The LLM call is on the action stream with its raw bodies as objects.
	found := false
	en.Log().Read(context.Background(), 0, func(e events.Event) error {
		if e.Type == "LLMCalled" && e.Stream == events.StreamAction {
			var p map[string]any
			json.Unmarshal(e.Payload, &p)
			if p["requestObject"] != nil && p["responseObject"] != nil && p["model"] == "claude-opus-5-5" {
				found = true
			}
		}
		return nil
	})
	if !found {
		t.Error("LLM call not recorded")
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

// A request locked to a block: the planner is told, and items beyond it are flagged.
func TestLockedScope(t *testing.T) {
	en, st := setup(t)
	raw, _ := json.Marshal(map[string]any{"id": "ui", "type": "Block", "attrs": map[string]any{"name": "介面", "status": "constructed"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	// First call only learns the codes; the second answers with them.
	probe := &scripted{answer: `{"goal":"g","risk":"low","items":[],"newBlocks":[],"newDependencies":[],"doneWhen":[],"questions":[],"gaps":[]}`}
	plan.Propose(context.Background(), probe, en, st, plan.Input{RequestID: "req", Text: "x", Scope: []string{"area"}})
	code := func(name string) string {
		for _, line := range strings.Split(probe.prompt, "\n") {
			if i := strings.Index(line, " "+name); i > 0 && strings.HasPrefix(strings.TrimLeft(line, "- "), "B") {
				f := strings.Fields(strings.TrimLeft(line, "- "))
				return f[0]
			}
		}
		t.Fatalf("no code for %s in:\n%s", name, probe.prompt)
		return ""
	}
	if !strings.Contains(probe.prompt, "## 鎖定範圍") || !strings.Contains(probe.prompt, "「戰鬥」") {
		t.Fatalf("the prompt does not lock the scope:\n%s", probe.prompt)
	}
	answer := `{"goal":"暴擊","risk":"low","items":[
	  {"block":"` + code("傷害計算") + `","degree":"small","summary":"加入暴擊","targetStatus":"constructed"},
	  {"block":"` + code("介面") + `","degree":"small","summary":"顯示暴擊","targetStatus":"constructed"}],
	  "newBlocks":[],"newDependencies":[],"doneWhen":[],"questions":[],"gaps":[]}`
	csID, err := plan.Propose(context.Background(), &scripted{answer: answer}, en, st, plan.Input{RequestID: "req", Text: "x", Scope: []string{"area"}})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail(csID)
	items := d.Node.Attrs["items"].([]any)
	inside, outside := items[0].(map[string]any), items[1].(map[string]any)
	if inside["outside"] == true || outside["outside"] != true {
		t.Fatalf("items = %v", items)
	}
	if w := fmt.Sprint(d.Node.Attrs["warnings"]); !strings.Contains(w, "牽涉其他功能塊「介面」") {
		t.Errorf("warnings = %s", w)
	}
}
