package aiconfig

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/diagnose"
	"tealprint/internal/llm"
)

func findingOf(fs []diagnose.Finding, check string) (diagnose.Finding, bool) {
	for _, f := range fs {
		if f.Check == check {
			return f, true
		}
	}
	return diagnose.Finding{}, false
}

func TestCheckAI(t *testing.T) {
	// No real program runs and nothing is sent anywhere.
	t.Setenv("TEALPRINT_CLAUDE", filepath.Join(t.TempDir(), "no-claude.exe"))
	var asked []string
	reach = func(_ context.Context, host string) string {
		asked = append(asked, host)
		if host == "api.openai.com" {
			return "timeout"
		}
		return ""
	}
	defer func() { reach = diagnose.Reach }()
	ctx := context.Background()
	claude := llm.ProviderView{ProviderSettings: llm.ProviderSettings{Name: "claude-code", Kind: llm.KindClaudeCode, Auth: llm.AuthClaudeLogin}}
	openai := llm.ProviderView{ProviderSettings: llm.ProviderSettings{Name: "openai", Kind: "openai"}}

	t.Run("nothing chosen", func(t *testing.T) {
		fs := checkAI(ctx, llm.View{}, nil)
		if f, ok := findingOf(fs, "ai.default"); !ok || f.Status != diagnose.Bad || len(f.Fixes) != 1 || f.Fixes[0].Kind != diagnose.FixGo {
			t.Fatalf("%+v", fs)
		}
	})

	t.Run("claude not signed in", func(t *testing.T) {
		// What happened on 2026-11-11: Claude Code was installed and not signed in.
		v := llm.View{Providers: []llm.ProviderView{claude}, Default: "claude-code"}
		fs := checkAI(ctx, v, []Login{{Name: "claude", Installed: true, LoggedIn: false, Error: "Not logged in"}})
		f, ok := findingOf(fs, "ai.login.claude")
		if !ok || f.Status != diagnose.Bad || !strings.Contains(f.Cause, "和 API key 無關") {
			t.Fatalf("%+v", fs)
		}
		if len(f.Fixes) != 1 || f.Fixes[0].Kind != diagnose.FixLogin || f.Fixes[0].Args["name"] != "claude" {
			t.Fatalf("fix = %+v", f.Fixes)
		}
		if _, ok := findingOf(fs, "ai.reach.api.anthropic.com"); !ok {
			t.Fatalf("host not tried: %+v", fs)
		}
	})

	t.Run("claude not installed", func(t *testing.T) {
		v := llm.View{Providers: []llm.ProviderView{claude}, Default: "claude-code"}
		fs := checkAI(ctx, v, []Login{{Name: "claude", Install: "npm install -g @anthropic-ai/claude-code"}})
		f, ok := findingOf(fs, "ai.installed.claude")
		if !ok || f.Status != diagnose.Bad || f.Fixes[0].Kind != diagnose.FixCopy || f.Fixes[0].Args["text"] == "" {
			t.Fatalf("%+v", fs)
		}
		if _, ok := findingOf(fs, "ai.login.claude"); ok {
			t.Fatal("login checked for a program that is not there")
		}
	})

	t.Run("signed in, a route to a key service that cannot be reached", func(t *testing.T) {
		asked = nil
		v := llm.View{Providers: []llm.ProviderView{claude, openai}, Default: "claude-code", Tasks: []string{"plan", "build"},
			Routes: map[string]llm.Route{"plan": {Provider: "openai"}, "build": {Provider: "claude-code"}}}
		fs := checkAI(ctx, v, []Login{{Name: "claude", Installed: true, LoggedIn: true}})
		if f, _ := findingOf(fs, "ai.login.claude"); f.Status != diagnose.OK {
			t.Fatalf("login = %+v", f)
		}
		if f, _ := findingOf(fs, "ai.key.openai"); f.Status != diagnose.Bad {
			t.Fatalf("missing key = %+v", f)
		}
		if f, _ := findingOf(fs, "ai.reach.api.openai.com"); f.Status != diagnose.Bad || !strings.Contains(f.Cause, "逾時") {
			t.Fatalf("reach = %+v", f)
		}
		if len(asked) != 2 {
			t.Fatalf("hosts asked = %v (each once)", asked)
		}
	})
}
