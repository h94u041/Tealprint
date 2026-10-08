// Package claudecode is the Claude Code Builder capability (spec 7): it runs
// Claude Code headless in the project folder with full authorization inside
// the project, feeds the task through stdin, connects it to TealPrint's MCP
// endpoint, and turns its stream-json output into recorded actions.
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
	"strings"

	"tealprint/internal/build"
)

// Builder runs Claude Code.
type Builder struct {
	// Command is the claude executable; empty means Find().
	Command string
	// Prefix goes before Claude's own arguments (for wrapper commands).
	Prefix []string
}

// Name implements build.Builder.
func (*Builder) Name() string { return "Claude Code" }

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

// Args returns the command-line arguments for a job whose MCP config is at mcpConfig.
func Args(mcpConfig string) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose",
		// Full authorization inside the project; every action is recorded (spec 9.4).
		"--permission-mode", "bypassPermissions"}
	if mcpConfig != "" {
		args = append(args, "--mcp-config", mcpConfig, "--strict-mcp-config")
	}
	return args
}

// MCPConfig is the --mcp-config file content for the TealPrint endpoint.
func MCPConfig(url, token string) ([]byte, error) {
	return json.Marshal(map[string]any{"mcpServers": map[string]any{
		"tealprint": map[string]any{"type": "http", "url": url, "headers": map[string]string{"Authorization": "Bearer " + token}},
	}})
}

// Build implements build.Builder.
func (b *Builder) Build(ctx context.Context, job build.Job, onAction func(build.Action)) (build.Outcome, error) {
	bin := b.Command
	if bin == "" {
		var err error
		if bin, err = Find(); err != nil {
			return build.Outcome{}, err
		}
	}
	mcpPath := ""
	if job.MCPURL != "" {
		cfg, err := MCPConfig(job.MCPURL, job.MCPToken)
		if err != nil {
			return build.Outcome{}, err
		}
		f, err := os.CreateTemp("", "tealprint-mcp-*.json")
		if err != nil {
			return build.Outcome{}, err
		}
		mcpPath = f.Name()
		defer os.Remove(mcpPath)
		_, werr := f.Write(cfg)
		f.Close()
		if werr != nil {
			return build.Outcome{}, werr
		}
	}

	cmd := exec.CommandContext(ctx, bin, append(append([]string{}, b.Prefix...), Args(mcpPath)...)...)
	cmd.Dir = job.Root
	cmd.Stdin = strings.NewReader(job.Prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return build.Outcome{}, err
	}
	if err := cmd.Start(); err != nil {
		return build.Outcome{}, fmt.Errorf("start Claude Code: %w", err)
	}
	outcome, sawResult := Parse(stdout, onAction)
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

// Parse reads Claude Code's stream-json output. It reports each tool call and
// text as an action and returns the final result.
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
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Type {
		case "assistant":
			for _, c := range msg.Message.Content {
				switch c.Type {
				case "tool_use":
					onAction(build.Action{Kind: "tool", Tool: c.Name, Summary: summarize(c.Input)})
				case "text":
					if t := strings.TrimSpace(c.Text); t != "" {
						onAction(build.Action{Kind: "text", Summary: t})
					}
				}
			}
		case "result":
			saw = true
			outcome = build.Outcome{Summary: msg.Result, Failed: msg.IsError || (msg.Subtype != "" && msg.Subtype != "success")}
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
