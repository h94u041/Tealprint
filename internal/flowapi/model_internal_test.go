package flowapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The refused model is said to come from where it came from: Claude Code's own
// settings, or TealPrint's model menu.
func TestModelLinesSayWhereTheModelCameFrom(t *testing.T) {
	cfg := t.TempDir()
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"model": "fable", "env": {"SOME_TOKEN": "never-shown"}}`), 0o644)
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	said := func(model string) string {
		return strings.Join(modelLines("Claude Code（success）：There's an issue with the selected model ("+model+"). It may not exist or you may not have access to it."), "\n")
	}
	if s := said("fable"); !strings.Contains(s, "Claude Code 自己的設定") || !strings.Contains(s, filepath.Join(cfg, "settings.json")) || strings.Contains(s, "never-shown") {
		t.Errorf("from Claude Code's settings: %q", s)
	}
	if s := said("claude-opus-5-5"); !strings.Contains(s, "「claude-opus-5-5」是 TealPrint 模型選單") || strings.Contains(s, "settings.json") {
		t.Errorf("from the menu: %q", s)
	}
	if c := llmCause("", "Claude Code（success）：There's an issue with the selected model (claude-opus-5-5)."); !strings.Contains(c, "模型「claude-opus-5-5」") {
		t.Errorf("cause: %q", c)
	}
}
