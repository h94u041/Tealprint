package agent_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/builder/agent"
	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/mcpserver"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// script is a model that answers with prepared turns and keeps what it was sent.
type script struct {
	turns []llm.Response
	seen  []llm.Request
}

func (s *script) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	s.seen = append(s.seen, req)
	if len(s.turns) == 0 {
		return llm.Response{Text: "沒有更多回合"}, nil
	}
	r := s.turns[0]
	s.turns = s.turns[1:]
	return r, nil
}

func call(id, name string, input map[string]any) llm.ToolCall {
	raw, _ := json.Marshal(input)
	return llm.ToolCall{ID: id, Name: name, Input: raw}
}

func turn(calls ...llm.ToolCall) llm.Response { return llm.Response{ToolCalls: calls} }

var blocks = []build.BlockRef{
	{ID: "combat", Name: "戰鬥", Paths: []string{"src/damage.ts"}, InScope: true},
	{ID: "crit", Name: "暴擊設定", Area: "戰鬥", InScope: true},
	{ID: "save", Name: "存檔"},
}

func TestAgentEditsTheProject(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "damage.ts"), []byte("export const crit = 1;\r\nexport const base = 2;\r\n"), 0o644)
	m := &script{turns: []llm.Response{
		turn(call("1", "list_files", map[string]any{"path": ""}), call("2", "read_file", map[string]any{"path": "src/damage.ts"})),
		turn(call("3", "edit_file", map[string]any{"path": "src/damage.ts", "old_text": "export const crit = 1;\nexport const base", "new_text": "export const crit = 2;\nexport const base", "block": "combat"})),
		turn(call("4", "write_file", map[string]any{"path": "src/crit.ts", "content": "export const rate = 0.1;\n", "block": "暴擊設定"}),
			call("5", "read_file", map[string]any{"path": "../outside.txt"})),
		turn(call("6", "run_command", map[string]any{"command": "echo built", "purpose": "check"})),
		turn(call("7", "finish", map[string]any{"summary": "暴擊倍率改成 2"})),
	}}
	var actions []build.Action
	out, err := (&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "把暴擊倍率改成 2", Blocks: blocks}, func(a build.Action) { actions = append(actions, a) })
	if err != nil {
		t.Fatal(err)
	}
	if out.Summary != "暴擊倍率改成 2" || out.Failed {
		t.Fatalf("outcome = %+v", out)
	}
	data, _ := os.ReadFile(filepath.Join(root, "src", "damage.ts"))
	if string(data) != "export const crit = 2;\r\nexport const base = 2;\r\n" {
		t.Errorf("edit lost the line endings: %q", data)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "crit.ts")); err != nil {
		t.Error("write_file did not create the file")
	}

	// The model saw the listing, the numbered file, the escape refused, the command output.
	results := func(i int) []llm.ToolResult { return m.seen[i].Messages[len(m.seen[i].Messages)-1].Results }
	if r := results(1); !strings.Contains(r[0].Content, "src/damage.ts") || !strings.Contains(r[1].Content, "     1\texport const crit = 1;") {
		t.Errorf("list/read results = %+v", r)
	}
	if r := results(3); !r[1].IsError || !strings.Contains(r[1].Content, "不在專案資料夾裡") {
		t.Errorf("reading outside the project = %+v", r[1])
	}
	if r := results(4); !strings.Contains(r[0].Content, "built") || !strings.Contains(r[0].Content, "結束碼 0") {
		t.Errorf("command result = %+v", r[0])
	}
	// Every change is marked with its block, with the actual diff or content.
	var marks []string
	for _, a := range actions {
		if a.Kind == "mark" {
			marks = append(marks, strings.Join(a.Blocks, "+")+":"+a.Mark.Op+":"+a.Mark.Path)
			if a.Mark.Op == "modify" && (!strings.Contains(a.Mark.Detail, "-export const crit = 1;") || !strings.Contains(a.Mark.Detail, "+export const crit = 2;")) {
				t.Errorf("diff = %s", a.Mark.Detail)
			}
		}
	}
	if strings.Join(marks, ",") != "combat:modify:src/damage.ts,crit:add:src/crit.ts" {
		t.Errorf("marks = %v", marks)
	}
	if !strings.Contains(m.seen[0].Messages[0].Text, "combat 【這次的範圍】戰鬥") {
		t.Errorf("the prompt does not list the blocks:\n%s", m.seen[0].Messages[0].Text)
	}
	if m.seen[0].Task != llm.TaskBuild || len(m.seen[0].Tools) < 9 {
		t.Errorf("request = task %q, %d tools", m.seen[0].Task, len(m.seen[0].Tools))
	}
	var recorded []string
	for _, a := range actions {
		if a.Kind == "tool" {
			recorded = append(recorded, a.Tool+":"+a.Summary)
		}
	}
	if strings.Join(recorded, ",") != "list_files:（專案根目錄）,read_file:src/damage.ts,edit_file:src/damage.ts,write_file:src/crit.ts,read_file:../outside.txt,run_command:echo built,finish:暴擊倍率改成 2" {
		t.Errorf("recorded actions = %v", recorded)
	}
}

