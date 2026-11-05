package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"tealprint/internal/llm"
)

// The test binary is also a fake Claude Code: TEALPRINT_FAKE_CLAUDE says how
// it behaves, FAKE_ARGS where it writes what it was given.
func TestMain(m *testing.M) {
	if mode := os.Getenv("TEALPRINT_FAKE_CLAUDE"); mode != "" {
		os.Exit(fakeClaude(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func flag(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func fakeClaude(mode string, args []string) int {
	prompt, _ := io.ReadAll(os.Stdin)
	cwd, _ := os.Getwd()
	seen, _ := json.Marshal(map[string]any{
		"args": args, "prompt": string(prompt), "cwd": cwd,
		"token": os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"), "apiKey": os.Getenv("ANTHROPIC_API_KEY"),
	})
	os.WriteFile(os.Getenv("FAKE_ARGS"), seen, 0o644)
	session := flag(args, "--session-id")
	if session == "" {
		session = flag(args, "--resume")
	}
	emit := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	emit(map[string]any{"type": "system", "subtype": "init", "session_id": session, "model": "claude-sonnet-5-5"})
	usage := map[string]any{"input_tokens": 120, "output_tokens": 30, "cache_read_input_tokens": 7}
	switch mode {
	case "json":
		emit(map[string]any{"type": "result", "subtype": "success", "result": "見結構化輸出", "structured_output": map[string]any{"ok": true}, "session_id": session, "usage": usage})
	case "fail":
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "Claude AI usage limit reached|1760000000"})
	case "stream":
		// Partial messages: thinking and the reply token by token, then the whole message.
		ev := func(e map[string]any) {
			emit(map[string]any{"type": "stream_event", "event": e, "session_id": session})
		}
		ev(map[string]any{"type": "message_start"})
		ev(map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking"}})
		for _, t := range []string{"先看", "積木圖"} {
			ev(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": t}})
		}
		ev(map[string]any{"type": "content_block_start", "index": 1, "content_block": map[string]any{"type": "text"}})
		for _, t := range []string{`{"ok"`, `:true}`} {
			ev(map[string]any{"type": "content_block_delta", "index": 1, "delta": map[string]any{"type": "text_delta", "text": t}})
		}
		emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"ok":true}`}}}})
		emit(map[string]any{"type": "result", "subtype": "success", "result": `{"ok":true}`, "session_id": session, "usage": usage})
	case "tools":
		var cfg struct {
			MCPServers map[string]struct {
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			} `json:"mcpServers"`
		}
		raw, _ := os.ReadFile(flag(args, "--mcp-config"))
		json.Unmarshal(raw, &cfg)
		srv := cfg.MCPServers[ToolServer]
		ctx := context.Background()
		client := mcp.NewClient(&mcp.Implementation{Name: "fake-claude", Version: "1"}, nil)
		hc := &http.Client{Transport: headers{srv.Headers}}
		cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: hc}, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "connect:", err)
			return 1
		}
		text := func(r *mcp.CallToolResult) string {
			if r == nil || len(r.Content) == 0 {
				return ""
			}
			t, _ := r.Content[0].(*mcp.TextContent)
			return t.Text
		}
		// Each turn says its own usage; a message comes once per block, its usage growing.
		turn := func(id string, in, out, cache int) map[string]any {
			return map[string]any{"input_tokens": in, "output_tokens": out, "cache_read_input_tokens": cache}
		}
		emit(map[string]any{"type": "assistant", "message": map[string]any{"id": "m1", "usage": turn("m1", 100, 10, 50), "content": []any{map[string]any{"type": "text", "text": "我先讀檔。"}}}})
		emit(map[string]any{"type": "assistant", "message": map[string]any{"id": "m1", "usage": turn("m1", 100, 12, 50), "content": []any{map[string]any{"type": "tool_use", "name": "read_file"}}}})
		r1, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": "a.txt"}})
		if err != nil {
			fmt.Fprintln(os.Stderr, "call:", err)
			return 1
		}
		// Two calls in one turn.
		emit(map[string]any{"type": "assistant", "message": map[string]any{"id": "m2", "usage": turn("m2", 5, 20, 0), "content": []any{map[string]any{"type": "tool_use", "name": "read_file"}}}})
		var wg sync.WaitGroup
		out := make([]string, 2)
		for i, p := range []string{"b.txt", "c.txt"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, _ := cs.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": p}})
				out[i] = text(r)
			}()
		}
		wg.Wait()
		emit(map[string]any{"type": "assistant", "message": map[string]any{"id": "m3", "usage": turn("m3", 3, 8, 0), "content": []any{map[string]any{"type": "text", "text": "好了"}}}})
		// The run's total: every turn.
		emit(map[string]any{"type": "result", "subtype": "success", "result": "讀到：" + text(r1) + "," + out[0] + "," + out[1], "session_id": session, "usage": turn("", 108, 40, 50)})
	}
	return 0
}

type headers struct{ h map[string]string }

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	for k, v := range h.h {
		r.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(r)
}

type seen struct {
	Args   []string `json:"args"`
	Prompt string   `json:"prompt"`
	Cwd    string   `json:"cwd"`
	Token  string   `json:"token"`
	APIKey string   `json:"apiKey"`
}

func fake(t *testing.T, mode string) (*Provider, func() seen) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("TEALPRINT_FAKE_CLAUDE", mode)
	t.Setenv("FAKE_ARGS", path)
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-api03-must-not-leak")
	return &Provider{Command: os.Args[0]}, func() seen {
		var s seen
		raw, _ := os.ReadFile(path)
		json.Unmarshal(raw, &s)
		return s
	}
}

func TestOneCallStartsAConversation(t *testing.T) {
	p, read := fake(t, "json")
	dir := t.TempDir()
	conv := &llm.Conversation{Object: "b1", Label: "TealPrint · demo · 積木「問候」", Dir: dir}
	resp, err := p.Complete(context.Background(), llm.Config{Model: "", APIKey: "sk-ant-oat01-token"}, llm.Request{
		System: "你是規劃者", Schema: map[string]any{"type": "object"}, Conversation: conv,
		Messages: []llm.Message{{Role: "user", Text: "畫積木圖"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := read()
	if resp.Text != `{"ok":true}` || resp.Billing != llm.BillingSubscription || resp.Model != "claude-sonnet-5-5" || resp.Usage.InputTokens != 120 || resp.Usage.CacheRead != 7 {
		t.Fatalf("response: %+v", resp)
	}
	if session := flag(s.Args, "--session-id"); len(session) != 36 || resp.Session != session {
		t.Fatalf("session %q / %q", session, resp.Session)
	}
	for _, want := range [][2]string{{"--tools", ""}, {"--system-prompt", "你是規劃者"}, {"--json-schema", `{"type":"object"}`}, {"--name", conv.Label}, {"--output-format", "stream-json"}} {
		if flag(s.Args, want[0]) != want[1] {
			t.Errorf("%s = %q, want %q (args %q)", want[0], flag(s.Args, want[0]), want[1], s.Args)
		}
	}
	if slices.Contains(s.Args, "--model") || !slices.Contains(s.Args, "--strict-mcp-config") || slices.Contains(s.Args, "--allowedTools") {
		t.Errorf("args: %q", s.Args)
	}
	if s.Token != "sk-ant-oat01-token" || s.APIKey != "" {
		t.Errorf("environment: token %q api key %q", s.Token, s.APIKey)
	}
	if !strings.EqualFold(filepath.Clean(s.Cwd), filepath.Clean(dir)) || s.Prompt != "畫積木圖" {
		t.Errorf("cwd %q prompt %q", s.Cwd, s.Prompt)
	}
	if strings.Contains(string(resp.RawRequest), "sk-ant-oat01") {
		t.Error("the token is in the record")
	}

	// A one-off call keeps no session; the local login gets no token.
	if _, err := p.Complete(context.Background(), llm.Config{}, llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if s := read(); !slices.Contains(s.Args, "--no-session-persistence") || s.Token != "" {
		t.Errorf("one-off: %+v", s)
	}
}

// pieces is a tap that keeps the pieces it gets.
type pieces struct {
	mu   sync.Mutex
	got  []llm.Piece
	ends int
}

func (p *pieces) Begin(llm.Call) {}
func (p *pieces) Piece(x llm.Piece) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, x)
}
func (p *pieces) End(llm.Response, error) { p.ends++ }

// joined is the text of one kind, pieces put together.
func (p *pieces) joined(kind string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var b strings.Builder
	for _, x := range p.got {
		if x.Kind == kind {
			b.WriteString(x.Text)
		}
	}
	return b.String()
}

// The tail (spec 23): partial messages give the model's thinking and reply
// token by token, every line is there as it is, and the record keeps only
// the whole messages.
func TestTheTailGetsTheOutputTokenByToken(t *testing.T) {
	p, read := fake(t, "stream")
	tap := &pieces{}
	resp, err := p.Complete(llm.WithTap(context.Background(), tap), llm.Config{}, llm.Request{Messages: []llm.Message{{Role: "user", Text: "規劃"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(read().Args, "--include-partial-messages") {
		t.Error("partial messages were not asked for")
	}
	if resp.Text != `{"ok":true}` {
		t.Fatalf("the result changed: %q", resp.Text)
	}
	if got := tap.joined(llm.PieceThinking); got != "先看積木圖" {
		t.Errorf("thinking = %q", got)
	}
	if got := tap.joined(llm.PieceText); got != `{"ok":true}` {
		t.Errorf("reply = %q (the whole message must not come twice)", got)
	}
	raw := 0
	for _, x := range tap.got {
		if x.Raw != "" {
			raw++
		}
	}
	if raw != 10 { // system, 7 partial lines, the whole message, the result
		t.Errorf("raw lines = %d", raw)
	}
	if strings.Contains(string(resp.RawResponse), "stream_event") || !strings.Contains(string(resp.RawResponse), `"result"`) {
		t.Errorf("the record: %s", resp.RawResponse)
	}
}

func TestContinuingSendsOnlyTheNewTurn(t *testing.T) {
	p, read := fake(t, "json")
	conv := &llm.Conversation{Object: "b1", Session: "11111111-2222-4333-8444-555555555555", Resume: "- 新的施工標記：src/hello.js"}
	resp, err := p.Complete(context.Background(), llm.Config{}, llm.Request{Conversation: conv, Messages: []llm.Message{
		{Role: "user", Text: "舊的問題"}, {Role: "assistant", Text: "舊的回答"}, {Role: "user", Text: "新的問題"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	s := read()
	if flag(s.Args, "--resume") != conv.Session || slices.Contains(s.Args, "--session-id") || resp.Session != conv.Session {
		t.Fatalf("args %q session %q", s.Args, resp.Session)
	}
	if !strings.Contains(s.Prompt, "上次之後的變化") || !strings.Contains(s.Prompt, "src/hello.js") || !strings.Contains(s.Prompt, "新的問題") || strings.Contains(s.Prompt, "舊的問題") {
		t.Fatalf("prompt:\n%s", s.Prompt)
	}

	// A new conversation gets the earlier turns written out.
	conv.Session = ""
	if _, err := p.Complete(context.Background(), llm.Config{}, llm.Request{Conversation: conv, Messages: []llm.Message{
		{Role: "user", Text: "舊的問題"}, {Role: "assistant", Text: "舊的回答"}, {Role: "user", Text: "新的問題"},
	}}); err != nil {
		t.Fatal(err)
	}
	if s := read(); !strings.Contains(s.Prompt, "舊的問題") || !strings.Contains(s.Prompt, "你：舊的回答") {
		t.Fatalf("new conversation prompt:\n%s", s.Prompt)
	}
}

func TestToolsGoThroughTheCaller(t *testing.T) {
	p, read := fake(t, "tools")
	ctx := context.Background()
	req := llm.Request{
		Messages: []llm.Message{{Role: "user", Text: "看一下"}},
		Tools:    []llm.Tool{{Name: "read_file", Description: "讀檔", Schema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}}}},
	}
	var ran []string
	var used []llm.Usage
	for round := 0; ; round++ {
		if round > 5 {
			t.Fatal("too many rounds")
		}
		resp, err := p.Complete(ctx, llm.Config{}, req)
		if err != nil {
			t.Fatal(err)
		}
		used = append(used, resp.Usage)
		if len(resp.ToolCalls) == 0 {
			if resp.Text != "讀到：內容(a.txt),內容(b.txt),內容(c.txt)" {
				t.Fatalf("final: %+v", resp)
			}
			break
		}
		if round == 0 && (resp.Text != "我先讀檔。" || len(resp.ToolCalls) != 1) {
			t.Fatalf("first turn: %+v", resp)
		}
		if round == 1 && len(resp.ToolCalls) != 2 {
			t.Fatalf("second turn should batch two calls: %+v", resp.ToolCalls)
		}
		req.Messages = append(req.Messages, llm.Message{Role: "assistant", Text: resp.Text, ToolCalls: resp.ToolCalls})
		var results []llm.ToolResult
		for _, c := range resp.ToolCalls {
			var in struct{ Path string }
			json.Unmarshal(c.Input, &in)
			ran = append(ran, in.Path)
			results = append(results, llm.ToolResult{CallID: c.ID, Content: "內容(" + in.Path + ")"})
		}
		req.Messages = append(req.Messages, llm.Message{Role: "user", Results: results})
	}
	slices.Sort(ran)
	if strings.Join(ran, ",") != "a.txt,b.txt,c.txt" {
		t.Fatalf("ran %v", ran)
	}
	// Each step carries its own turn's tokens; the end the rest of the total, never twice.
	want := []llm.Usage{{InputTokens: 100, OutputTokens: 12, CacheRead: 50}, {InputTokens: 5, OutputTokens: 20}, {InputTokens: 3, OutputTokens: 8}}
	if !slices.Equal(used, want) {
		t.Fatalf("usage per step %+v, want %+v", used, want)
	}
	if s := read(); flag(s.Args, "--allowedTools") != "mcp__"+ToolServer {
		t.Fatalf("args %q", s.Args)
	}
	if len(p.runs) != 0 {
		t.Fatalf("runs left: %v", p.runs)
	}
}

func TestAbandonedRunEnds(t *testing.T) {
	p, _ := fake(t, "tools")
	p.Idle = 100 * time.Millisecond
	resp, err := p.Complete(context.Background(), llm.Config{}, llm.Request{
		Messages: []llm.Message{{Role: "user", Text: "看一下"}},
		Tools:    []llm.Tool{{Name: "read_file"}},
	})
	if err != nil || len(resp.ToolCalls) != 1 {
		t.Fatalf("%+v %v", resp, err)
	}
	time.Sleep(400 * time.Millisecond)
	p.mu.Lock()
	left := len(p.runs)
	p.mu.Unlock()
	if left != 0 {
		t.Fatal("an abandoned run is still waiting")
	}
}

func TestFailuresAreClassified(t *testing.T) {
	p, _ := fake(t, "fail")
	_, err := p.Complete(context.Background(), llm.Config{}, llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}})
	if llm.Code(err) != "rate_limited" {
		t.Fatalf("error %v code %q", err, llm.Code(err))
	}
}
