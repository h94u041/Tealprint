package params_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/params"
)

func TestFindReadWrite(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	code := "export const theme = {\r\n  primary: \"#2de2e6\",\r\n  accent: \"#ffd166\",\r\n};\r\nexport const gravity = 9.8;\r\n"
	os.WriteFile(filepath.Join(root, "src", "config.ts"), []byte(code), 0o644)

	tpl, err := params.TemplateFrom(`  primary: "#2de2e6",`, "#2de2e6")
	if err != nil || tpl != `primary: "{{value}}",` {
		t.Fatalf("template = %q %v", tpl, err)
	}
	color := params.Spec{Kind: params.Color, Path: "src/config.ts", Template: tpl}
	if v, err := params.Read(root, color); err != nil || v != "#2de2e6" {
		t.Fatalf("read = %q %v", v, err)
	}
	before, after, err := params.Write(root, color, "#ff5c7a")
	if err != nil || before != code || !strings.Contains(after, "  primary: \"#ff5c7a\",\r\n  accent") {
		t.Fatalf("write = %q %v", after, err)
	}
	if v, _ := params.Read(root, color); v != "#ff5c7a" {
		t.Errorf("after write = %q", v)
	}

	g, _ := params.TemplateFrom("export const gravity = 9.8;", "9.8")
	min, max := 0.0, 50.0
	gravity := params.Spec{Kind: params.Number, Path: "src/config.ts", Template: g, Min: &min, Max: &max}
	if v, err := params.Read(root, gravity); err != nil || v != "9.8" {
		t.Fatalf("gravity = %q %v", v, err)
	}
	for value, ok := range map[string]bool{"12.5": true, "-1": false, "60": false, "abc": false} {
		if _, err := params.Check(gravity, value, "9.8"); (err == nil) != ok {
			t.Errorf("check gravity %q = %v", value, err)
		}
	}

	// Ambiguous or lost templates are errors, never a guess.
	ambiguous := params.Spec{Kind: params.Color, Path: "src/config.ts", Template: `{{value}}`}
	if _, err := params.Read(root, ambiguous); err == nil {
		t.Error("a template that matches every line was accepted")
	}
	lost := params.Spec{Kind: params.Number, Path: "src/config.ts", Template: "export const speed = {{value}};"}
	if _, err := params.Read(root, lost); !errors.Is(err, params.ErrNotFound) {
		t.Errorf("lost = %v", err)
	}
	outside := params.Spec{Kind: params.Number, Path: "../x.ts", Template: "a = {{value}}"}
	if _, err := params.Read(root, outside); err == nil {
		t.Error("a file outside the project was read")
	}
	if _, err := params.TemplateFrom("x = 1 + 1", "1"); err == nil {
		t.Error("a value that appears twice in the line was accepted")
	}
}

func TestCheckKinds(t *testing.T) {
	cases := []struct {
		spec       params.Spec
		value, cur string
		want       string
		ok         bool
	}{
		{params.Spec{Kind: params.Color}, "#abc", "#000", "#abc", true},
		{params.Spec{Kind: params.Color}, "red", "#000", "", false},
		{params.Spec{Kind: params.Integer}, "3", "1", "3", true},
		{params.Spec{Kind: params.Integer}, "3.5", "1", "", false},
		{params.Spec{Kind: params.Boolean}, "true", "False", "True", true},
		{params.Spec{Kind: params.Boolean}, "false", "true", "false", true},
		{params.Spec{Kind: params.Choice, Options: []string{"easy", "hard"}}, "hard", "easy", "hard", true},
		{params.Spec{Kind: params.Choice, Options: []string{"easy", "hard"}}, "mid", "easy", "", false},
		{params.Spec{Kind: params.Text}, "Hello", "Hi", "Hello", true},
		{params.Spec{Kind: params.Text}, `a"b`, "Hi", "", false},
	}
	for _, c := range cases {
		got, err := params.Check(c.spec, c.value, c.cur)
		if (err == nil) != c.ok || (c.ok && got != c.want) {
			t.Errorf("%s %q = %q %v", c.spec.Kind, c.value, got, err)
		}
	}
}
