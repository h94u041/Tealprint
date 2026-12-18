// Package claudecode is the gateway's way to use a Claude subscription: the
// subscription is never sent to the API by TealPrint; every call is done by
// the local Claude Code ("claude -p"), signed in with the subscription token
// (CLAUDE_CODE_OAUTH_TOKEN) or with its own login.
//
// A call can belong to a conversation (llm.Conversation): a new one gets
// --session-id and a name telling what it is about; a later call --resume's
// it, so the conversation is also in Claude Code's own /resume list.
//
// Claude Code's own tools are off (--tools ""). A call that offers tools
// hands them to Claude Code as an MCP server; when Claude Code calls one,
// the call is returned to the caller as a tool call (llm.Response.ToolCalls),
// and the caller's next Complete with the results continues the same Claude
// Code process. So Claude Code can only act through the caller's tools, run
// by TealPrint with the caller's rules — held like a builder.
package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/llm"
)

// ToolServer is the MCP server name of the caller's tools.
const ToolServer = "tealprint-tools"

// secretHeader ties a tool call to its run.
const secretHeader = "X-TealPrint-Tools"

// maxInlineSystem is how long a system prompt may be on the command line
// (Windows limits a command line to 32K characters); a longer one goes at
// the start of the message.
const maxInlineSystem = 16000

// Provider runs Claude Code for the gateway.
type Provider struct {
	// Command is the claude executable; empty means Find().
	Command string
	// Prefix goes before Claude's own arguments (for wrapper commands and tests).
	Prefix []string
	// Idle is how long a run waits for the caller to bring tool results
	// before it is ended; 0 is ten minutes.
	Idle time.Duration
	// Batch is how long to wait for more tool calls of the same turn; 0 is 200ms.
	Batch time.Duration

	mu   sync.Mutex
	runs map[string]*run // a tool call waiting for its result -> its run
}

// New returns the provider.
func New() *Provider { return &Provider{} }

// Kind implements llm.Provider.
func (*Provider) Kind() string { return llm.KindClaudeCode }

// DefaultModel implements llm.Provider: Claude Code's own default.
func (*Provider) DefaultModel() string { return "" }

// Complete implements llm.Provider.
func (p *Provider) Complete(ctx context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	if r, results := p.waiting(req); r != nil {
		return r.answer(ctx, results)
	}
	r, err := p.start(llm.TapOf(ctx), cfg, req)
	if err != nil {
		return llm.Response{}, err
	}
	return r.next(ctx)
}

// waiting finds the run whose tool calls the request's last message answers.
func (p *Provider) waiting(req llm.Request) (*run, []llm.ToolResult) {
	if len(req.Messages) == 0 {
		return nil, nil
	}
	last := req.Messages[len(req.Messages)-1]
	if len(last.Results) == 0 {
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, res := range last.Results {
		if r, ok := p.runs[res.CallID]; ok {
			return r, last.Results
		}
	}
	return nil, nil
}

// Args are Claude Code's arguments for a call (system: the inline system prompt).
func Args(req llm.Request, system, mcpConfig, session string, resume bool) []string {
	// Partial messages: the model's output token by token, for the tail (spec 23).
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--tools", ""}
	if system != "" {
		args = append(args, "--system-prompt", system)
	}
	if req.Schema != nil {
		schema, _ := json.Marshal(req.Schema)
		args = append(args, "--json-schema", string(schema))
	}
	if c := req.Conversation; c != nil {
		if resume {
			args = append(args, "--resume", session)
		} else {
			args = append(args, "--session-id", session)
		}
		if c.Label != "" {
			args = append(args, "--name", c.Label)
		}
	} else {
		args = append(args, "--no-session-persistence")
	}
	args = append(args, "--strict-mcp-config", "--mcp-config", mcpConfig)
	if len(req.Tools) > 0 {
		args = append(args, "--allowedTools", "mcp__"+ToolServer)
	}
	return args
}

// Prompt is what is sent to Claude Code. A conversation that continues gets
// only the new turn (Claude Code has the rest), after what changed since;
// a new one gets the earlier turns written out.
func Prompt(req llm.Request, system string) string {
	var b strings.Builder
	if system != "" {
		b.WriteString("## 指示\n" + system + "\n\n")
	}
	msgs := req.Messages
	c := req.Conversation
	if c != nil && c.Session != "" {
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == "assistant" {
				msgs = msgs[i+1:]
				break
			}
		}
	}
	if c != nil && strings.TrimSpace(c.Resume) != "" {
		b.WriteString("## 上次之後的變化\n" + strings.TrimSpace(c.Resume) + "\n\n")
	}
	if len(msgs) > 1 {
		b.WriteString("## 之前的對話\n")
		for _, m := range msgs[:len(msgs)-1] {
			b.WriteString(turnText(m) + "\n")
		}
		b.WriteString("\n## 現在\n")
	}
	if len(msgs) > 0 {
		b.WriteString(msgs[len(msgs)-1].Text)
		for _, r := range msgs[len(msgs)-1].Results {
			b.WriteString("\n（工具結果：" + clip(r.Content, 4000) + "）")
		}
	}
	return b.String()
}

