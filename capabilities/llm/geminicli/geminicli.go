// Package geminicli is an LLM provider that asks the local Gemini CLI (W8):
// the user's own `gemini` login (a Google account or its free quota), run
// headless. It answers text and JSON (the schema goes into the prompt); it
// cannot run tools, so constructions stay with a provider that can.
package geminicli

import (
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

	"tealprint/internal/llm"
)

// Provider runs the Gemini CLI.
type Provider struct {
	// Command is the gemini executable; empty means Find().
	Command string
}

// New returns the provider.
func New() *Provider { return &Provider{} }

// Kind implements llm.Provider.
func (*Provider) Kind() string { return llm.KindGeminiCLI }

// DefaultModel implements llm.Provider: "" is the CLI's own default.
func (*Provider) DefaultModel() string { return "" }

// ErrNoTools: the Gemini CLI answers in text; it cannot run TealPrint's tools.
var ErrNoTools = errors.New("Gemini CLI 不能執行 TealPrint 的工具；施工請改用其他模型（例如 Claude Code 或 API key）")

// Find locates the Gemini CLI: TEALPRINT_GEMINI, then the PATH, then npm's folder.
func Find() (string, error) {
	if p := os.Getenv("TEALPRINT_GEMINI"); p != "" {
		return p, nil
	}
	for _, name := range []string{"gemini", "gemini.cmd"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		p := filepath.Join(appData, "npm", "gemini.cmd")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", errors.New("找不到 Gemini CLI（gemini）；請先安裝並登入（npm install -g @google/gemini-cli，再執行一次 gemini），或用環境變數 TEALPRINT_GEMINI 指定位置")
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
	args := []string{"-p", "照標準輸入的內容回答。", "--output-format", "json"}
	if cfg.Model != "" {
		args = append(args, "-m", cfg.Model)
	}
	prompt := Prompt(req)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = os.TempDir()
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
		resp.Text = JSONOf(resp.Text)
	}
	return resp, nil
}

// Prompt is the whole request as one text: the system prompt, the
// conversation, and the JSON schema to follow.
func Prompt(req llm.Request) string {
	var b strings.Builder
	if req.System != "" {
		b.WriteString(req.System)
		b.WriteString("\n\n")
	}
	if len(req.Messages) == 1 && req.Messages[0].Role == "user" {
		b.WriteString(req.Messages[0].Text)
	} else {
		for _, m := range req.Messages {
			who := "使用者"
			if m.Role == "assistant" {
				who = "你"
			}
			fmt.Fprintf(&b, "【%s】\n%s\n\n", who, m.Text)
		}
	}
	if req.Schema != nil {
		schema, _ := json.Marshal(req.Schema)
		b.WriteString("\n\n只輸出一個符合下面 JSON schema 的 JSON 物件，不要有其他文字或 Markdown 標記：\n")
		b.Write(schema)
	}
	return b.String()
}

// Parse reads the CLI's JSON output: the answer, the model and the tokens.
func Parse(raw []byte) (llm.Response, error) {
	var out struct {
		Response string `json:"response"`
		Stats    struct {
			Models map[string]struct {
				Tokens map[string]int64 `json:"tokens"`
			} `json:"models"`
		} `json:"stats"`
		Error *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	start := bytes.IndexByte(raw, '{')
	if start < 0 || json.Unmarshal(raw[start:], &out) != nil {
		return llm.Response{}, fmt.Errorf("Gemini CLI 沒有回覆可讀的結果：%s", last(string(raw), 400))
	}
	if out.Error != nil && out.Error.Message != "" {
		return llm.Response{}, fmt.Errorf("Gemini CLI：%s", out.Error.Message)
	}
	resp := llm.Response{Text: strings.TrimSpace(out.Response), StopReason: "end_turn", Billing: llm.BillingSubscription}
	for model, m := range out.Stats.Models {
		if resp.Model == "" || model < resp.Model {
			resp.Model = model
		}
		t := m.Tokens
		cached := t["cached"]
		in := pick(t, "input", "prompt") - cached
		if in < 0 {
			in = 0
		}
		resp.Usage.InputTokens += in
		resp.Usage.OutputTokens += pick(t, "candidates", "output") + t["thoughts"]
		resp.Usage.CacheRead += cached
	}
	return resp, nil
}

func pick(t map[string]int64, names ...string) int64 {
	for _, n := range names {
		if v, ok := t[n]; ok {
			return v
		}
	}
	return 0
}

// JSONOf takes the JSON object out of an answer that may wrap it in a code fence or words.
func JSONOf(text string) string {
	t := strings.TrimSpace(text)
	if json.Valid([]byte(t)) {
		return t
	}
	if i, j := strings.Index(t, "{"), strings.LastIndex(t, "}"); i >= 0 && j > i && json.Valid([]byte(t[i:j+1])) {
		return t[i : j+1]
	}
	return t
}

func classify(err error) error {
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "quota") || strings.Contains(low, "rate limit") || strings.Contains(low, "429"):
		return fmt.Errorf("%w (%v)", llm.ErrRateLimited, err)
	case strings.Contains(low, "login") || strings.Contains(low, "auth") || strings.Contains(low, "credential"):
		return fmt.Errorf("%w (Gemini CLI: %v)", llm.ErrNotLoggedIn, err)
	}
	return err
}

func last(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-n:])
	}
	return s
}
