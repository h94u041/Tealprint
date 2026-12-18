package diagnose

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func checks(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Check)
	}
	return out
}

func everywhere(string) bool { return true }

func TestSyntaxEnvPrefix(t *testing.T) {
	// What the planner wrote for twitchfuture: sh's way, which cmd runs as a program named CHATBOSS_DEV=1.
	fs, fixed := Syntax("CHATBOSS_DEV=1 go run ./cmd/server", true, everywhere)
	if !slices.Contains(checks(fs), "cmd.env") {
		t.Fatalf("checks = %v, want cmd.env", checks(fs))
	}
	if want := `set "CHATBOSS_DEV=1" && go run ./cmd/server`; fixed != want {
		t.Fatalf("fixed = %q, want %q", fixed, want)
	}
	if fs[0].Status != Bad || !strings.Contains(fs[0].Cause, "CHATBOSS_DEV=1") {
		t.Fatalf("finding = %+v", fs[0])
	}
	// The fixed command is fine.
	fs, again := Syntax(fixed, true, everywhere)
	if len(fs) != 0 || again != "" {
		t.Fatalf("fixed command still has %v / %q", checks(fs), again)
	}
}

func TestSyntaxManyAndKeepsJoints(t *testing.T) {
	fs, fixed := Syntax(`A=1 B="two words" npm run dev && echo $HOME || ./serve 'x'`, true, everywhere)
	got := checks(fs)
	for _, want := range []string{"cmd.env", "cmd.dollar", "cmd.quote", "cmd.dot"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	want := `set "A=1" && set "B=two words" && npm run dev && echo %HOME% || .\serve "x"`
	if fixed != want {
		t.Fatalf("fixed = %q\n want %q", fixed, want)
	}
}

// Also in twitchfuture's buttons: cmd keeps the space before && in the value.
func TestSyntaxBareSet(t *testing.T) {
	fs, fixed := Syntax("set CHATBOSS_DEV=1 && go run ./cmd/server", true, everywhere)
	if !slices.Equal(checks(fs), []string{"cmd.set"}) || fixed != `set "CHATBOSS_DEV=1" && go run ./cmd/server` {
		t.Fatalf("checks %v fixed %q", checks(fs), fixed)
	}
	// Alone on its line, or quoted, it is fine.
	for _, line := range []string{"set A=1", `set "A=1" && go run .`} {
		if fs, fixed := Syntax(line, true, everywhere); len(fs) != 0 || fixed != "" {
			t.Errorf("%q: %v %q", line, checks(fs), fixed)
		}
	}
}

func TestSyntaxExportAndSubshell(t *testing.T) {
	fs, fixed := Syntax("export PORT=8080 && go run .", true, everywhere)
	if !slices.Contains(checks(fs), "cmd.export") || fixed != `set "PORT=8080" && go run .` {
		t.Fatalf("checks %v fixed %q", checks(fs), fixed)
	}
	// $( ) cannot be rewritten: named, not changed.
	fs, fixed = Syntax("echo $(date)", true, everywhere)
	if !slices.Contains(checks(fs), "cmd.dollar") || fixed != "" {
		t.Fatalf("checks %v fixed %q", checks(fs), fixed)
	}
}

func TestSyntaxLeavesDelegatedAndRedirects(t *testing.T) {
	// What powershell and bash get is theirs.
	if fs, fixed := Syntax(`powershell -Command "echo $env:PATH; 'x'"`, true, everywhere); len(fs) != 0 || fixed != "" {
		t.Fatalf("delegated line: %v %q", checks(fs), fixed)
	}
	// 2>&1 is a redirect, not two commands.
	found := func(p string) bool { return p == "go" }
	if fs, _ := Syntax("go run . 2>&1", true, found); len(fs) != 0 {
		t.Fatalf("redirect split: %v", checks(fs))
	}
	// Elsewhere sh takes sh's way.
	if fs, fixed := Syntax("PORT=1 go run .", false, found); len(fs) != 0 || fixed != "" {
		t.Fatalf("sh line on sh: %v %q", checks(fs), fixed)
	}
}

func TestSyntaxMissingPrograms(t *testing.T) {
	found := func(p string) bool { return p == "go" }
	fs, _ := Syntax("rm -rf dist && go build && frobnicate", true, found)
	got := checks(fs)
	if !slices.Equal(got, []string{"cmd.missing.frobnicate", "cmd.missing.rm"}) {
		t.Fatalf("checks = %v", got)
	}
	if !strings.Contains(fs[1].Cause, "del") {
		t.Fatalf("rm should name cmd's del: %q", fs[1].Cause)
	}
	// cmd's own words are never missing.
	if fs, _ := Syntax("cd web && echo hi && dir", true, func(string) bool { return false }); len(fs) != 0 {
		t.Fatalf("builtins reported: %v", checks(fs))
	}
}

func TestOutput(t *testing.T) {
	cases := []struct {
		out   string
		check string
	}{
		{"'CHATBOSS_DEV' 不是內部或外部命令、可執行的程式或批次檔。", "out.notfound"},
		{"'foo' is not recognized as an internal or external command,", "out.notfound"},
		{"bash: foo: command not found", "out.notfound"},
		{"listen tcp :3664: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.", "out.port"},
		{"Error: listen EADDRINUSE: address already in use :::8080", "out.port"},
		{"# chatboss/cmd/server\ncmd\\server\\main.go:12:3: undefined: foo", "out.compile"},
		{"main.go:1:1: expected 'package', found x", "out.compile"},
		{"Error: Cannot find module 'express'", "out.module"},
		{"ModuleNotFoundError: No module named 'flask'", "out.module"},
		{"npm ERR! missing script: dev", "out.npm"},
		{"panic: runtime error: index out of range", "out.panic"},
		{"Traceback (most recent call last):", "out.panic"},
		{"open config.yaml: Access is denied.", "out.denied"},
		{"系統找不到指定的路徑。", "out.path"},
		{"some line\nerror: something broke\nbye", "out.error"},
	}
	for _, c := range cases {
		fs := Output(c.out)
		if len(fs) == 0 || fs[0].Check != c.check {
			t.Errorf("%q: got %v, want %s", c.out, checks(fs), c.check)
		}
	}
	if fs := Output("Server ready\nall good"); len(fs) != 0 {
		t.Fatalf("quiet output reported %v", checks(fs))
	}
	// A compiler's errors are kept together, up to five.
	var b strings.Builder
	for range 8 {
		b.WriteString("a.go:1:1: bad\n")
	}
	if fs := Output(b.String()); len(fs) != 1 || len(fs[0].Lines) != 5 {
		t.Fatalf("compile lines = %+v", fs)
	}
	if fs := Output("Error: Cannot find module 'express'"); !strings.Contains(fs[0].Cause, "express") {
		t.Fatalf("module cause: %q", fs[0].Cause)
	}
}

func TestPorts(t *testing.T) {
	if p := PortIn("listen tcp :3664: bind: Only one usage"); p != 3664 {
		t.Fatalf("PortIn = %d", p)
	}
	if p := PortIn("Error: listen EADDRINUSE: address already in use :::8080"); p != 8080 {
		t.Fatalf("PortIn = %d", p)
	}
	for line, want := range map[string]int{
		"listen tcp 127.0.0.1:3664: bind: Only one usage of each socket address": 3664,
		// What chatboss printed: its log's time came first.
		"2026/11/11 23:57:19 HTTP 伺服器錯誤：listen tcp :3664: bind: Only one usage": 3664,
		"[12:01:02.345] Error: port 5173 is already in use":                     5173,
		"Error: listen EADDRINUSE: address already in use 127.0.0.1:18080":      18080,
		"address already in use": 0,
	} {
		if p := PortIn(line); p != want {
			t.Errorf("PortIn(%q) = %d, want %d", line, p, want)
		}
	}
	out := "building...\nchatboss listening on :3664\nopen http://localhost:3664/dev\nVite ready at http://127.0.0.1:5173/"
	if got := SaidPorts(out); !slices.Equal(got, []int{3664, 5173}) {
		t.Fatalf("SaidPorts = %v", got)
	}
	if got := SaidPorts("compiled 120 files in 3000 ms"); len(got) != 0 {
		t.Fatalf("SaidPorts on noise = %v", got)
	}
}

func TestReport(t *testing.T) {
	r := New("button", "b1", "啟動")
	r.Add(Finding{Check: "a", Title: "好", Status: OK},
		Finding{Check: "b", Title: "可能", Status: Warn, Fixes: []Fix{{Label: "x", Kind: FixAsk}}},
		Finding{Check: "c", Title: "壞", Status: Bad, Cause: "就是這個", Fixes: []Fix{{Label: "改", Kind: FixEdit}, {Label: "停", Kind: FixStop}}})
	r.Add(Finding{Check: "c", Title: "又壞", Status: Bad, Fixes: []Fix{{Label: "再改", Kind: FixEdit}}})
	r.Done()
	if r.Worst != Bad || r.Summary != "就是這個" || r.Findings[0].Check != "c" || r.Findings[3].Check != "a" {
		t.Fatalf("report = %+v", r)
	}
	ids := map[string]bool{}
	for _, f := range r.Findings {
		for _, x := range f.Fixes {
			if ids[x.ID] {
				t.Fatalf("fix ID %s twice", x.ID)
			}
			ids[x.ID] = true
		}
	}
	if fx, ok := r.Fix("c-2"); !ok || fx.Kind != FixStop {
		t.Fatalf("Fix(c-2) = %+v %v", fx, ok)
	}
	text := r.Text()
	for _, want := range []string{"✗ 壞", "原因：就是這個", "可以：改", "✓ 好"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "可以：x") {
		t.Errorf("text offers a fix done on screen:\n%s", text)
	}
	fine := New("tig", "", "tig")
	fine.Add(Finding{Check: "a", Status: OK})
	if fine.Done(); fine.Worst != OK || fine.Summary != "" {
		t.Fatalf("fine = %+v", fine)
	}
}

func TestCache(t *testing.T) {
	c := NewCache()
	r := New("button", "b1", "x")
	c.Put("p1", *r)
	if _, ok := c.Get("p1", "button", "b1"); !ok {
		t.Fatal("kept report not found")
	}
	if _, ok := c.Get("p2", "button", "b1"); ok {
		t.Fatal("report found in another project")
	}
	old := New("button", "b2", "x")
	old.At = time.Now().Add(-MaxAge - time.Minute)
	c.Put("p1", *old)
	if _, ok := c.Get("p1", "button", "b2"); ok {
		t.Fatal("old report still offered")
	}
}

func TestAsk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Write([]byte("home"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx := context.Background()
	if a := Ask(ctx, srv.URL); a.Dial != "" || a.Status != 200 {
		t.Fatalf("home = %+v", a)
	}
	if a := Ask(ctx, srv.URL+"/dev/live"); a.Status != 404 || a.Root != 200 {
		t.Fatalf("missing path = %+v", a)
	}
	// A port nobody listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	if a := Ask(ctx, "http://"+addr+"/"); a.Dial != "refused" {
		t.Fatalf("closed port = %+v", a)
	}
	if a := Ask(ctx, "not a url"); a.Err == "" {
		t.Fatalf("not a url = %+v", a)
	}
}
