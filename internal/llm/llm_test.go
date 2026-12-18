package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tealprint/capabilities/secret/memory"
	"tealprint/internal/llm"
)

// echo is a fake provider that reports which model and key it was given.
type echo struct{ kind string }

func (e echo) Kind() string         { return e.kind }
func (e echo) DefaultModel() string { return e.kind + "-default" }
func (e echo) Complete(_ context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	return llm.Response{Text: cfg.Model + "|" + cfg.APIKey + "|" + req.Task, Model: cfg.Model}, nil
}

func ptr(s string) *string { return &s }

func TestRoutingKeysAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "llm.json")
	secrets := memory.New()
	g, err := llm.NewGateway(path, secrets, echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Complete(ctx, llm.Request{Task: llm.TaskPlan}); !errors.Is(err, llm.ErrNotConfigured) {
		t.Fatalf("no providers: err = %v", err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("sk-1")); err != nil {
		t.Fatal(err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "router", Kind: "openai-compatible", Model: "x/y"}, ptr("or-2")); err != nil {
		t.Fatal(err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "bad", Kind: "nope"}, nil); err == nil {
		t.Fatal("unknown kind accepted")
	}

	r, err := g.Complete(ctx, llm.Request{Task: llm.TaskPlan})
	if err != nil || r.Text != "anthropic-default|sk-1|plan" || r.Provider != "claude" {
		t.Fatalf("default route = (%+v, %v)", r, err)
	}
	if err := g.SetRoute(llm.TaskMemory, llm.Route{Provider: "router"}); err != nil {
		t.Fatal(err)
	}
	if r, _ := g.Complete(ctx, llm.Request{Task: llm.TaskMemory}); r.Text != "x/y|or-2|memory" {
		t.Fatalf("routed = %q", r.Text)
	}

	// Keys never appear in what clients see, or in the settings file.
	view, _ := json.Marshal(g.View())
	if strings.Contains(string(view), "sk-1") || strings.Contains(string(view), "or-2") {
		t.Fatalf("view leaks a key: %s", view)
	}
	if !strings.Contains(string(view), `"hasKey":true`) {
		t.Fatalf("view does not say the key is set: %s", view)
	}

	// Updating without a key keeps the stored key.
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic", Model: "claude-sonnet-5-5"}, nil); err != nil {
		t.Fatal(err)
	}
	if r, _ := g.Complete(ctx, llm.Request{Task: llm.TaskPlan}); r.Text != "claude-sonnet-5-5|sk-1|plan" {
		t.Fatalf("after model change = %q", r.Text)
	}

	reloaded, err := llm.NewGateway(path, secrets, echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := reloaded.Complete(ctx, llm.Request{Task: llm.TaskMemory}); r.Text != "x/y|or-2|memory" {
		t.Fatalf("settings not persisted: %q", r.Text)
	}

	if err := reloaded.DeleteProvider("router"); err != nil {
		t.Fatal(err)
	}
	if r, _ := reloaded.Complete(ctx, llm.Request{Task: llm.TaskMemory}); r.Provider != "claude" {
		t.Fatalf("route to deleted provider still used: %+v", r)
	}
	if secrets.Has("llm-router") {
		t.Fatal("deleted provider's key is still stored")
	}
}

func TestPresetsAndFailureCodes(t *testing.T) {
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UsePreset("anthropic/sonnet-5.5", nil); llm.Code(err) != "need_key" {
		t.Fatalf("preset without a key: %v", err)
	}
	if err := g.UsePreset("anthropic/sonnet-5.5", ptr("k1")); err != nil {
		t.Fatal(err)
	}
	if err := g.UsePreset("anthropic/opus-5.5", nil); err != nil { // the stored key is reused
		t.Fatal(err)
	}
	resp, err := g.Complete(context.Background(), llm.Request{Task: llm.TaskPlan})
	if err != nil || resp.Model != "claude-opus-5-5" {
		t.Fatalf("after preset: %+v %v", resp, err)
	}
	for _, s := range llm.Presets {
		found := false
		for _, svc := range llm.Services {
			found = found || svc.Name == s.Service
		}
		if !found || s.Model == "" {
			t.Errorf("preset %s is broken", s.ID)
		}
	}
	if c := llm.Code(llm.HTTPFailure(400, `{"message":"Your credit balance is too low to access the Anthropic API."}`)); c != "no_credit" {
		t.Errorf("credit 400 = %q", c)
	}
	if c := llm.Code(llm.HTTPFailure(401, "")); c != "bad_key" {
		t.Errorf("401 = %q", c)
	}
	if llm.HTTPFailure(400, "messages: bad") != nil {
		t.Error("an ordinary 400 was classified")
	}
}

// A provider added by hand ("claude") stands for the Anthropic service:
// choosing a ready-made model only changes its model, without asking for the
// key again or adding a second provider.
func TestPresetReusesHandAddedProvider(t *testing.T) {
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("k1")); err != nil {
		t.Fatal(err)
	}
	if err := g.UsePreset("anthropic/sonnet-5.5", nil); err != nil {
		t.Fatalf("the hand-added key was not reused: %v", err)
	}
	v := g.View()
	if len(v.Providers) != 1 || v.Default != "claude" || v.Providers[0].Model != "claude-sonnet-5-5" || v.Providers[0].Service != "anthropic" {
		t.Fatalf("after preset: %+v", v)
	}
	if resp, err := g.Complete(context.Background(), llm.Request{Task: llm.TaskPlan}); err != nil || resp.Model != "claude-sonnet-5-5" {
		t.Fatalf("plan after preset: %+v %v", resp, err)
	}
	// A provider without a key does not stand for the service.
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("")); err != nil {
		t.Fatal(err)
	}
	if err := g.UsePreset("anthropic/opus-5.5", nil); llm.Code(err) != "need_key" {
		t.Fatalf("preset without any key: %v", err)
	}
}