func turnText(m llm.Message) string {
	who := "使用者"
	if m.Role == "assistant" {
		who = "你"
	}
	var parts []string
	if t := strings.TrimSpace(m.Text); t != "" {
		parts = append(parts, t)
	}
	for _, c := range m.ToolCalls {
		parts = append(parts, fmt.Sprintf("（呼叫工具 %s：%s）", c.Name, clip(string(c.Input), 500)))
	}
	for _, r := range m.Results {
		parts = append(parts, "（工具結果："+clip(r.Content, 2000)+"）")
	}
	return who + "：" + strings.Join(parts, " ")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Env is Claude Code's environment: no API keys of any kind, and the
// subscription token when there is one (else its own login is used).
func Env(base []string, key string) []string {
	var out []string
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL", "MCP_TOOL_TIMEOUT":
			continue
		}
		out = append(out, kv)
	}
	if strings.HasPrefix(key, llm.SubscriptionPrefix) {
		out = append(out, "CLAUDE_CODE_OAUTH_TOKEN="+key)
	}
	// A tool may wait for the user (a question while building).
	return append(out, "MCP_TOOL_TIMEOUT=86400000")
}

// step is what a run reports: a tool call, or the end.
type step struct {
	call  *call
	final *llm.Response
	err   error
}

type call struct {
	id     string
	name   string
	input  json.RawMessage
	answer chan llm.ToolResult
}

// run is one Claude Code process; with tools it spans several Complete calls.
type run struct {
	p       *Provider
	cmd     *exec.Cmd
	steps   chan step
	ctx     context.Context // the run's own life (not one call's)
	end     context.CancelFunc
	session string
	model   string
	mu      sync.Mutex
	tap     llm.Tap // the tail of the call in progress (spec 23)
	calls   map[string]*call
	n       int
	text    strings.Builder // what it said since the last step
	idle    *time.Timer
	cleanup []func()
	request []byte
	raw     bytes.Buffer
	// Usage: each turn's (by message id, the latest seen), which are told
	// with a step already, and the sum told; the end tells the rest.
	turns map[string]llm.Usage
	told  map[string]bool
	sum   llm.Usage
}

// wireUsage is Claude Code's usage (snake case, as the API's).
type wireUsage struct {
	InputTokens   int64 `json:"input_tokens"`
	OutputTokens  int64 `json:"output_tokens"`
	CacheRead     int64 `json:"cache_read_input_tokens"`
	CacheCreation int64 `json:"cache_creation_input_tokens"`
}

func (w wireUsage) usage() llm.Usage {
	return llm.Usage{InputTokens: w.InputTokens, OutputTokens: w.OutputTokens, CacheRead: w.CacheRead, CacheWrite: w.CacheCreation}
}

// turn keeps one turn's usage (a message comes once per block, the usage growing). r.mu held.
func (r *run) turn(id string, u llm.Usage) {
	if r.turns == nil {
		r.turns, r.told = map[string]llm.Usage{}, map[string]bool{}
	}
	if !r.told[id] {
		r.turns[id] = u
	}
}

// untold is the usage of the turns not told yet, now told: a step's own tokens. r.mu held.
func (r *run) untold() llm.Usage {
	var u llm.Usage
	for id, t := range r.turns {
		if r.told[id] {
			continue
		}
		r.told[id] = true
		u = add(u, t)
	}
	r.sum = add(r.sum, u)
	return u
}

