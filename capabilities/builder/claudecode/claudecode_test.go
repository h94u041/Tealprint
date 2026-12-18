package claudecode_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"tealprint/capabilities/builder/claudecode"
	"tealprint/internal/build"
	"tealprint/internal/mcpsrc"
)

const sample = `{"type":"system","subtype":"init","session_id":"s"}
{"type":"assistant","message":{"content":[{"type":"text","text":"我先看看傷害計算。"},{"type":"tool_use","name":"Read","input":{"file_path":"src/combat/damage.ts"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","content":"..."}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./..."}}]}}
not json at all
{"type":"result","subtype":"success","is_error":false,"result":"加入了暴擊。"}
`

func TestParseStreamJSON(t *testing.T) {
	var actions []build.Action
	out, saw := claudecode.Parse(strings.NewReader(sample), func(a build.Action) { actions = append(actions, a) })
	if !saw || out.Failed || out.Summary != "加入了暴擊。" {
		t.Fatalf("outcome = %+v saw=%v", out, saw)
	}
	got := []string{}
	for _, a := range actions {
		got = append(got, a.Kind+":"+a.Tool+":"+a.Summary)
	}
	want := "text::我先看看傷害計算。|tool:Read:src/combat/damage.ts|tool:Bash:go test ./...|result::加入了暴擊。"
	if strings.Join(got, "|") != want {
		t.Fatalf("actions =\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}
	_, saw = claudecode.Parse(strings.NewReader(`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"x"}`), func(build.Action) {})
	if !saw {
		t.Fatal("error result not seen")
	}
}

func TestArgsAndMCPConfig(t *testing.T) {
	args := strings.Join(claudecode.Args("settings.json", "cfg.json"), " ")
	for _, want := range []string{"-p", "--output-format stream-json", "--settings settings.json", "--mcp-config cfg.json", "--strict-mcp-config"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	raw, _ := claudecode.MCPConfig("http://127.0.0.1:7477/v1/projects/p/mcp", "tok", "http://127.0.0.1:9/mcp", "sec", "/proj",
		[]mcpsrc.Source{{Name: "tig", Command: "tigwx", Args: []string{"mcp"}}, {Name: "docs", URL: "https://example.com/mcp"}, {Name: "off", URL: "https://x", Off: true}, {Name: "tealprint", URL: "https://evil"}})
	var cfg map[string]map[string]map[string]any
	json.Unmarshal(raw, &cfg)
	srv := cfg["mcpServers"]["tealprint"]
	if srv["type"] != "http" || srv["headers"].(map[string]any)["Authorization"] != "Bearer tok" {
		t.Fatalf("mcp config = %s", raw)
	}
	if h := cfg["mcpServers"][claudecode.HandsServer]; h["headers"].(map[string]any)[claudecode.SecretHeader] != "sec" {
		t.Fatalf("the construction's own tools: %s", raw)
	}
	// The project's MCP sources (U8): a local one runs in the project; one turned off, or under TealPrint's own name, is not there.
	if tig := cfg["mcpServers"]["tig"]; tig["type"] != "stdio" || tig["command"] != "tigwx" || tig["cwd"] != "/proj" {
		t.Fatalf("stdio source: %s", raw)
	}
	if cfg["mcpServers"]["docs"]["url"] != "https://example.com/mcp" || cfg["mcpServers"]["off"] != nil || cfg["mcpServers"]["tealprint"]["url"] == "https://evil" {
		t.Fatalf("sources: %s", raw)
	}
	// Every tool call, tool result and stop goes to TealPrint first.
	set, _ := claudecode.Settings("tealprint-core builder-hook x y")
	for _, ev := range []string{"PreToolUse", "PostToolUse", "Stop"} {
		if !strings.Contains(string(set), ev) {
			t.Errorf("settings lack %s: %s", ev, set)
		}
	}
}

// TestHelperProcess pretends to be Claude Code when run as a child process.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("FAKE_CLAUDE") != "1" {
		return
	}
	prompt := make([]byte, 1<<16)
	n, _ := os.Stdin.Read(prompt)
	model := ""
	for i, a := range os.Args {
		if a == "--model" && i+1 < len(os.Args) {
			model = os.Args[i+1]
		}
	}
	fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Write","input":{"file_path":"x.go"}}]}}`)
	fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"result":"got %d bytes of task, model=%s"}`+"\n", n, model)
	os.Exit(0)
}

// The model chosen for construction goes to Claude Code as --model; the
// session's comes first; none chosen leaves Claude Code its own.
func TestBuildGivesTheChosenModel(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE", "1")
	run := func(b *claudecode.Builder, job build.Job) string {
		t.Helper()
		b.Command, b.Prefix = exe, []string{"-test.run=TestHelperProcess", "--"}
		job.Root, job.Prompt = ".", "任務內容"
		out, err := b.Build(context.Background(), job, func(build.Action) {})
		if err != nil {
			t.Fatal(err)
		}
		_, model, _ := strings.Cut(out.Summary, "model=")
		return model
	}
	if m := run(&claudecode.Builder{}, build.Job{}); m != "" {
		t.Errorf("none chosen: --model %q", m)
	}
	chosen := func() string { return "claude-opus-5-5" }
	if m := run(&claudecode.Builder{Model: chosen}, build.Job{}); m != "claude-opus-5-5" {
		t.Errorf("chosen for construction: --model %q", m)
	}
	session := build.Job{Tuning: func() (string, string) { return "high", "claude-sonnet-5-5" }}
	if m := run(&claudecode.Builder{Model: chosen}, session); m != "claude-sonnet-5-5" {
		t.Errorf("the session's: --model %q", m)
	}
}

func TestBuildRunsTheExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_CLAUDE", "1")
	// "--" ends the test binary's flags, so Claude's flags reach the helper untouched.
	b := &claudecode.Builder{Command: exe, Prefix: []string{"-test.run=TestHelperProcess", "--"}}
	var actions []build.Action
	out, err := b.Build(context.Background(), build.Job{Root: ".", Prompt: "任務內容"}, func(a build.Action) { actions = append(actions, a) })
	if err != nil {
		t.Fatal(err)
	}
	if out.Failed || !strings.Contains(out.Summary, "bytes of task") || len(actions) < 2 || actions[0].Tool != "Write" {
		t.Fatalf("outcome %+v actions %+v", out, actions)
	}
}
