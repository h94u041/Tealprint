package convo_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/blocks"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/convo"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// keeper is a fake service that keeps conversations (as Claude Code does):
// it starts a session when none is given and remembers what it was sent.
type keeper struct {
	sent []llm.Request
	n    int
}

func (k *keeper) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	k.sent = append(k.sent, req)
	session := req.Conversation.Session
	if session == "" {
		k.n++
		session = "session-" + string(rune('0'+k.n))
	}
	return llm.Response{Text: "回答：" + req.Messages[len(req.Messages)-1].Text, Session: session, Billing: llm.BillingSubscription}, nil
}

// api is a service that keeps no conversation.
type api struct{ sent []llm.Request }

func (a *api) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	a.sent = append(a.sent, req)
	return llm.Response{Text: "ok"}, nil
}

func TestConversationsByObject(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	en := engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
	exec := func(cmds ...map[string]any) {
		t.Helper()
		var cs []engine.Command
		for _, c := range cmds {
			typ := engine.CreateNode
			if _, edge := c["from"]; edge {
				typ = engine.CreateEdge
			}
			raw, _ := json.Marshal(c)
			cs = append(cs, engine.Command{Type: typ, Payload: raw})
		}
		if _, err := en.Execute(ctx, events.ActorUser, cs); err != nil {
			t.Fatal(err)
		}
	}
	exec(
		map[string]any{"id": "cs1", "type": "ChangeSet", "attrs": map[string]any{"goal": "加入問候", "status": "confirmed",
			"items": []any{map[string]any{"block": "greet"}}, "doneWhen": []any{"印出你好"}, "result": map[string]any{"summary": "新增 src/hello.js"}}},
		map[string]any{"id": "cs2", "type": "ChangeSet", "attrs": map[string]any{"goal": "還沒確認的", "status": "built",
			"items": []any{map[string]any{"block": "greet"}}}},
	)
	mark := func(path string) {
		raw, _ := json.Marshal(map[string]any{"changeSet": "cs1", "op": "add", "path": path})
		en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorAgent, Payload: raw}})
	}
	mark("src/hello.js")

	svc := &keeper{}
	k := convo.Keeper{Engine: en, Root: "C:/demo", Project: "demo", Picture: func(context.Context) blocks.Picture {
		return blocks.Picture{Blocks: []blocks.Block{
			{ID: "greet", Name: "問候", Files: []string{"src/hello.js", "src/name.js"}},
			{ID: "files", Name: "專案檔案"},
		}}
	}}
	model := k.Wrap(svc)
	say := func(object, text string) llm.Response {
		t.Helper()
		var conv *llm.Conversation
		if object != "" {
			conv = &llm.Conversation{Object: object}
		}
		resp, err := model.Complete(ctx, llm.Request{Conversation: conv, Messages: []llm.Message{{Role: "user", Text: text}}})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// A block's first turn: a new conversation named for it, bringing its
	// marks and its confirmed constructions (not the unconfirmed one).
	say("greet", "這個積木做什麼？")
	first := svc.sent[0].Conversation
	if first.Session != "" || first.Label != "TealPrint · demo · 積木「問候」" || first.Dir != "C:/demo" || first.Object != "greet" {
		t.Fatalf("first turn: %+v", first)
	}
	for _, want := range []string{"src/hello.js", "已確認的施工", "加入問候", "印出你好", "新增 src/hello.js"} {
		if !strings.Contains(first.Resume, want) {
			t.Errorf("brought is missing %q:\n%s", want, first.Resume)
		}
	}
	if strings.Contains(first.Resume, "還沒確認的") {
		t.Error("an unconfirmed construction was brought")
	}

	// The next turn continues it and brings only what is new.
	mark("src/name.js")
	say("greet", "可以帶名字嗎？")
	second := svc.sent[1].Conversation
	if second.Session != "session-1" || !strings.Contains(second.Resume, "src/name.js") || strings.Contains(second.Resume, "src/hello.js") || strings.Contains(second.Resume, "加入問候") {
		t.Fatalf("second turn: %+v", second)
	}

	// Another block is another conversation.
	say("files", "這裡有什麼？")
	if c := svc.sent[2].Conversation; c.Session != "" || c.Object != "files" {
		t.Fatalf("another block: %+v", c)
	}

	// The project's conversation brings what the block conversations said.
	say("", "整理積木圖")
	proj := svc.sent[3].Conversation
	if proj.Label != "TealPrint · demo · 專案" || proj.Session != "" {
		t.Fatalf("project: %+v", proj)
	}
	for _, want := range []string{"積木「問候」", "可以帶名字嗎？", "積木「專案檔案」"} {
		if !strings.Contains(proj.Resume, want) {
			t.Errorf("project brought is missing %q:\n%s", want, proj.Resume)
		}
	}
	say("", "再看一次")
	if c := svc.sent[4].Conversation; c.Session != "session-3" || c.Resume != "" {
		t.Fatalf("project again, nothing new: %+v", c)
	}
	say("greet", "好")
	say("", "還有嗎")
	if c := svc.sent[6].Conversation; !strings.Contains(c.Resume, "好") || strings.Contains(c.Resume, "可以帶名字嗎？") {
		t.Fatalf("project brings only the new block turns: %q", c.Resume)
	}

	// Every turn is on the record, with its session.
	turns, err := convo.Turns(ctx, en.Log(), "greet", false)
	if err != nil || len(turns) != 3 || turns[0].Sent != "這個積木做什麼？" || turns[0].Reply != "回答：這個積木做什麼？" || turns[2].Session != "session-1" {
		t.Fatalf("record: %+v %v", turns, err)
	}

	// A tool round in the same run sends and brings nothing new, and is kept.
	model.Complete(ctx, llm.Request{Conversation: &llm.Conversation{Object: "greet"}, Messages: []llm.Message{
		{Role: "user", Text: "讀檔"}, {Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file"}}},
		{Role: "user", Results: []llm.ToolResult{{CallID: "c1", Content: "x"}}},
	}})
	if c := svc.sent[len(svc.sent)-1].Conversation; c.Resume != "" {
		t.Fatalf("a tool round brought: %q", c.Resume)
	}

	// For fixes the object (a construction's).
	k.For("files", svc).Complete(ctx, llm.Request{Conversation: &llm.Conversation{Object: "greet"}, Messages: []llm.Message{{Role: "user", Text: "施工"}}})
	if c := svc.sent[len(svc.sent)-1].Conversation; c.Object != "files" || c.Session != "session-2" {
		t.Fatalf("fixed object: %+v", c)
	}

	// A service that keeps no conversation leaves no record.
	before, _ := convo.Turns(ctx, en.Log(), "", true)
	k.Wrap(&api{}).Complete(ctx, llm.Request{Messages: []llm.Message{{Role: "user", Text: "hi"}}})
	if after, _ := convo.Turns(ctx, en.Log(), "", true); len(after) != len(before) {
		t.Fatal("an API call was recorded as a conversation")
	}
}

// big is a keeper whose conversations have grown past the budget.
type big struct{ keeper }

func (b *big) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	resp, err := b.keeper.Complete(ctx, req)
	resp.Usage = llm.Usage{InputTokens: 10, CacheRead: convo.ContextBudget}
	return resp, err
}

