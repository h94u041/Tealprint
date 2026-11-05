package geminicli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"tealprint/internal/llm"
)

// The test binary stands in for the gemini command when TEALPRINT_FAKE_GEMINI is set.
func TestMain(m *testing.M) {
	if os.Getenv("TEALPRINT_FAKE_GEMINI") != "" {
		in, _ := io.ReadAll(os.Stdin)
		os.WriteFile(os.Getenv("FAKE_SEEN"), []byte(strings.Join(os.Args[1:], " ")+"\n---\n"+string(in)), 0o644)
		fmt.Println(`Loaded cached credentials.`)
		fmt.Println(`{"response": "好的：` + "```json\\n{\\\"ok\\\": true}\\n```" + `", "stats": {"models": {"gemini-2.5-pro": {"tokens": {"prompt": 1200, "candidates": 30, "cached": 200, "thoughts": 10, "total": 1240}}}}}`)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCompleteAsksTheCLIAndReadsTokens(t *testing.T) {
	exe, _ := os.Executable()
	seen := t.TempDir() + "/seen.txt"
	t.Setenv("TEALPRINT_FAKE_GEMINI", "1")
	t.Setenv("FAKE_SEEN", seen)
	p := &Provider{Command: exe}
	resp, err := p.Complete(context.Background(), llm.Config{Model: "gemini-2.5-pro"}, llm.Request{
		System:   "你是規劃者",
		Messages: []llm.Message{{Role: "user", Text: "整理需求"}},
		Schema:   map[string]any{"type": "object"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"ok": true}` {
		t.Fatalf("text %q", resp.Text)
	}
	if resp.Model != "gemini-2.5-pro" || resp.Usage != (llm.Usage{InputTokens: 1000, OutputTokens: 40, CacheRead: 200}) || resp.Billing != llm.BillingSubscription {
		t.Fatalf("resp %+v", resp)
	}
	got, _ := os.ReadFile(seen)
	for _, want := range []string{"--output-format json", "-m gemini-2.5-pro", "你是規劃者", "整理需求", "JSON schema"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the CLI did not get %q:\n%s", want, got)
		}
	}
}

func TestToolsAreRefused(t *testing.T) {
	_, err := (&Provider{Command: "unused"}).Complete(context.Background(), llm.Config{}, llm.Request{Tools: []llm.Tool{{Name: "read_file"}}})
	if !errors.Is(err, ErrNoTools) {
		t.Fatalf("err %v", err)
	}
}

func TestErrorsAreRead(t *testing.T) {
	if _, err := Parse([]byte(`{"error": {"type": "auth", "message": "Please login"}}`)); err == nil || !strings.Contains(err.Error(), "Please login") {
		t.Fatalf("err %v", err)
	}
	if _, err := Parse([]byte(`nothing`)); err == nil {
		t.Fatal("no JSON should fail")
	}
}