// rest is the end's usage: the run's total less what the steps told, or
// what is left untold when the total is missing. r.mu held.
func (r *run) rest(total llm.Usage) llm.Usage {
	left := r.untold()
	r.sum = add(r.sum, llm.Usage{InputTokens: -left.InputTokens, OutputTokens: -left.OutputTokens, CacheRead: -left.CacheRead, CacheWrite: -left.CacheWrite})
	if total.InputTokens+total.OutputTokens == 0 {
		return left
	}
	d := llm.Usage{InputTokens: total.InputTokens - r.sum.InputTokens, OutputTokens: total.OutputTokens - r.sum.OutputTokens, CacheRead: total.CacheRead - r.sum.CacheRead, CacheWrite: total.CacheWrite - r.sum.CacheWrite}
	if d.InputTokens < 0 || d.OutputTokens < 0 || d.CacheRead < 0 || d.CacheWrite < 0 {
		return left // the total does not cover the steps (another count): keep each turn's own
	}
	return d
}

func add(a, b llm.Usage) llm.Usage {
	return llm.Usage{InputTokens: a.InputTokens + b.InputTokens, OutputTokens: a.OutputTokens + b.OutputTokens, CacheRead: a.CacheRead + b.CacheRead, CacheWrite: a.CacheWrite + b.CacheWrite}
}

