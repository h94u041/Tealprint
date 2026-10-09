// Package claudecode is the Claude Code Builder capability (spec 7): it runs
// Claude Code headless in the project folder, feeds the task through stdin,
// and turns its stream-json output into recorded actions.
//
// Claude Code is held to TealPrint's rules like the built-in builder (spec
// 5.6, the hands policy; spec 7, the marking rule): every tool call first
// goes through a hook to TealPrint, which allows, asks the user or refuses it
// with the same rules; files stay inside the project; every change must be
// marked to blocks (with the "mark" tool TealPrint gives it) before it may
// finish; its commands get no secrets; stopping ends it and everything it
// started; its usage is recorded; what the user says while it works reaches
// it, and it asks the user through TealPrint.
package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/llm"
)

// Builder runs Claude Code.
type Builder struct {
	// Command is the claude executable; empty means Find().
	Command string
	// Prefix goes before Claude's own arguments (for wrapper commands).
	Prefix []string
	// HookCommand runs the hook client (TealPrint's core: "<core> builder-hook");
	// empty means this executable with "builder-hook".
	HookCommand []string
}

// Name implements build.Builder.
func (*Builder) Name() string { return "Claude Code" }

// Actor is who Claude Code's changes are by.
func (*Builder) Actor() string { return events.ActorClaudeCode }

// Find locates Claude Code: TEALPRINT_CLAUDE, claude.exe on PATH, or the npm
// global install. It prefers the native exe over the .cmd shim, whose
// argument quoting is unreliable on Windows.
func Find() (string, error) {
	if p := os.Getenv("TEALPRINT_CLAUDE"); p != "" {
		return p, nil
	}
	if p, err := exec.LookPath("claude.exe"); err == nil {
		return p, nil
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		p := filepath.Join(appData, "npm", "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("找不到 Claude Code（claude.exe）；請安裝 Claude Code，或用環境變數 TEALPRINT_CLAUDE 指定位置")
}

// Args returns the command-line arguments for a job: its hook settings and MCP config files.
func Args(settings, mcpConfig string) []string {
	// Claude Code does not ask on its own; every tool call goes to TealPrint's
	// hook, which decides with the hands rules (and may ask the user).
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "bypassPermissions"}
	if settings != "" {
		args = append(args, "--settings", settings)
	}
	if mcpConfig != "" {
		args = append(args, "--mcp-config", mcpConfig, "--strict-mcp-config")
	}
	return args
}

// MCPConfig is the --mcp-config file content: TealPrint's endpoint (the
// blueprint and the harness tools) and this construction's own tools.
func MCPConfig(url, token, handsURL, secret string) ([]byte, error) {
	servers := map[string]any{}
	if url != "" {
		servers["tealprint"] = map[string]any{"type": "http", "url": url, "headers": map[string]string{"Authorization": "Bearer " + token}}
	}
	if handsURL != "" {
		servers[HandsServer] = map[string]any{"type": "http", "url": handsURL, "headers": map[string]string{SecretHeader: secret}}
	}
	return json.Marshal(map[string]any{"mcpServers": servers})
}

// HandsServer is the MCP server name of this construction's own tools.
const HandsServer = "tealprint-hands"

// Settings is the --settings file content: every tool call, every tool
// result and the wish to stop go to TealPrint first.
func Settings(hookCommand string) ([]byte, error) {
	hook := []map[string]any{{"matcher": "*", "hooks": []map[string]any{{"type": "command", "command": hookCommand, "timeout": 86400}}}}
	stop := []map[string]any{{"hooks": []map[string]any{{"type": "command", "command": hookCommand, "timeout": 600}}}}
	return json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": hook, "PostToolUse": hook, "Stop": stop}})
}

// rules tells Claude Code how TealPrint works with it.
const rules = `

## 你在 TealPrint 的規則下施工
- 你的每個工具呼叫都先經過 TealPrint 判定：允許、先問使用者、或拒絕（例如改變 Git 歷史、碰專案以外的路徑、讀密鑰一律拒絕）。被拒絕時換做法，不要繞過。
- 每個實際改動（新增、修改、刪除檔案；安裝或卸載等會改變東西的指令）都要用 mcp__` + HandsServer + `__mark 標記到積木（積木 id 在任務裡）；還有沒標記的改動時不能結束。
- 需要使用者決定時，用 mcp__` + HandsServer + `__ask_user 問（給選項），等回答再繼續。
- 發現某個功能還不符合工作文檔時，用 mcp__` + HandsServer + `__doc_mismatch 標記。
- 使用者在施工中說的話會在工具結果後面出現，請照做。
`

// Build implements build.Builder.
func (b *Builder) Build(ctx context.Context, job build.Job, onAction func(build.Action)) (build.Outcome, error) {
	bin := b.Command
	if bin == "" {
		var err error
		if bin, err = Find(); err != nil {
			return build.Outcome{}, err
		}
	}
	// One report at a time: the hooks and the output reader run side by side.
	var mu sync.Mutex
	report := func(a build.Action) {
		mu.Lock()
		defer mu.Unlock()
		onAction(a)
	}

	hooks, err := startHooks(ctx, job, report)
	if err != nil {
		return build.Outcome{}, err
	}
	defer hooks.close()

	hookCmd := b.HookCommand
	if len(hookCmd) == 0 {
		exe, err := os.Executable()
		if err != nil {
			return build.Outcome{}, err
		}
		hookCmd = []string{exe, "builder-hook"}
	}
	settings, err := Settings(commandLine(append(append([]string{}, hookCmd...), hooks.url, hooks.secret)))
	if err != nil {
		return build.Outcome{}, err
	}
	settingsPath, err := tempFile("tealprint-settings-*.json", settings)
	if err != nil {
		return build.Outcome{}, err
	}
	defer os.Remove(settingsPath)
	cfg, err := MCPConfig(job.MCPURL, job.MCPToken, hooks.url+"/mcp", hooks.secret)
	if err != nil {
		return build.Outcome{}, err
	}
	mcpPath, err := tempFile("tealprint-mcp-*.json", cfg)
	if err != nil {
		return build.Outcome{}, err
	}
	defer os.Remove(mcpPath)

	cmd := exec.CommandContext(ctx, bin, append(append([]string{}, b.Prefix...), Args(settingsPath, mcpPath)...)...)
	cmd.Dir = job.Root
	cmd.Stdin = strings.NewReader(job.Prompt + rules)
	if len(job.Env) > 0 {
		cmd.Env = job.Env // no secrets
	}
	// Stopping ends Claude Code and everything it started.
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return build.Outcome{}, err
	}
	if err := cmd.Start(); err != nil {
		return build.Outcome{}, fmt.Errorf("start Claude Code: %w", err)
	}
	outcome, sawResult := Parse(stdout, report)
	waitErr := cmd.Wait()
	if !sawResult {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		return build.Outcome{Summary: msg, Failed: true}, nil
	}
	return outcome, nil
}

