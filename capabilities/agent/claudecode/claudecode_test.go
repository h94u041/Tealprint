package claudecode_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"tealprint/capabilities/agent/claudecode"
)

func TestMain(m *testing.M) {
	if os.Getenv("TEALPRINT_FAKE_CLAUDE_RC") != "" {
		fakeRemoteControl()
		os.Exit(0)
	}
	if os.Getenv("TEALPRINT_FAKE_CLAUDE_AGENT") != "" {
		line, _ := io.ReadAll(os.Stdin)
		seen, _ := json.Marshal(map[string]any{"args": os.Args[1:], "line": string(line)})
		os.WriteFile(os.Getenv("FAKE_SEEN"), seen, 0o644)
		session := "s-new"
		if i := slices.Index(os.Args, "--resume"); i > 0 {
			session = os.Args[i+1]
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"type": "result", "result": "壓縮好了", "session_id": session,
			"usage": map[string]any{"input_tokens": 12, "output_tokens": 3}, "modelUsage": map[string]any{"claude-opus-5-5": map[string]any{}}})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCommandsAndRun(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(root, ".claude", "commands", "ops"), 0o755)
	os.WriteFile(filepath.Join(root, ".claude", "commands", "ops", "deploy.md"), []byte("---\ndescription: 部署到測試機\nargument-hint: [環境]\n---\n部署 $ARGUMENTS\n"), 0o644)
	os.MkdirAll(filepath.Join(home, ".claude", "skills", "tidy"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "skills", "tidy", "SKILL.md"), []byte("---\nname: tidy\ndescription: 整理程式碼\n---\n"), 0o644)
	os.MkdirAll(filepath.Join(home, ".claude", "commands"), 0o755)
	os.WriteFile(filepath.Join(home, ".claude", "commands", "notes.md"), []byte("寫下今天的筆記\n"), 0o644)

	self, _ := os.Executable()
	a := &claudecode.Agent{Home: home, Find: func() (string, error) { return self, nil }}
	byName := map[string]string{}
	for _, c := range a.Commands(root) {
		byName[c.Name] = c.Source + "|" + c.Description + "|" + c.Args
	}
	for name, want := range map[string]string{"compact": "builtin|壓縮專案的對話：保留重點，騰出空間|[要保留的重點]", "ops:deploy": "project|部署到測試機|[環境]", "tidy": "skill|整理程式碼|", "notes": "user|寫下今天的筆記|"} {
		if byName[name] != want {
			t.Errorf("%s: %q, want %q", name, byName[name], want)
		}
	}

	seen := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("TEALPRINT_FAKE_CLAUDE_AGENT", "1")
	t.Setenv("FAKE_SEEN", seen)
	read := func() (args []string, line string) {
		var s struct {
			Args []string
			Line string
		}
		raw, _ := os.ReadFile(seen)
		json.Unmarshal(raw, &s)
		return s.Args, s.Line
	}
	r, err := a.Run(context.Background(), root, "s-1", "TealPrint · demo · 專案", "/compact 只留決定")
	args, line := read()
	if err != nil || r.Text != "壓縮好了" || r.Session != "s-1" || r.Usage.InputTokens != 12 || r.Model != "claude-opus-5-5" {
		t.Fatalf("%+v %v", r, err)
	}
	if line != "/compact 只留決定" || !slices.Contains(args, "--resume") || slices.Contains(args, "--session-id") {
		t.Fatalf("the project's conversation should be resumed with the line: %v %q", args, line)
	}
	r, _ = a.Run(context.Background(), root, "", "TealPrint · demo · 專案", "/context")
	args, _ = read()
	if i := slices.Index(args, "--name"); i < 0 || args[i+1] != "TealPrint · demo · 專案" || !slices.Contains(args, "--session-id") || r.Session == "" {
		t.Fatalf("no conversation yet: a new one, named: %v %+v", args, r)
	}

}
