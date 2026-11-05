package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/chat"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// model plays a turn: read a file, try to leave the project, propose, answer.
type model struct {
	mu    sync.Mutex
	turns []llm.Response
	reqs  []llm.Request
}

func (m *model) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, req)
	r := m.turns[0]
	m.turns = m.turns[1:]
	return r, nil
}

func call(id, name string, input any) llm.ToolCall {
	raw, _ := json.Marshal(input)
	return llm.ToolCall{ID: id, Name: name, Input: raw}
}

// 積木對話 (E9): the block's marks go with the turn; the model reads the
// project (only inside it), and a proposal waits until you send it.
func TestBlockConversation(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "src", "combat"), 0o755)
	os.MkdirAll(filepath.Join(root, ".git"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "combat", "turn.go"), []byte("package combat\n\nfunc Turn() int { return 1 }\n"), 0o644)

	m := &model{turns: []llm.Response{
		{ToolCalls: []llm.ToolCall{call("1", "read_file", map[string]any{"path": "src/combat/turn.go"}), call("2", "read_file", map[string]any{"path": "../secret.txt"}), call("3", "list_files", map[string]any{"path": ".git"})}},
		{ToolCalls: []llm.ToolCall{call("4", "search", map[string]any{"text": "func turn"}), call("5", "propose", map[string]any{"request": "讓先手由速度決定", "build": false})}},
		{Text: "Turn 現在固定回傳 1；我提議了先手由速度決定，按「送出」就會規劃。"},
	}}
	env := chat.Env{Engine: en, Objects: st, Root: root, LLM: m, About: func(_ context.Context, id string) string {
		if id != "combat" {
			return ""
		}
		return "\n\n## 這個對話的對象：積木「戰鬥」\n回合改成一次一個"
	}}
	if err := chat.Say(context.Background(), chat.Env{Engine: en, Objects: st, Root: root, LLM: m, About: func(context.Context, string) string { return "" }}, "nope", "x"); err == nil {
		t.Fatal("a block that is not in the picture")
	}
	if err := chat.Say(ctx, env, "combat", "戰鬥的先手怎麼決定？"); err != nil {
		t.Fatal(err)
	}

	// The block and its marks went with the turn.
	if s := m.reqs[0].System; !strings.Contains(s, "積木「戰鬥」") || !strings.Contains(s, "回合改成一次一個") {
		t.Fatalf("system:\n%s", s)
	}
	// It read the file; leaving the project and .git were refused.
	res := m.reqs[1].Messages[len(m.reqs[1].Messages)-1].Results
	if !strings.Contains(res[0].Content, "func Turn()") || !res[1].IsError || !res[2].IsError {
		t.Fatalf("tool results: %+v", res)
	}
	res = m.reqs[2].Messages[len(m.reqs[2].Messages)-1].Results
	if !strings.Contains(res[0].Content, "turn.go:3") || res[1].IsError {
		t.Fatalf("search/propose: %+v", res)
	}

	hist, err := chat.History(ctx, en.Log(), "combat")
	if err != nil {
		t.Fatal(err)
	}
	roles := []string{}
	for _, h := range hist {
		roles = append(roles, h.Role)
	}
	if strings.Join(roles, ",") != "user,proposal,assistant" {
		t.Fatalf("roles = %v", roles)
	}
	proposal := hist[1]
	if proposal.Text != "讓先手由速度決定" || proposal.Request != "" {
		t.Fatalf("proposal = %+v", proposal)
	}

	// You send it: it links the request, and it cannot be sent twice.
	if _, err := chat.Proposal(ctx, en.Log(), "combat", proposal.Seq); err != nil {
		t.Fatal(err)
	}
	chat.Record(ctx, en, "combat", chat.Message{Role: chat.RoleSent, Proposal: proposal.Seq, Request: "req-1"})
	if _, err := chat.Proposal(ctx, en.Log(), "combat", proposal.Seq); err == nil {
		t.Fatal("a sent proposal could be sent again")
	}
	hist, _ = chat.History(ctx, en.Log(), "combat")
	if hist[1].Request != "req-1" {
		t.Fatalf("the proposal does not show its request: %+v", hist[1])
	}

	// The next turn carries the conversation so far.
	m.turns = []llm.Response{{Text: "好"}}
	if err := chat.Say(ctx, env, "combat", "謝謝"); err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, msg := range m.reqs[3].Messages {
		said = append(said, msg.Role+":"+msg.Text)
	}
	if got := strings.Join(said, "|"); !strings.Contains(got, "戰鬥的先手怎麼決定") || !strings.Contains(got, "我提議了一個需求：讓先手由速度決定") || !strings.HasSuffix(got, "user:謝謝") {
		t.Fatalf("history sent: %s", got)
	}
}

// 驗證對話 (spec 28): the verification, its construction and the blocks it
// checks go with the turn; a proposal starts from it, not locked to a block.
func TestVerificationConversation(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(typ string, payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: typ, Payload: raw}
	}
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		mk(engine.CreateNode, map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{"goal": "做出魔術方塊", "status": "built",
			"doneWhen": []string{"六面同色時顯示完成"}, "result": map[string]any{"summary": "用 three.js 畫出方塊"}}}),
		mk(engine.CreateNode, map[string]any{"id": "v", "type": "Verification", "attrs": map[string]any{"title": "打開遊戲", "kind": "service",
			"command": "npx vite", "open": "http://localhost:5173", "where": "瀏覽器裡的方塊", "principle": "每一面是一組 mesh", "changeSet": "cs", "blocks": []string{"cube", "gone"}}}),
		mk(engine.CreateEdge, map[string]any{"type": "verifies", "from": "v", "to": "cs"}),
	}); err != nil {
		t.Fatal(err)
	}
	m := &model{turns: []llm.Response{{Text: "它用 vite 啟動，方塊的每一面是一組 mesh。"}}}
	env := chat.Env{Engine: en, Objects: st, Root: t.TempDir(), LLM: m, About: func(context.Context, string) string {
		return "\n\n## 這個對話的對象：積木「方塊旋轉」\n"
	}, Extra: "## 這個驗證最近一次執行\n- 狀態：failed"}
	if err := chat.Say(ctx, env, "v", "載入實現原理"); err != nil {
		t.Fatal(err)
	}
	sys := m.reqs[0].System
	for _, want := range []string{"驗證對話", "驗證「打開遊戲」", "npx vite", "http://localhost:5173", "每一面是一組 mesh", "做出魔術方塊",
		"六面同色時顯示完成", "用 three.js 畫出方塊", "它檢查的積木：積木「方塊旋轉」", "最近一次執行"} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, sys)
		}
	}
	for _, tool := range m.reqs[0].Tools {
		if tool.Name == "propose" && !strings.Contains(tool.Description, "以這個驗證為起點") {
			t.Errorf("propose = %q", tool.Description)
		}
	}
	hist, _ := chat.History(ctx, en.Log(), "v")
	if len(hist) != 2 || hist[1].Role != chat.RoleAssistant {
		t.Fatalf("history = %+v", hist)
	}
}
