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

// Every change goes on record by itself, commands included: the builder
// marks nothing and is never kept from finishing for it.
func TestEveryChangeIsRecorded(t *testing.T) {
	root := t.TempDir()
	m := &script{turns: []llm.Response{
		turn(call("1", "write_file", map[string]any{"path": "a.ts", "content": "x", "label": "新增 a"})),
		turn(call("2", "run_command", map[string]any{"command": "echo generated> gen.ts", "purpose": "check"})),
		turn(call("3", "run_command", map[string]any{"command": "echo cfg> settings.json", "purpose": "change"})),
		turn(call("4", "delete_file", map[string]any{"path": "settings.json"})),
		turn(call("5", "finish", map[string]any{"summary": "done"})),
	}}
	var marks []build.Action
	out, err := (&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p"}, func(a build.Action) {
		if a.Kind == "mark" {
			marks = append(marks, a)
		}
	})
	if err != nil || out.Summary != "done" {
		t.Fatalf("outcome = %+v %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(root, "a.ts")); err != nil {
		t.Errorf("the write did not happen: %v", err)
	}
	var got []string
	for _, a := range marks {
		what := a.Mark.Path
		if what == "" {
			what = a.Mark.Command
		}
		got = append(got, a.Mark.Op+":"+what)
	}
	want := "add:a.ts,add:gen.ts,command:echo cfg> settings.json,add:settings.json,delete:settings.json"
	if strings.Join(got, ",") != want {
		t.Errorf("marks = %v", got)
	}
	// The label the builder gives a change is kept; without one it stays empty.
	if marks[0].Mark.Label != "新增 a" || marks[1].Mark.Label != "" {
		t.Errorf("labels = %q, %q", marks[0].Mark.Label, marks[1].Mark.Label)
	}
	if !strings.Contains(marks[1].Mark.Detail, "generated") {
		t.Errorf("a command-made file shows its content: %q", marks[1].Mark.Detail)
	}
}

// The agent declares a parameter; TealPrint gets it.
func TestDeclareParameter(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "physics.ts"), []byte("export const gravity = 9.8;\n"), 0o644)
	var got []string
	declare := func(_ context.Context, d build.ParameterDecl) (string, error) {
		got = append(got, d.Label+":"+d.Kind+":"+d.Value)
		return "p1", nil
	}
	m := &script{turns: []llm.Response{
		turn(call("1", "declare_parameter", map[string]any{"name": "gravity", "label": "重力", "kind": "number",
			"path": "physics.ts", "line": "export const gravity = 9.8;", "value": "9.8", "group": "物理", "unit": "m/s²"})),
		turn(call("2", "declare_parameter", map[string]any{"name": "x", "label": "x", "kind": "number",
			"path": "../outside.ts", "line": "x = 1", "value": "1"})),
		turn(call("3", "finish", map[string]any{"summary": "done"})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Declare: declare}, func(build.Action) {})
	if strings.Join(got, ",") != "重力:number:9.8" {
		t.Errorf("declared = %v", got)
	}
	msgs := m.seen[2].Messages
	if r := msgs[len(msgs)-1].Results[0]; !r.IsError {
		t.Errorf("a parameter outside the project = %+v", r)
	}
}
