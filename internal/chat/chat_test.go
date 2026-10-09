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
	"tealprint/internal/ids"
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
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "description": "回合制戰鬥", "status": "constructed"}}),
		mk(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		{Type: engine.CreateEdge, Payload: edge},
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"blocks": []string{"combat"}, "op": "modify", "path": "src/combat/turn.go", "label": "回合改成一次一個"})
	en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorAgent, Payload: raw}})

	m := &model{turns: []llm.Response{
		{ToolCalls: []llm.ToolCall{call("1", "read_file", map[string]any{"path": "src/combat/turn.go"}), call("2", "read_file", map[string]any{"path": "../secret.txt"}), call("3", "list_files", map[string]any{"path": ".git"})}},
		{ToolCalls: []llm.ToolCall{call("4", "search", map[string]any{"text": "func turn"}), call("5", "propose", map[string]any{"request": "讓先手由速度決定", "build": false})}},
		{Text: "Turn 現在固定回傳 1；我提議了先手由速度決定，按「送出」就會規劃。"},
	}}
	env := chat.Env{Engine: en, Objects: st, Root: root, LLM: m}
	if err := chat.Say(ctx, env, "combat", "戰鬥的先手怎麼決定？"); err != nil {
		t.Fatal(err)
	}

	// The block and its marks went with the turn.
	if s := m.reqs[0].System; !strings.Contains(s, "積木「戰鬥」") || !strings.Contains(s, "回合改成一次一個") || !strings.Contains(s, "src/combat") {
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
