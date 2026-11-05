// Package claudecode is Claude Code as an agent whose commands TealPrint
// runs (R1): its slash commands that work without a terminal, the project's
// and the user's own commands and skills, and Remote Control.
package claudecode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	cc "tealprint/capabilities/llm/claudecode"
	"tealprint/internal/agentcmd"
	"tealprint/internal/llm"
)

// Builtins are Claude Code's commands that work in print mode, the way
// TealPrint runs them.
var Builtins = []agentcmd.Command{
	{Name: "compact", Description: "壓縮專案的對話：保留重點，騰出空間", Source: "builtin", Args: "[要保留的重點]"},
	{Name: "context", Description: "看專案的對話用了多少空間", Source: "builtin"},
	{Name: "cost", Description: "這個對話的用量", Source: "builtin"},
	{Name: "init", Description: "分析專案，寫出 CLAUDE.md", Source: "builtin"},
	{Name: "review", Description: "審查目前的改動", Source: "builtin", Args: "[PR 編號]"},
	{Name: "security-review", Description: "檢查目前改動的安全問題", Source: "builtin"},
	{Name: "release-notes", Description: "Claude Code 的更新說明", Source: "builtin"},
}

// Agent is Claude Code; Home is the user's folder (its own commands and skills).
type Agent struct {
	Home string
	// Find locates claude; nil: the usual places.
	Find func() (string, error)
}

func New() *Agent {
	home, _ := os.UserHomeDir()
	return &Agent{Home: home}
}

func (*Agent) Name() string { return "Claude Code" }

func (a *Agent) bin() (string, error) {
	if a.Find != nil {
		return a.Find()
	}
	return cc.Find()
}

func (a *Agent) Available() bool { _, err := a.bin(); return err == nil }

func (a *Agent) Commands(root string) []agentcmd.Command {
	md := func(dir, source string) []agentcmd.Command {
		return agentcmd.Scan(dir, ".md", source, agentcmd.Frontmatter)
	}
	skills := func(dir string) []agentcmd.Command {
		var out []agentcmd.Command
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if p := filepath.Join(dir, e.Name(), "SKILL.md"); e.IsDir() {
				if _, err := os.Stat(p); err == nil {
					desc, args := agentcmd.Frontmatter(p)
					out = append(out, agentcmd.Command{Name: e.Name(), Description: desc, Source: "skill", Args: args})
				}
			}
		}
		return out
	}
	lists := [][]agentcmd.Command{Builtins, md(filepath.Join(root, ".claude", "commands"), "project"), skills(filepath.Join(root, ".claude", "skills"))}
	if a.Home != "" {
		lists = append(lists, md(filepath.Join(a.Home, ".claude", "commands"), "user"), skills(filepath.Join(a.Home, ".claude", "skills")))
	}
	return agentcmd.Merge(lists...)
}

// Run sends the command line as the prompt of a print-mode turn on the session.
func (a *Agent) Run(ctx context.Context, root, session, label, line string) (agentcmd.Result, error) {
	bin, err := a.bin()
	if err != nil {
		return agentcmd.Result{}, err
	}
	args := []string{"-p", "--output-format", "json"}
	if session != "" {
		args = append(args, "--resume", session)
	} else {
		session = newUUID()
		args = append(args, "--session-id", session, "--name", label)
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	cmd.Env = cc.Env(os.Environ(), "")
	cmd.Stdin = strings.NewReader(line)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var out struct {
		Result    string `json:"result"`
		IsError   bool   `json:"is_error"`
		SessionID string `json:"session_id"`
		Usage     struct {
			Input       int64 `json:"input_tokens"`
			Output      int64 `json:"output_tokens"`
			CacheRead   int64 `json:"cache_read_input_tokens"`
			CacheCreate int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
		ModelUsage map[string]json.RawMessage `json:"modelUsage"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &out); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if runErr != nil {
			return agentcmd.Result{Session: session}, fmt.Errorf("Claude Code：%v %s", runErr, clip(msg))
		}
		return agentcmd.Result{Session: session}, fmt.Errorf("Claude Code 的回覆讀不懂：%s", clip(msg))
	}
	if out.SessionID != "" {
		session = out.SessionID
	}
	r := agentcmd.Result{Text: strings.TrimSpace(out.Result), Session: session,
		Usage: llm.Usage{InputTokens: out.Usage.Input, OutputTokens: out.Usage.Output, CacheRead: out.Usage.CacheRead, CacheWrite: out.Usage.CacheCreate}}
	for m := range out.ModelUsage {
		r.Model = m
	}
	if out.IsError {
		return r, errors.New(r.Text)
	}
	return r, nil
}

func clip(s string) string {
	if r := []rune(s); len(r) > 400 {
		return string(r[:400]) + "…"
	}
	return s
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