// A Claude subscription is used only through Claude Code: a pasted
// subscription token or the local Claude Code login sends every call there,
// with the model you chose (none chosen: Claude Code's own default, never one
// TealPrint picks); an API key goes back to the API.
func TestSubscriptionGoesThroughClaudeCode(t *testing.T) {
	ctx := context.Background()
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), echo{"anthropic"}, echo{"openai-compatible"}, echo{llm.KindClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic", Model: "claude-sonnet-5-5"}, ptr("sk-ant-oat01-abc")); err != nil {
		t.Fatal(err)
	}
	resp, err := g.Complete(ctx, llm.Request{Task: llm.TaskPlan})
	if err != nil || resp.Text != "claude-sonnet-5-5|sk-ant-oat01-abc|plan" {
		t.Fatalf("subscription call: %+v %v", resp, err)
	}
	v := g.View()
	if v.Providers[0].Auth != llm.AuthSubscription || !v.Providers[0].HasKey {
		t.Fatalf("view: %+v", v.Providers[0])
	}
	for _, k := range v.Kinds {
		if k == llm.KindClaudeCode {
			t.Fatal("Claude Code is listed as a kind of service")
		}
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "sk-ant-oat") {
		t.Fatal("the token is in the settings view")
	}
	// Changing the model keeps the subscription.
	if err := g.UsePreset("anthropic/opus-5.5", nil); err != nil {
		t.Fatal(err)
	}
	if resp, _ := g.Complete(ctx, llm.Request{Task: llm.TaskPlan}); resp.Text != "claude-opus-5-5|sk-ant-oat01-abc|plan" {
		t.Fatalf("after preset: %+v", resp)
	}
	// The local login needs no key; with no model chosen, Claude Code's own.
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic", Auth: llm.AuthClaudeLogin}, ptr("")); err != nil {
		t.Fatal(err)
	}
	if resp, err := g.Complete(ctx, llm.Request{Task: llm.TaskPlan}); err != nil || resp.Text != "||plan" {
		t.Fatalf("login call: %+v %v", resp, err)
	}
	if m := g.ClaudeCodeModel(llm.TaskBuild); m != "" {
		t.Fatalf("no model chosen, yet %q", m)
	}
	// The model chosen in the menu (a route) goes along, for every kind of work
	// (2026-11-22: it was dropped, and Claude Code ran its own default instead).
	for _, task := range []string{llm.TaskPlan, llm.TaskBuild, llm.TaskChat} {
		if err := g.SetRoute(task, llm.Route{Provider: "claude", Model: "claude-opus-5-5"}); err != nil {
			t.Fatal(err)
		}
		if resp, err := g.Complete(ctx, llm.Request{Task: task}); err != nil || resp.Text != "claude-opus-5-5||"+task {
			t.Fatalf("%s with a chosen model: %+v %v", task, resp, err)
		}
	}
	if m := g.ClaudeCodeModel(llm.TaskBuild); m != "claude-opus-5-5" {
		t.Fatalf("the Claude Code builder would get %q", m)
	}
	// A call that names its model (the session's) wins.
	if resp, _ := g.Complete(ctx, llm.Request{Task: llm.TaskBuild, Model: "claude-sonnet-5-5"}); resp.Text != "claude-sonnet-5-5||build" {
		t.Fatalf("the session's model: %+v", resp)
	}
	for _, task := range []string{llm.TaskPlan, llm.TaskBuild, llm.TaskChat} {
		g.SetRoute(task, llm.Route{})
	}
	// An API key goes back to the API.
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("sk-ant-api03-xyz")); err != nil {
		t.Fatal(err)
	}
	if resp, _ := g.Complete(ctx, llm.Request{Task: llm.TaskPlan}); resp.Text != "anthropic-default|sk-ant-api03-xyz|plan" {
		t.Fatalf("api call: %+v", resp)
	}
	// A subscription is only for the Anthropic service.
	if err := g.PutProvider(llm.ProviderSettings{Name: "router", Kind: "openai-compatible", Auth: llm.AuthClaudeLogin}, nil); err == nil {
		t.Fatal("a subscription was accepted for another service")
	}
}