func TestEditMustBeUnique(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.go"), []byte("x := 1\nx := 1\n"), 0o644)
	m := &script{turns: []llm.Response{
		turn(call("1", "edit_file", map[string]any{"path": "a.go", "old_text": "x := 1", "new_text": "x := 2", "block": "combat"})),
		turn(call("2", "edit_file", map[string]any{"path": ".git/config", "old_text": "a", "new_text": "b", "block": "combat"})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks}, func(build.Action) {})
	last := func(i int) llm.ToolResult { msgs := m.seen[i].Messages; return msgs[len(msgs)-1].Results[0] }
	if r := last(1); !r.IsError || !strings.Contains(r.Content, "出現 2 次") {
		t.Errorf("ambiguous edit = %+v", r)
	}
	if r := last(2); !r.IsError || !strings.Contains(r.Content, ".git") {
		t.Errorf("editing .git = %+v", r)
	}
}

func TestTurnLimitFails(t *testing.T) {
	root := t.TempDir()
	m := &script{}
	for i := 0; i < 5; i++ {
		m.turns = append(m.turns, turn(call("x", "list_files", map[string]any{})))
	}
	out, _ := (&agent.Builder{LLM: m, MaxTurns: 3}).Build(context.Background(), build.Job{Root: root, Prompt: "p"}, func(build.Action) {})
	if !out.Failed {
		t.Fatalf("outcome = %+v", out)
	}
}

type oneProject struct{ rt api.Runtime }

func (o oneProject) List() []api.ProjectInfo { return []api.ProjectInfo{{ID: "p"}} }
func (o oneProject) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, nil
}
func (o oneProject) Runtime(context.Context, string) (api.Runtime, error) { return o.rt, nil }

// The agent reaches the harness tools over MCP with its own identity.
func TestAgentUsesHarnessTools(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{"goal": "g", "status": "building", "items": []any{}}})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	mcpserver.Mount(s, mcpserver.Deps{
		Project: func(context.Context, string) (build.Project, error) {
			return build.Project{ID: "p", Engine: en, Objects: st}, nil
		},
		Active: func(string) (string, bool) { return "cs", true },
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	b := &agent.Builder{LLM: &script{turns: []llm.Response{
		turn(call("1", "raise_blueprint_gap", map[string]any{"text": "沒有存檔功能的積木", "options": []string{"新增積木", "先跳過"}})),
		turn(call("2", "finish", map[string]any{"summary": "提出了一個缺口"})),
	}}}
	token := s.IssueToken(b.Actor(), "p")
	if _, err := b.Build(ctx, build.Job{Root: t.TempDir(), Prompt: "p", MCPURL: srv.URL + "/v1/projects/p/mcp", MCPToken: token}, func(build.Action) {}); err != nil {
		t.Fatal(err)
	}
	var gap *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Question" {
				c := *n
				gap = &c
			}
		}
	})
	if gap == nil || gap.Actor != events.ActorAgent || !gap.Provisional || gap.Attrs["changeSet"] != "cs" {
		t.Fatalf("gap = %+v", gap)
	}
}