func (p *Provider) start(tap llm.Tap, cfg llm.Config, req llm.Request) (*run, error) {
	bin := p.Command
	if bin == "" {
		var err error
		if bin, err = Find(); err != nil {
			return nil, err
		}
	}
	ctx, end := context.WithCancel(context.Background())
	r := &run{p: p, steps: make(chan step, 64), ctx: ctx, end: end, calls: map[string]*call{}, tap: tap}
	ok := false
	defer func() {
		if !ok {
			r.close()
		}
	}()

	resume := false
	if c := req.Conversation; c != nil {
		r.session, resume = c.Session, c.Session != ""
		if r.session == "" {
			r.session = newUUID()
		}
	}
	servers := map[string]any{}
	if len(req.Tools) > 0 {
		url, secret, err := r.serveTools(req.Tools)
		if err != nil {
			return nil, err
		}
		servers[ToolServer] = map[string]any{"type": "http", "url": url, "headers": map[string]string{secretHeader: secret}}
	}
	mcpConfig, _ := json.Marshal(map[string]any{"mcpServers": servers})
	mcpPath, err := r.tempFile("tealprint-tools-*.json", mcpConfig)
	if err != nil {
		return nil, err
	}
	system, inPrompt := req.System, ""
	if len(system) > maxInlineSystem {
		system, inPrompt = "", req.System
	}
	args := Args(req, system, mcpPath, r.session, resume)
	if cfg.Model != "" {
		args = append(args, "--model", cfg.Model) // the model chosen for this work
	}
	prompt := Prompt(req, inPrompt)
	r.request, _ = json.Marshal(map[string]any{"args": args, "prompt": prompt})

	cmd := exec.CommandContext(ctx, bin, append(append([]string{}, p.Prefix...), args...)...)
	if c := req.Conversation; c != nil && c.Dir != "" {
		cmd.Dir = c.Dir // Claude Code keeps sessions by folder
	} else {
		cmd.Dir = os.TempDir()
	}
	cmd.Env = Env(os.Environ(), cfg.APIKey)
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Cancel = func() error { return killTree(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start Claude Code: %w", err)
	}
	r.cmd = cmd
	go r.read(stdout, &stderr)
	ok = true
	return r, nil
}

// read turns Claude Code's output into steps; the last one is the end.
func (r *run) read(stdout io.Reader, stderr *bytes.Buffer) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	var final *llm.Response
	var failure error
	var tail Tail
	for sc.Scan() {
		line := sc.Bytes()
		r.mu.Lock()
		tap := r.tap
		r.mu.Unlock()
		for _, piece := range tail.Pieces(line) {
			tap.Piece(piece)
		}
		var msg struct {
			Type      string `json:"type"`
			Subtype   string `json:"subtype"`
			SessionID string `json:"session_id"`
			Model     string `json:"model"`
			IsError   bool   `json:"is_error"`
			Result    string `json:"result"`
			Message   struct {
				ID      string `json:"id"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				Usage *wireUsage `json:"usage"`
			} `json:"message"`
			Structured json.RawMessage            `json:"structured_output"`
			Usage      wireUsage                  `json:"usage"`
			ModelUsage map[string]json.RawMessage `json:"modelUsage"`
		}
		parsed := json.Unmarshal(line, &msg) == nil
		// The record keeps the whole messages; the partial ones are only for the tail.
		if !parsed || msg.Type != "stream_event" {
			r.mu.Lock()
			r.raw.Write(line)
			r.raw.WriteByte('\n')
			r.mu.Unlock()
		}
		if !parsed {
			continue
		}
		switch msg.Type {
		case "system":
			r.mu.Lock()
			if msg.SessionID != "" {
				r.session = msg.SessionID
			}
			if msg.Model != "" {
				r.model = msg.Model
			}
			r.mu.Unlock()
		case "assistant":
			r.mu.Lock()
			if u := msg.Message.Usage; u != nil && msg.Message.ID != "" {
				r.turn(msg.Message.ID, u.usage())
			}
			for _, c := range msg.Message.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
					if r.text.Len() > 0 {
						r.text.WriteString("\n\n")
					}
					r.text.WriteString(strings.TrimSpace(c.Text))
				}
			}
			r.mu.Unlock()
		case "result":
			if msg.IsError || (msg.Subtype != "" && msg.Subtype != "success") {
				failure = classify(msg.Result, msg.Subtype)
				continue
			}
			text := msg.Result
			if len(msg.Structured) > 0 && string(msg.Structured) != "null" {
				text = string(msg.Structured)
			}
			r.mu.Lock()
			model := r.model
			if model == "" {
				names := make([]string, 0, len(msg.ModelUsage))
				for m := range msg.ModelUsage {
					names = append(names, m)
				}
				sort.Strings(names)
				if len(names) > 0 {
					model = names[0]
				}
			}
			if msg.SessionID != "" {
				r.session = msg.SessionID
			}
			usage := r.rest(msg.Usage.usage())
			r.mu.Unlock()
			final = &llm.Response{
				Text: strings.TrimSpace(text), Model: model, StopReason: "end_turn", Billing: llm.BillingSubscription,
				Usage: usage,
			}
		}
	}
	waitErr := r.cmd.Wait()
	switch {
	case final != nil:
		r.steps <- step{final: final}
	case failure != nil:
		r.steps <- step{err: failure}
	default:
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		if msg == "" {
			msg = "沒有回覆"
		}
		r.steps <- step{err: classify(msg, "")}
	}
}

// classify maps Claude Code's failures to the gateway's codes where it can.
func classify(text, subtype string) error {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "limit") && (strings.Contains(low, "usage") || strings.Contains(low, "reached") || strings.Contains(low, "rate")):
		return fmt.Errorf("%w (Claude Code: %s)", llm.ErrRateLimited, text)
	// Claude Code is only used through a subscription: its sign-in is what is
	// wrong, never an API key.
	case strings.Contains(low, "/login") || strings.Contains(low, "not logged in") || strings.Contains(low, "invalid api key") || strings.Contains(low, "authentication") || strings.Contains(low, "oauth"):
		return fmt.Errorf("%w (Claude Code: %s)", llm.ErrNotLoggedIn, text)
	case strings.Contains(low, "overloaded"):
		return fmt.Errorf("%w (Claude Code: %s)", llm.ErrOverloaded, text)
	}
	if subtype != "" {
		return fmt.Errorf("Claude Code（%s）：%s", subtype, text)
	}
	return fmt.Errorf("Claude Code：%s", text)
}

// next waits for the run's next step: tool calls (a batch from one turn), or the end.
func (r *run) next(ctx context.Context) (llm.Response, error) {
	var first step
	select {
	case first = <-r.steps:
	case <-ctx.Done():
		r.close()
		return llm.Response{}, ctx.Err()
	}
	if first.call == nil {
		return r.finish(first)
	}
	calls := []*call{first.call}
	batch := r.p.Batch
	if batch == 0 {
		batch = 200 * time.Millisecond
	}
	wait := time.NewTimer(batch)
	defer wait.Stop()
gather:
	for {
		select {
		case s := <-r.steps:
			if s.call == nil {
				r.steps <- s // the end comes after the answers
				break gather
			}
			calls = append(calls, s.call)
		case <-wait.C:
			break gather
		}
	}
	resp := llm.Response{StopReason: "tool_use", Billing: llm.BillingSubscription}
	r.mu.Lock()
	resp.Text, resp.Session, resp.Model = strings.TrimSpace(r.text.String()), r.session, r.model
	resp.Usage = r.untold()
	r.text.Reset()
	r.mu.Unlock()
	r.p.mu.Lock()
	if r.p.runs == nil {
		r.p.runs = map[string]*run{}
	}
	for _, c := range calls {
		resp.ToolCalls = append(resp.ToolCalls, llm.ToolCall{ID: c.id, Name: c.name, Input: c.input})
		r.p.runs[c.id] = r
	}
	r.p.mu.Unlock()
	idle := r.p.Idle
	if idle == 0 {
		idle = 10 * time.Minute
	}
	r.mu.Lock()
	r.idle = time.AfterFunc(idle, r.close) // the caller did not come back
	r.mu.Unlock()
	return resp, nil
}

// answer gives the tool results to the waiting calls and goes on.
func (r *run) answer(ctx context.Context, results []llm.ToolResult) (llm.Response, error) {
	r.mu.Lock()
	if r.idle != nil {
		r.idle.Stop()
	}
	r.tap = llm.TapOf(ctx) // what comes now is this call's
	r.mu.Unlock()
	r.p.mu.Lock()
	for _, res := range results {
		delete(r.p.runs, res.CallID)
	}
	r.p.mu.Unlock()
	for _, res := range results {
		r.mu.Lock()
		c := r.calls[res.CallID]
		delete(r.calls, res.CallID)
		r.mu.Unlock()
		if c != nil {
			c.answer <- res
		}
	}
	return r.next(ctx)
}

func (r *run) finish(s step) (llm.Response, error) {
	defer r.close()
	r.mu.Lock()
	request, raw, session := r.request, append([]byte(nil), r.raw.Bytes()...), r.session
	r.mu.Unlock()
	if s.err != nil {
		return llm.Response{Session: session, Billing: llm.BillingSubscription, RawRequest: request, RawResponse: raw}, s.err
	}
	resp := *s.final
	resp.Session, resp.RawRequest, resp.RawResponse = session, request, raw
	return resp, nil
}

// close ends the process, the tool server and the temporary files.
func (r *run) close() {
	r.end()
	r.p.mu.Lock()
	for id, owner := range r.p.runs {
		if owner == r {
			delete(r.p.runs, id)
		}
	}
	r.p.mu.Unlock()
	r.mu.Lock()
	cleanup := r.cleanup
	r.cleanup = nil
	r.mu.Unlock()
	for i := len(cleanup) - 1; i >= 0; i-- {
		cleanup[i]()
	}
}

// serveTools offers the caller's tools to Claude Code; a call waits for the caller.
func (r *run) serveTools(tools []llm.Tool) (string, string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", err
	}
	buf := make([]byte, 24)
	rand.Read(buf)
	secret := hex.EncodeToString(buf)
	server := mcp.NewServer(&mcp.Implementation{Name: ToolServer, Version: "1"}, nil)
	for _, t := range tools {
		schema := any(t.Schema)
		if t.Schema == nil {
			schema = map[string]any{"type": "object"}
		}
		name := t.Name
		server.AddTool(&mcp.Tool{Name: name, Description: t.Description, InputSchema: schema}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			input := json.RawMessage(req.Params.Arguments)
			if len(input) == 0 {
				input = json.RawMessage("{}")
			}
			r.mu.Lock()
			r.n++
			c := &call{id: "cc_" + strconv.Itoa(r.n), name: name, input: input, answer: make(chan llm.ToolResult, 1)}
			r.calls[c.id] = c
			r.mu.Unlock()
			r.steps <- step{call: c}
			select {
			case res := <-c.answer:
				out := &mcp.CallToolResult{IsError: res.IsError}
				if res.Content != "" || len(res.Images) == 0 {
					out.Content = append(out.Content, &mcp.TextContent{Text: res.Content})
				}
				for _, img := range res.Images {
					out.Content = append(out.Content, &mcp.ImageContent{Data: img.Data, MIMEType: img.MediaType})
				}
				return out, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-r.ctx.Done():
				return nil, errors.New("TealPrint 結束了這次代勞")
			}
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get(secretHeader) != secret {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, req)
	})
	srv := &http.Server{Handler: mux, BaseContext: func(net.Listener) context.Context { return r.ctx }}
	go srv.Serve(ln)
	r.cleanup = append(r.cleanup, func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(c)
	})
	return "http://" + ln.Addr().String() + "/mcp", secret, nil
}

func (r *run) tempFile(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	r.cleanup = append(r.cleanup, func() { os.Remove(f.Name()) })
	return f.Name(), nil
}

// newUUID is a random (version 4) UUID, as --session-id wants.
func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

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
