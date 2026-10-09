package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/llm"
)

// Claude Code is held to TealPrint's rules (spec 5.6, 7): every tool call is
// judged through the hook, files stay in the project, changes are marked
// before it may finish, and what the user says reaches it.
func TestClaudeCodeIsHeldToTheRules(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "damage.go"), []byte("package x\n\nconst crit = 2\n"), 0o644)
	var permitted []string
	var actions []build.Action
	unmarked := []string{"damage.go"}
	inbox := []llm.Message{{Role: "user", Text: "倍率改成 3"}}
	job := build.Job{
		Root:   root,
		Blocks: []build.BlockRef{{ID: "combat", Name: "戰鬥", InScope: true}},
		Permit: func(_ context.Context, command string) build.Permission {
			permitted = append(permitted, command)
			if strings.HasPrefix(command, "git push") {
				return build.Permission{OK: false, Reason: "會改變 Git 的歷史或狀態"}
			}
			return build.Permission{OK: true, Reason: "讀取與建置"}
		},
		Before: func(path string) ([]byte, bool) {
			if path == "damage.go" {
				return []byte("package x\n\nconst crit = 1\n"), true
			}
			return nil, false
		},
		Unmarked: func(context.Context) []string { return unmarked },
		Inbox: func() []llm.Message {
			in := inbox
			inbox = nil
			return in
		},
	}
	h, err := startHooks(context.Background(), job, func(a build.Action) { actions = append(actions, a) })
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()

	// The hook client: what Claude Code runs for each tool call.
	call := func(in HookInput, secret string) (int, map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(in)
		var out, errOut bytes.Buffer
		code := RunHook([]string{h.url, secret}, bytes.NewReader(raw), &out, &errOut)
		var m map[string]any
		json.Unmarshal(out.Bytes(), &m)
		return code, m
	}
	decision := func(m map[string]any) string {
		hs, _ := m["hookSpecificOutput"].(map[string]any)
		d, _ := hs["permissionDecision"].(string)
		return d
	}
	pre := func(tool string, input map[string]any) string {
		raw, _ := json.Marshal(input)
		code, m := call(HookInput{Event: "PreToolUse", Tool: tool, Input: raw}, h.secret)
		if code != 0 {
			t.Fatalf("%s: exit %d", tool, code)
		}
		return decision(m)
	}

	// Commands: the hands rules decide.
	if d := pre("Bash", map[string]any{"command": "git push origin main"}); d != "deny" {
		t.Errorf("git push = %s", d)
	}
	if d := pre("Bash", map[string]any{"command": "go test ./..."}); d != "allow" {
		t.Errorf("go test = %s", d)
	}
	if d := pre("WebFetch", map[string]any{"url": "https://example.com"}); d != "allow" || permitted[len(permitted)-1] != "curl https://example.com" {
		t.Errorf("the network goes through the rules: %s %v", d, permitted)
	}
	// Files: inside the project only, never .git.
	if d := pre("Write", map[string]any{"file_path": filepath.Join(root, "new.go")}); d != "allow" {
		t.Errorf("write inside = %s", d)
	}
	if d := pre("Edit", map[string]any{"file_path": filepath.Join(filepath.Dir(root), "elsewhere.go")}); d != "deny" {
		t.Errorf("write outside = %s", d)
	}
	if d := pre("Read", map[string]any{"file_path": "../secret.txt"}); d != "deny" {
		t.Errorf("read outside = %s", d)
	}
	if d := pre("Write", map[string]any{"file_path": ".git/config"}); d != "deny" {
		t.Errorf("write .git = %s", d)
	}
	// A wrong secret, or no TealPrint at all: refused.
	raw, _ := json.Marshal(map[string]any{"command": "ls"})
	if code, _ := call(HookInput{Event: "PreToolUse", Tool: "Bash", Input: raw}, "wrong"); code != 2 {
		t.Errorf("wrong secret: exit %d", code)
	}
	var sink bytes.Buffer
	if code := RunHook([]string{"http://127.0.0.1:1", "x"}, strings.NewReader("{}"), &sink, &sink); code != 2 {
		t.Errorf("TealPrint unreachable: exit %d (must refuse)", code)
	}

	// What the user said arrives after the next tool.
	write, _ := json.Marshal(map[string]any{"file_path": "damage.go"})
	_, post := call(HookInput{Event: "PostToolUse", Tool: "Edit", Input: write}, h.secret)
	ctxText, _ := post["hookSpecificOutput"].(map[string]any)["additionalContext"].(string)
	if !strings.Contains(ctxText, "倍率改成 3") || !strings.Contains(ctxText, "mark") {
		t.Errorf("after the edit: %q", ctxText)
	}

	// Unmarked changes: it may not finish.
	_, stop := call(HookInput{Event: "Stop"}, h.secret)
	if stop["decision"] != "block" || !strings.Contains(stop["reason"].(string), "damage.go") {
		t.Fatalf("stop with unmarked changes = %v", stop)
	}
	// It marks the change: the diff since the construction began, on the block.
	if _, err := h.mark(markInput{Paths: []string{"damage.go"}, Blocks: []string{"nope"}}); err == nil {
		t.Error("an unknown block was accepted")
	}
	msg, err := h.mark(markInput{Paths: []string{"damage.go"}, Blocks: []string{"combat"}, Label: "暴擊倍率改成 2"})
	if err != nil {
		t.Fatal(err)
	}
	last := actions[len(actions)-1]
	if last.Kind != "mark" || last.Mark.Op != build.OpModify || !strings.Contains(last.Mark.Detail, "+const crit = 2") || !strings.Contains(msg, "damage.go") {
		t.Fatalf("mark = %+v", last)
	}
	unmarked = nil
	if _, stop := call(HookInput{Event: "Stop"}, h.secret); stop["decision"] != nil {
		t.Fatalf("everything marked, it may finish: %v", stop)
	}
}

// Its usage is recorded.
func TestParseRecordsUsage(t *testing.T) {
	out := `{"type":"result","subtype":"success","is_error":false,"result":"好了","usage":{"input_tokens":1200,"output_tokens":300,"cache_read_input_tokens":800},"modelUsage":{"claude-opus-5-5":{}}}`
	var usage *build.Action
	Parse(strings.NewReader(out), func(a build.Action) {
		if a.Kind == "usage" {
			usage = &a
		}
	})
	if usage == nil || usage.Usage.InputTokens != 1200 || usage.Usage.CacheRead != 800 || usage.Model != "claude-opus-5-5" {
		t.Fatalf("usage = %+v", usage)
	}
}
