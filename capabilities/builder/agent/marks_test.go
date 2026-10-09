package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/builder/agent"
	"tealprint/internal/build"
	"tealprint/internal/llm"
)

// The iron rule: no change without a block, commands included, and no finish
// while something is unmarked.
func TestEveryChangeIsMarked(t *testing.T) {
	root := t.TempDir()
	m := &script{turns: []llm.Response{
		turn(call("1", "write_file", map[string]any{"path": "a.ts", "content": "x"})),
		turn(call("2", "run_command", map[string]any{"command": "npm install left-pad", "purpose": "check"})),
		turn(call("3", "run_command", map[string]any{"command": "echo generated> gen.ts", "purpose": "check"})),
		turn(call("4", "finish", map[string]any{"summary": "done"})),
		turn(call("5", "mark", map[string]any{"paths": []string{"gen.ts"}, "block": "save"})),
		turn(call("6", "run_command", map[string]any{"command": "echo cfg> settings.json", "purpose": "change", "block": "save"})),
		turn(call("7", "delete_file", map[string]any{"path": "settings.json", "block": "save"})),
		turn(call("8", "finish", map[string]any{"summary": "done"})),
	}}
	var marks []build.Action
	out, err := (&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks}, func(a build.Action) {
		if a.Kind == "mark" {
			marks = append(marks, a)
		}
	})
	if err != nil || out.Summary != "done" {
		t.Fatalf("outcome = %+v %v", out, err)
	}
	result := func(i int) llm.ToolResult { msgs := m.seen[i].Messages; return msgs[len(msgs)-1].Results[0] }
	if r := result(1); !r.IsError || !strings.Contains(r.Content, "必須用 block 標記") {
		t.Errorf("write without a block = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "a.ts")); err == nil {
		t.Error("an unmarked write happened")
	}
	if r := result(2); !r.IsError || !strings.Contains(r.Content, "安裝") {
		t.Errorf("install without a block = %+v", r)
	}
	if r := result(3); r.IsError || !strings.Contains(r.Content, "gen.ts（新增）") || !strings.Contains(r.Content, "請用 mark 標記") {
		t.Errorf("a check command that changed a file = %+v", r)
	}
	if r := result(4); !r.IsError || !strings.Contains(r.Content, "gen.ts") {
		t.Errorf("finish with unmarked changes = %+v", r)
	}
	var got []string
	for _, a := range marks {
		what := a.Mark.Path
		if what == "" {
			what = a.Mark.Command
		}
		got = append(got, strings.Join(a.Blocks, "+")+":"+a.Mark.Op+":"+what)
	}
	want := "save:add:gen.ts,save:command:echo cfg> settings.json,save:add:settings.json,save:delete:settings.json"
	if strings.Join(got, ",") != want {
		t.Errorf("marks = %v", got)
	}
	if !strings.Contains(marks[0].Mark.Detail, "generated") {
		t.Errorf("a command-made file shows its content: %q", marks[0].Mark.Detail)
	}
}

// One change can belong to several blocks, at once or marked again later.
func TestMarkingAgain(t *testing.T) {
	root := t.TempDir()
	m := &script{turns: []llm.Response{
		turn(call("1", "write_file", map[string]any{"path": "config.json", "content": "{}", "blocks": []string{"combat", "save"}, "label": "共用設定檔"})),
		turn(call("2", "write_file", map[string]any{"path": "shared.ts", "content": "x", "blocks": []string{"combat"}})),
		turn(call("3", "mark", map[string]any{"paths": []string{"shared.ts"}, "blocks": []string{"save"}, "note": "存檔也用到"})),
		turn(call("4", "mark", map[string]any{"paths": []string{"untouched.ts"}, "blocks": []string{"save"}})),
		turn(call("5", "finish", map[string]any{"summary": "done"})),
	}}
	var got, labels []string
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks}, func(a build.Action) {
		if a.Kind == "mark" {
			labels = append(labels, a.Mark.Label)
			got = append(got, strings.Join(a.Blocks, "+")+":"+a.Mark.Op+":"+a.Mark.Path)
		}
	})
	if strings.Join(got, ",") != "combat+save:add:config.json,combat:add:shared.ts,save:add:shared.ts" {
		t.Errorf("marks = %v", got)
	}
	// The label the builder gives a change is kept; without one it stays empty (made later).
	if labels[0] != "共用設定檔" || labels[1] != "" {
		t.Errorf("labels = %q", labels)
	}
	msgs := m.seen[4].Messages
	if r := msgs[len(msgs)-1].Results[0]; !r.IsError || !strings.Contains(r.Content, "不是這次施工改過的檔案") {
		t.Errorf("marking a file the construction did not touch = %+v", r)
	}
}

// The agent declares a parameter; TealPrint gets it with the block it belongs to.
func TestDeclareParameter(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "physics.ts"), []byte("export const gravity = 9.8;\n"), 0o644)
	var got []string
	declare := func(_ context.Context, block string, d build.ParameterDecl) (string, error) {
		got = append(got, block+":"+d.Label+":"+d.Kind+":"+d.Value)
		return "p1", nil
	}
	m := &script{turns: []llm.Response{
		turn(call("1", "declare_parameter", map[string]any{"block": "save", "name": "gravity", "label": "重力", "kind": "number",
			"path": "physics.ts", "line": "export const gravity = 9.8;", "value": "9.8", "group": "物理", "unit": "m/s²"})),
		turn(call("2", "declare_parameter", map[string]any{"block": "save", "name": "x", "label": "x", "kind": "number",
			"path": "../outside.ts", "line": "x = 1", "value": "1"})),
		turn(call("3", "finish", map[string]any{"summary": "done"})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks, Declare: declare}, func(build.Action) {})
	if strings.Join(got, ",") != "save:重力:number:9.8" {
		t.Errorf("declared = %v", got)
	}
	msgs := m.seen[2].Messages
	if r := msgs[len(msgs)-1].Results[0]; !r.IsError {
		t.Errorf("a parameter outside the project = %+v", r)
	}
}