func TestConversationTooLargeStartsAgain(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	en := engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
	svc := &big{}
	model := convo.Keeper{Engine: en, Root: "C:/demo", Project: "demo"}.Wrap(svc)
	say := func(object, text string) {
		t.Helper()
		var conv *llm.Conversation
		if object != "" {
			conv = &llm.Conversation{Object: object}
		}
		if _, err := model.Complete(ctx, llm.Request{Conversation: conv, Messages: []llm.Message{{Role: "user", Text: text}}}); err != nil {
			t.Fatal(err)
		}
	}
	say("", "先做登入")
	say("", "再做登出")
	c := svc.sent[1].Conversation
	if c.Session != "" || !strings.Contains(c.Resume, "前一段對話太長") || !strings.Contains(c.Resume, "先做登入") {
		t.Fatalf("over the budget, a new conversation told the last turns: %+v", c)
	}

	// A construction has a conversation of its own, and the project's does
	// not bring what was said in it.
	say(build.ConstructionObject("cs1"), "施工中的話")
	if c := svc.sent[2].Conversation; c.Session != "" || !strings.HasPrefix(c.Label, "TealPrint · demo · 施工") {
		t.Fatalf("construction: %+v", c)
	}
	say("", "還有嗎")
	if c := svc.sent[3].Conversation; strings.Contains(c.Resume, "施工中的話") {
		t.Fatalf("the project brought a construction's turns:\n%s", c.Resume)
	}
}