func tempFile(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// commandLine quotes a command for the hook setting (run by a shell).
func commandLine(parts []string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strconv.Quote(p)
	}
	return strings.Join(out, " ")
}

// killTree ends a process and everything it started.
func killTree(p *os.Process) error {
	if p == nil {
		return nil
	}
	if runtime.GOOS == "windows" {
		if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run(); err == nil {
			return nil
		}
	}
	return p.Kill()
}

// Parse reads Claude Code's stream-json output. It reports each tool call and
// text as an action, the usage of the run, and returns the final result.
func Parse(r io.Reader, onAction func(build.Action)) (build.Outcome, bool) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	var outcome build.Outcome
	saw := false
	for sc.Scan() {
		var msg struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
			Message struct {
				Content []struct {
					Type  string          `json:"type"`
					Text  string          `json:"text"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content"`
			} `json:"message"`
			Usage struct {
				InputTokens   int64 `json:"input_tokens"`
				OutputTokens  int64 `json:"output_tokens"`
				CacheRead     int64 `json:"cache_read_input_tokens"`
				CacheCreation int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
			ModelUsage map[string]json.RawMessage `json:"modelUsage"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Type {
		case "assistant":
			for _, c := range msg.Message.Content {
				switch c.Type {
				case "tool_use":
					onAction(build.Action{Kind: "tool", Tool: c.Name, Summary: summarize(c.Input), Detail: string(c.Input)})
				case "text":
					if t := strings.TrimSpace(c.Text); t != "" {
						onAction(build.Action{Kind: "text", Summary: t, Detail: t})
					}
				}
			}
		case "result":
			saw = true
			outcome = build.Outcome{Summary: msg.Result, Failed: msg.IsError || (msg.Subtype != "" && msg.Subtype != "success")}
			if u := msg.Usage; u.InputTokens+u.OutputTokens > 0 {
				model := ""
				for m := range msg.ModelUsage {
					model = m
					break
				}
				onAction(build.Action{Kind: "usage", Model: model, Usage: &llm.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheRead: u.CacheRead, CacheWrite: u.CacheCreation}})
			}
			onAction(build.Action{Kind: "result", Summary: msg.Result})
		}
	}
	return outcome, saw
}

// summarize picks the most telling field of a tool input.
func summarize(input json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range []string{"file_path", "path", "command", "pattern", "url", "description"} {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}
