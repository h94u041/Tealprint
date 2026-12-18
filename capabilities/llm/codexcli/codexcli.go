// Package codexcli is an LLM provider that asks the local Codex CLI (item 1b):
// the user's own `codex login` (a ChatGPT plan), run headless with
// `codex exec`. Like the Gemini CLI it answers text and JSON (the schema goes
// into the prompt) and cannot run TealPrint's tools, so constructions stay
// with a provider that can. It reads only: the sandbox is read-only.
package codexcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"tealprint/capabilities/llm/geminicli"
	"tealprint/internal/llm"
)

// Provider runs the Codex CLI.
type Provider struct {
	// Command is the codex executable; empty means Find().
	Command string
}

// New returns the provider.
func New() *Provider { return &Provider{} }

// Kind implements llm.Provider.
func (*Provider) Kind() string { return llm.KindCodexCLI }

// DefaultModel implements llm.Provider: "" is the CLI's own default.
func (*Provider) DefaultModel() string { return "" }

// ErrNoTools: the Codex CLI answers in text here; it cannot run TealPrint's tools.
var ErrNoTools = errors.New("Codex CLI 不能執行 TealPrint 的工具；施工請改用其他模型（例如 Claude Code 或 API key）")

// Find locates the Codex CLI: TEALPRINT_CODEX, then the PATH, then npm's folder.
func Find() (string, error) {
	if p := os.Getenv("TEALPRINT_CODEX"); p != "" {
		return p, nil
	}
	for _, name := range []string{"codex", "codex.cmd"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		p := filepath.Join(appData, "npm", "codex.cmd")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("找不到 Codex CLI（codex）；請先安裝（npm install -g @openai/codex）再用 ChatGPT 登入，或用環境變數 TEALPRINT_CODEX 指定位置")
}

// Args are the arguments of one call: the prompt comes on standard input.
func Args(model, lastMessage string) []string {
	args := []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", "read-only", "--output-last-message", lastMessage}
	if model != "" {
		args = append(args, "-m", model)
	}
	return append(args, "-")
}

// Complete implements llm.Provider.
func (p *Provider) Complete(ctx context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	if len(req.Tools) > 0 {
		return llm.Response{}, ErrNoTools
	}
	bin := p.Command
	if bin == "" {
		var err error
		if bin, err = Find(); err != nil {
			return llm.Response{}, fmt.Errorf("%w (%v)", llm.ErrNotConfigured, err)
		}
	}
	dir, err := os.MkdirTemp("", "tealprint-codex-*")
	if err != nil {
		return llm.Response{}, err
	}
	defer os.RemoveAll(dir)
	lastMessage := filepath.Join(dir, "last.txt")
	args := Args(cfg.Model, lastMessage)
	prompt := geminicli.Prompt(req)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir // an empty folder: nothing of the user's to read
	cmd.Stdin = strings.NewReader(prompt)
	cmd.WaitDelay = 5 * time.Second
	if runtime.GOOS == "windows" {
		cmd.Cancel = func() error {
			if cmd.Process == nil {
				return nil
			}
			return exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(cmd.Process.Pid)).Run()
		}
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	raw := stdout.Bytes()
	request, _ := json.Marshal(map[string]any{"args": args, "prompt": prompt})
	resp, err := Parse(raw)
	if text, rerr := os.ReadFile(lastMessage); rerr == nil && strings.TrimSpace(string(text)) != "" {
		resp.Text = strings.TrimSpace(string(text))
		if err != nil && resp.Text != "" {
			err = nil
		}
	}
	resp.RawRequest, resp.RawResponse = request, append([]byte(nil), raw...)
	if err == nil && runErr != nil && resp.Text == "" {
		err = runErr
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" && !strings.Contains(err.Error(), msg) {
			err = fmt.Errorf("%w：%s", err, last(msg, 400))
		}
		return resp, classify(err)
	}
	if req.Schema != nil {
		resp.Text = geminicli.JSONOf(resp.Text)
	}
	return resp, nil
}

// Parse reads the CLI's JSON lines: the last answer, the tokens, an error.
func Parse(raw []byte) (llm.Response, error) {
	resp := llm.Response{StopReason: "end_turn", Billing: llm.BillingSubscription}
	var failure string
	seen := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var ev struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage struct {
				Input  int64 `json:"input_tokens"`
				Cached int64 `json:"cached_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"usage"`
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		seen = true
		switch ev.Type {
		case "item.completed":
			if ev.Item.Type == "agent_message" && ev.Item.Text != "" {
				resp.Text = strings.TrimSpace(ev.Item.Text)
			}
		case "turn.completed":
			in := ev.Usage.Input - ev.Usage.Cached
			if in < 0 {
				in = 0
			}
			resp.Usage.InputTokens += in
			resp.Usage.CacheRead += ev.Usage.Cached
			resp.Usage.OutputTokens += ev.Usage.Output
		case "turn.failed", "error":
			failure = ev.Message
			if ev.Error.Message != "" {
				failure = ev.Error.Message
			}
		}
	}
	if failure != "" {
		return resp, fmt.Errorf("Codex CLI：%s", failure)
	}
	if !seen {
		return resp, fmt.Errorf("Codex CLI 沒有回覆可讀的結果：%s", last(string(raw), 400))
	}
	return resp, nil
}

func classify(err error) error {
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "usage limit") || strings.Contains(low, "rate limit") || strings.Contains(low, "429"):
		return fmt.Errorf("%w (%v)", llm.ErrRateLimited, err)
	case strings.Contains(low, "login") || strings.Contains(low, "auth") || strings.Contains(low, "401"):
		return fmt.Errorf("%w (Codex: %v)", llm.ErrNotLoggedIn, err)
	}
	return err
}

func last(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}
