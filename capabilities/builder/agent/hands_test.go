package agent_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/builder/agent"
	"tealprint/internal/build"
	"tealprint/internal/llm"
)

// Every command goes through TealPrint first; a refused one never runs.
func TestCommandsNeedPermission(t *testing.T) {
	root := t.TempDir()
	var asked []string
	permit := func(_ context.Context, command string) build.Permission {
		asked = append(asked, command)
		if strings.Contains(command, "made.txt") {
			return build.Permission{Reason: "使用者不允許這個指令"}
		}
		return build.Permission{OK: true}
	}
	m := &script{turns: []llm.Response{
		turn(call("1", "run_command", map[string]any{"command": "echo x> made.txt", "purpose": "change", "blocks": []string{"save"}})),
		turn(call("2", "run_command", map[string]any{"command": "echo hello", "purpose": "check"})),
		turn(call("3", "finish", map[string]any{"summary": "done"})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks, Permit: permit, Env: os.Environ()}, func(build.Action) {})
	if strings.Join(asked, ",") != "echo x> made.txt,echo hello" {
		t.Fatalf("asked = %v", asked)
	}
	if _, err := os.Stat(filepath.Join(root, "made.txt")); err == nil {
		t.Fatal("a refused command ran")
	}
	msgs := m.seen[1].Messages
	if r := msgs[len(msgs)-1].Results[0]; !r.IsError || !strings.Contains(r.Content, "使用者不允許") {
		t.Errorf("refusal shown to the model = %+v", r)
	}
}

// Without TealPrint to ask, the standard rules apply and "ask" means no.
func TestRulesWithoutTealPrint(t *testing.T) {
	root := t.TempDir()
	m := &script{turns: []llm.Response{
		turn(call("1", "run_command", map[string]any{"command": "git commit -am x", "purpose": "change", "blocks": []string{"save"}})),
		turn(call("2", "run_command", map[string]any{"command": "curl https://example.com", "purpose": "check"})),
		turn(call("3", "finish", map[string]any{"summary": "done"})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks}, func(build.Action) {})
	for i, want := range []string{"Git", "網路"} {
		msgs := m.seen[i+1].Messages
		if r := msgs[len(msgs)-1].Results[0]; !r.IsError || !strings.Contains(r.Content, want) {
			t.Errorf("command %d = %+v", i+1, r)
		}
	}
}

// A link inside the project cannot lead the file tools out of it.
func TestLinksCannotEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("s"), 0o644)
	door := filepath.Join(root, "door")
	if err := os.Symlink(outside, door); err != nil {
		// Windows: a directory junction needs no privilege and is the usual way out.
		if out, err := exec.Command("cmd", "/C", "mklink", "/J", door, outside).CombinedOutput(); err != nil {
			t.Skipf("cannot create links here: %v %s", err, out)
		}
	}
	m := &script{turns: []llm.Response{
		turn(call("1", "read_file", map[string]any{"path": "door/secret.txt"})),
		turn(call("2", "write_file", map[string]any{"path": "door/new.txt", "content": "x", "blocks": []string{"save"}})),
	}}
	(&agent.Builder{LLM: m}).Build(context.Background(), build.Job{Root: root, Prompt: "p", Blocks: blocks}, func(build.Action) {})
	for i := 1; i <= 2; i++ {
		msgs := m.seen[i].Messages
		if r := msgs[len(msgs)-1].Results[0]; !r.IsError || !strings.Contains(r.Content, "專案資料夾以外") {
			t.Errorf("tool %d through a link = %+v", i, r)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Fatal("a file was written outside the project through a link")
	}
}
