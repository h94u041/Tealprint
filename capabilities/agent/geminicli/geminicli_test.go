package geminicli_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"tealprint/capabilities/agent/geminicli"
)

func TestMain(m *testing.M) {
	if os.Getenv("TEALPRINT_FAKE_GEMINI_AGENT") != "" {
		prompt, _ := io.ReadAll(os.Stdin)
		json.NewEncoder(os.Stdout).Encode(map[string]any{"response": "收到：" + string(prompt)})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCustomCommands(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".gemini", "commands", "git"), 0o755)
	os.WriteFile(filepath.Join(root, ".gemini", "commands", "git", "summary.toml"), []byte("description = \"摘要最近的提交\"\nprompt = \"\"\"\n摘要 {{args}} 的提交\n\"\"\"\n"), 0o644)
	self, _ := os.Executable()
	a := &geminicli.Agent{Home: t.TempDir(), Find: func() (string, error) { return self, nil }}
	cmds := a.Commands(root)
	if len(cmds) != 1 || cmds[0].Name != "git:summary" || cmds[0].Description != "摘要最近的提交" || cmds[0].Source != "project" {
		t.Fatalf("%+v", cmds)
	}
	t.Setenv("TEALPRINT_FAKE_GEMINI_AGENT", "1")
	r, err := a.Run(context.Background(), root, "", "", "/git:summary 這週")
	if err != nil || r.Text != "收到：摘要 這週 的提交" {
		t.Fatalf("%q %v", r.Text, err)
	}
	if _, err := a.Run(context.Background(), root, "", "", "/nothing"); err == nil {
		t.Fatal("an unknown command should fail")
	}
}