// talker is a provider that streams its reply to the call's tap.
type talker struct{}

func (talker) Kind() string         { return "anthropic" }
func (talker) DefaultModel() string { return "m" }
func (talker) Complete(ctx context.Context, cfg llm.Config, req llm.Request) (llm.Response, error) {
	llm.TapOf(ctx).Piece(llm.Piece{Kind: llm.PieceText, Text: "o"})
	llm.TapOf(ctx).Piece(llm.Piece{Kind: llm.PieceText, Text: "k", Delta: true})
	return llm.Response{Text: "ok", Model: cfg.Model}, nil
}

// watch records what a tap sees; every fork records into the same list.
type watch struct {
	mu   *sync.Mutex
	got  *[]string
	name string
}

func (w watch) add(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	*w.got = append(*w.got, w.name+" "+s)
}
func (w watch) Fork() llm.Tap { return watch{w.mu, w.got, "fork"} }
func (w watch) Begin(c llm.Call) {
	w.add("begin " + c.Task + " " + c.Provider + " " + c.Model + " [" + c.Sent + "]")
}
func (w watch) Piece(p llm.Piece)             { w.add("piece " + p.Kind + " " + p.Text) }
func (w watch) End(r llm.Response, err error) { w.add("end " + r.Text + " " + fmt.Sprint(err)) }

// The tail (spec 23): every call is begun and ended on its own fork of the
// context's tap, with what is sent this time; the service's pieces go there.
func TestEveryCallGoesToTheTail(t *testing.T) {
	g, err := llm.NewGateway(filepath.Join(t.TempDir(), "llm.json"), memory.New(), talker{})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("sk-secret")); err != nil {
		t.Fatal(err)
	}
	var got []string
	ctx := llm.WithTap(context.Background(), watch{&sync.Mutex{}, &got, "base"})
	if _, err := g.Complete(ctx, llm.Request{Task: llm.TaskPlan, System: "規則", Messages: []llm.Message{{Role: "user", Text: "加暴擊"}}}); err != nil {
		t.Fatal(err)
	}
	// A later turn sends only what came after the model's turn.
	if _, err := g.Complete(ctx, llm.Request{Task: llm.TaskBuild, System: "規則", Messages: []llm.Message{
		{Role: "user", Text: "加暴擊"},
		{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file"}}},
		{Role: "user", Results: []llm.ToolResult{{CallID: "c1", Content: "package a", IsError: true}}},
	}}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"fork begin plan claude m [［系統提示］\n規則\n\n加暴擊]",
		"fork piece text o",
		"fork piece text k",
		"fork end ok <nil>",
		"fork begin build claude m [［工具結果 read_file（錯誤）］\npackage a]",
		"fork piece text o",
		"fork piece text k",
		"fork end ok <nil>",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("tail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(strings.Join(got, ""), "sk-secret") {
		t.Fatal("the key reached the tail")
	}
}

func TestChatFollowsPlanAndCombos(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "llm.json")
	g, err := llm.NewGateway(path, memory.New(), echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	g.PutProvider(llm.ProviderSettings{Name: "claude", Kind: "anthropic"}, ptr("sk-1"))
	g.PutProvider(llm.ProviderSettings{Name: "router", Kind: "openai-compatible", Model: "x/y"}, ptr("or-2"))

	// Talking goes where planning goes until it has a route of its own.
	g.SetRoute(llm.TaskPlan, llm.Route{Provider: "router", Model: "p/q"})
	if r, _ := g.Complete(ctx, llm.Request{Task: llm.TaskChat}); r.Text != "p/q|or-2|chat" {
		t.Fatalf("chat without a route = %q", r.Text)
	}
	g.SetRoute(llm.TaskChat, llm.Route{Provider: "claude", Model: "c-1"})
	if r, _ := g.Complete(ctx, llm.Request{Task: llm.TaskChat}); r.Text != "c-1|sk-1|chat" {
		t.Fatalf("chat with its route = %q", r.Text)
	}

	// A combo keeps the routes and puts them back at once, across a restart.
	if err := g.SaveCombo("省錢"); err != nil {
		t.Fatal(err)
	}
	g.SetRoute(llm.TaskPlan, llm.Route{})
	g.SetRoute(llm.TaskChat, llm.Route{})
	reloaded, err := llm.NewGateway(path, memory.New(), echo{"anthropic"}, echo{"openai-compatible"})
	if err != nil {
		t.Fatal(err)
	}
	if err := reloaded.UseCombo("省錢"); err != nil {
		t.Fatal(err)
	}
	v := reloaded.View()
	if v.Routes[llm.TaskPlan].Model != "p/q" || v.Routes[llm.TaskChat].Model != "c-1" || len(v.Combos["省錢"]) != 2 {
		t.Fatalf("combo put back = %+v", v)
	}
	if err := reloaded.UseCombo("沒有"); err == nil {
		t.Fatal("an unknown combo was used")
	}
	reloaded.DeleteCombo("省錢")
	if len(reloaded.View().Combos) != 0 {
		t.Fatal("combo not deleted")
	}
}
