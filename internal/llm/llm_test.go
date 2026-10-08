package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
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
