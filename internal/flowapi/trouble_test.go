package flowapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	dg "tealprint/internal/diagnose"
	"tealprint/internal/engine"
	"tealprint/internal/flowapi"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
	"tealprint/internal/verify"
)

// report asks for a troubleshooting report.
func (b *buttons) report(kind, id string) dg.Report {
	b.t.Helper()
	code, out := b.as("user", "POST", "/diagnose", map[string]any{"kind": kind, "id": id})
	if code != 200 {
		b.t.Fatalf("diagnose %s %s: %d %v", kind, id, code, out)
	}
	raw, _ := json.Marshal(out)
	var r dg.Report
	json.Unmarshal(raw, &r)
	return r
}

func findingIn(r dg.Report, check string) (dg.Finding, bool) {
	for _, f := range r.Findings {
		if f.Check == check || strings.HasPrefix(f.Check, check+".") {
			return f, true
		}
	}
	return dg.Finding{}, false
}

func fixOf(f dg.Finding, kind string) (dg.Fix, bool) {
	for _, x := range f.Fixes {
		if x.Kind == kind {
			return x, true
		}
	}
	return dg.Fix{}, false
}

// What happened in twitchfuture: the server listens on one port, the button
// waits on another. The report says so and offers the port it listens on.
func TestTroubleServiceOnAnotherPort(t *testing.T) {
	b := newButtons(t)
	real, wrong := freePort(t), freePort(t)
	press := map[string]any{"kind": "service", "title": "小伺服器", "command": fmt.Sprintf("go run ./srv %d", real), "open": fmt.Sprintf("http://127.0.0.1:%d/", wrong)}
	code, out := b.press(press)
	if code != 200 || out["started"] != true {
		t.Fatalf("press: %d %v", code, out)
	}
	id := out["id"].(string)
	// Before the program listens, only what is known is said.
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", real)); err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the small server never listened")
		}
	}
	r := b.report("button", id)
	if r.Worst != dg.Bad {
		t.Fatalf("worst = %s: %+v", r.Worst, r)
	}
	addr, ok := findingIn(r, "addr")
	if !ok || addr.Status != dg.Bad || !strings.Contains(addr.Cause, "沒有程式在聽") {
		t.Fatalf("address: %+v", r.Findings)
	}
	port, ok := findingIn(r, "port")
	if !ok {
		if runtime.GOOS != "windows" {
			t.Skip("which ports a program listens on is only read on Windows so far")
		}
		t.Fatalf("no port finding: %+v", r.Findings)
	}
	if port.Status != dg.Bad || !strings.Contains(port.Seen, fmt.Sprint(real)) {
		t.Fatalf("port: %+v", port)
	}
	fx, ok := fixOf(port, dg.FixEdit)
	if !ok || fx.Args["open"] != fmt.Sprintf("http://127.0.0.1:%d/", real) {
		t.Fatalf("fix: %+v", port.Fixes)
	}

	// Pressing it rewrites the button where it was and stops the old run.
	code, out = b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": id, "fix": fx.ID})
	if code != 200 || out["done"] != true {
		t.Fatalf("fix: %d %v", code, out)
	}
	next := out["id"].(string)
	if next == id {
		t.Fatal("a rewritten button is the same button")
	}
	kept := b.kept()
	if strings.Count(kept, "```tealprint") != 1 || !strings.Contains(kept, fmt.Sprintf("127.0.0.1:%d/", real)) || strings.Contains(kept, fmt.Sprintf(":%d/", wrong)) {
		t.Fatalf("kept: %s", kept)
	}
	if !b.runs.Wait(id, 10*time.Second) {
		t.Fatal("the old run was not stopped")
	}
	if len(b.events("TroubleFixed")) != 1 {
		t.Fatalf("on the record: %v", b.events("TroubleFixed"))
	}
	// The same fix cannot be pressed for the new button: its report was not shown.
	if code, _ := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": next, "fix": fx.ID}); code != http.StatusConflict {
		t.Fatalf("fix without a report: %d", code)
	}
	// Pressed again, the rewritten button works.
	if code, out := b.press(map[string]any{"kind": "service", "title": "小伺服器", "command": fmt.Sprintf("go run ./srv %d", real), "open": fmt.Sprintf("http://127.0.0.1:%d/", real)}); code != 200 || out["id"] != next {
		t.Fatalf("press the fixed one: %d %v", code, out)
	}
	b.waitState(next, verify.StateReady)
	if r := b.report("button", next); r.Worst == dg.Bad {
		t.Fatalf("the fixed button still reports: %+v", r.Findings)
	}
}

// sh's way of setting a variable, which cmd runs as a program.
func TestTroubleShWayOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd only")
	}
	b := newButtons(t)
	code, out := b.press(map[string]any{"kind": "command", "title": "版本", "command": "GOFLAGS=-mod=mod go version", "allow": "once"})
	if code != 200 {
		t.Fatalf("press: %d %v", code, out)
	}
	id := out["id"].(string)
	b.runs.Wait(id, 30*time.Second)
	r := b.report("button", id)
	run, _ := findingIn(r, "run")
	env, ok := findingIn(r, "cmd.env")
	if !ok || env.Status != dg.Bad || run.Status != dg.Bad {
		t.Fatalf("%+v", r.Findings)
	}
	if _, ok := findingIn(r, "out.notfound"); !ok {
		t.Errorf("what cmd said is not read: %+v", r.Findings)
	}
	fx, ok := fixOf(env, dg.FixEdit)
	if !ok || fx.Args["command"] != `set "GOFLAGS=-mod=mod" && go version` {
		t.Fatalf("fix: %+v", env.Fixes)
	}
	// Nothing has changed yet.
	if !strings.Contains(b.kept(), "command: GOFLAGS=-mod=mod go version") {
		t.Fatalf("changed before pressing: %s", b.kept())
	}
	// Only a fix the report offered.
	if code, _ := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": id, "fix": "made-up"}); code != http.StatusNotFound {
		t.Fatalf("made-up fix: %d", code)
	}
	if code, _ := b.as("agent", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": id, "fix": fx.ID}); code == 200 {
		t.Fatal("the agent pressed a fix")
	}
	code, out = b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": id, "fix": fx.ID})
	if code != 200 {
		t.Fatalf("fix: %d %v", code, out)
	}
	next := out["id"].(string)
	if !strings.Contains(b.kept(), `command: set "GOFLAGS=-mod=mod" && go version`) {
		t.Fatalf("kept: %s", b.kept())
	}
	// The old one is gone: not in the document, not on the page.
	if strings.Contains(b.kept(), "command: GOFLAGS=-mod=mod go version") {
		t.Fatalf("the replaced button is still kept: %s", b.kept())
	}
	if pageHas(b.stagesOf(t), id) {
		t.Fatal("the replaced button is still on the page")
	}
	code, out = b.press(map[string]any{"kind": "command", "title": "版本", "command": `set "GOFLAGS=-mod=mod" && go version`, "allow": "once"})
	if code != 200 || out["id"] != next {
		t.Fatalf("press the fixed one: %d %v", code, out)
	}
	b.runs.Wait(next, 30*time.Second)
	if st, _ := b.runs.Status(next); st.State != verify.StatePassed {
		t.Fatalf("fixed command: %+v", st)
	}
}

// pageHas says whether a button or verification is anywhere on the verification page.
func pageHas(stages []map[string]any, id string) bool {
	for _, s := range stages {
		for _, it := range itemsOf(s) {
			if it["id"] == id {
				return true
			}
		}
	}
	return false
}

// A button a request came with, fixed by 排錯: the fixed one is kept and the
// old one leaves the page (the user's choice: removed, not folded away).
func TestTroubleFixReplacesARequestsButton(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd only")
	}
	b := newButtons(t)
	b.answeredRequest(t, "019a0000-0000-7000-8000-0000000000a1", "看版本", nil, []map[string]any{
		{"kind": "command", "title": "版本", "command": "GOFLAGS=-mod=mod go version"},
	})
	var old string
	for _, s := range b.stagesOf(t) {
		for _, it := range itemsOf(s) {
			if it["title"] == "版本" {
				old, _ = it["id"].(string)
			}
		}
	}
	if old == "" {
		t.Fatalf("the request's button is on the page: %v", b.stagesOf(t))
	}
	env, ok := findingIn(b.report("button", old), "cmd.env")
	fx, has := fixOf(env, dg.FixEdit)
	if !ok || !has {
		t.Fatalf("a fix for the sh way: %+v", env)
	}
	code, out := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": old, "fix": fx.ID})
	if code != 200 {
		t.Fatalf("fix: %d %v", code, out)
	}
	next := out["id"].(string)
	stages := b.stagesOf(t)
	if pageHas(stages, old) || !pageHas(stages, next) {
		t.Fatalf("the old one leaves, the fixed one is there: %v", stages)
	}
	if !strings.Contains(b.kept(), `command: set "GOFLAGS=-mod=mod" && go version`) {
		t.Fatalf("kept: %s", b.kept())
	}
}

func TestTroubleUnknown(t *testing.T) {
	b := newButtons(t)
	if code, _ := b.as("user", "POST", "/diagnose", map[string]any{"kind": "button", "id": "nope"}); code != http.StatusNotFound {
		t.Fatalf("unknown button: %d", code)
	}
	if code, _ := b.as("user", "POST", "/diagnose", map[string]any{"kind": "weather"}); code != http.StatusNotFound {
		t.Fatalf("unknown kind: %d", code)
	}
	// A project without tig says so, and that is not a problem.
	r := b.report("tig", "")
	if f, ok := findingIn(r, "tig.status"); !ok || f.Status == dg.Bad {
		t.Fatalf("tig: %+v", r.Findings)
	}
}

// badModel is Claude Code refusing the model its own settings chose.
type badModel struct{}

func (badModel) Complete(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{}, errors.New("Claude Code（success）：There's an issue with the selected model (fable). It may not exist or you may not have access to it. Run --model to pick a different model.")
}

// A model Claude Code does not take: the report names it and where it was set,
// and offers the two ways out, which change nothing until pressed.
func TestTroubleModelClaudeCodeRefuses(t *testing.T) {
	cfg := t.TempDir()
	os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"model": "fable", "env": {"SOME_TOKEN": "never-shown"}}`), 0o644)
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	srv := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Hands: hands.Settings{Level: hands.Standard, Root: root}}
	flowapi.Mount(srv, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    badModel{},
		Runner:     &build.Runner{Builder: builder{root}, Tokens: srv, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	b := &buttons{t: t, srv: hs}
	code, out := b.as("user", "POST", "/requests", map[string]any{"text": "把首頁做出來"})
	if code != 200 {
		t.Fatalf("request: %d %v", code, out)
	}
	id := out["request"].(string)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		failed := false
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			n, ok := g.Node(id)
			failed = ok && n.Attrs["status"] == policy.StatusFailed
		})
		if failed {
			break
		}
	}
	check := func(f dg.Finding, kind, subject string) {
		t.Helper()
		what := kind
		if f.Status != dg.Bad || !strings.Contains(f.Cause, "Claude Code 不接受模型「fable」") {
			t.Fatalf("%s: cause %q", what, f.Cause)
		}
		lines := strings.Join(f.Lines, "\n")
		if !strings.Contains(lines, filepath.Join(cfg, "settings.json")) || !strings.Contains(lines, "「fable」") || strings.Contains(lines, "never-shown") {
			t.Fatalf("%s: lines %q", what, lines)
		}
		copyFix, ok := fixOf(f, dg.FixCopy)
		if !ok || copyFix.Args["text"] != "npm install -g @anthropic-ai/claude-code@latest" || copyFix.Label != "複製更新指令" {
			t.Fatalf("%s: copy fix %+v", what, f.Fixes)
		}
		if goFix, ok := fixOf(f, dg.FixGo); !ok || goFix.Args["to"] != "models" || goFix.Label != "到模型選單選模型" {
			t.Fatalf("%s: go fix %+v", what, f.Fixes)
		}
		// Both are done on screen: the core runs and changes nothing for them.
		for _, fx := range f.Fixes {
			if fx.Kind == dg.FixCopy || fx.Kind == dg.FixGo {
				if code, _ := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": kind, "id": subject, "fix": fx.ID}); code != http.StatusBadRequest {
					t.Fatalf("%s: core did a screen fix %s: %d", what, fx.Kind, code)
				}
			}
		}
	}
	req, _ := findingIn(b.report("request", id), "req")
	check(req, "request", id)
	if _, ok := fixOf(req, dg.FixRetry); !ok {
		t.Fatalf("no retry: %+v", req.Fixes)
	}
	last, ok := findingIn(b.report("ai", ""), "ai.last")
	if !ok {
		t.Fatal("the AI report has no last call")
	}
	check(last, "ai", "")
}

// notSignedIn is a model service whose program is not signed in.
type notSignedIn struct{}

func (notSignedIn) Complete(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{}, fmt.Errorf("%w (Claude Code: Not logged in · Please run /login)", llm.ErrNotLoggedIn)
}

// What happened when calling Claude from TealPrint: the report says Claude
// Code is not signed in, not that a key is wrong, and offers to sign in.
func TestTroubleRequestNotSignedIn(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	srv := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Hands: hands.Settings{Level: hands.Standard, Root: root}}
	ai := []dg.Finding{{Check: "ai.login.claude", Title: "Claude Code 已登入", Status: dg.Bad, Fixes: []dg.Fix{{Label: "登入 Claude Code", Kind: dg.FixLogin, Args: map[string]string{"name": "claude"}}}}}
	flowapi.Mount(srv, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    notSignedIn{},
		Runner:     &build.Runner{Builder: builder{root}, Tokens: srv, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
		AI:         func(context.Context) []dg.Finding { return ai },
	})
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	b := &buttons{t: t, srv: hs}
	code, out := b.as("user", "POST", "/requests", map[string]any{"text": "把首頁做出來"})
	if code != 200 {
		t.Fatalf("request: %d %v", code, out)
	}
	id := out["request"].(string)
	var attrs map[string]any
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			if n, ok := g.Node(id); ok {
				attrs = n.Attrs
			}
		})
		if attrs["status"] == policy.StatusFailed {
			break
		}
	}
	if attrs["status"] != policy.StatusFailed || attrs["errorCode"] != "not_logged_in" {
		t.Fatalf("request: %v", attrs)
	}
	r := b.report("request", id)
	req, _ := findingIn(r, "req")
	if req.Status != dg.Bad || !strings.Contains(req.Cause, "Claude Code 還沒登入") || strings.Contains(req.Cause, "API key 無效") {
		t.Fatalf("request finding: %+v", req)
	}
	if _, ok := fixOf(req, dg.FixRetry); !ok {
		t.Fatalf("no retry: %+v", req.Fixes)
	}
	login, ok := findingIn(r, "ai.login")
	if !ok {
		t.Fatalf("the AI checks are not in the report: %+v", r.Findings)
	}
	if fx, ok := fixOf(login, dg.FixLogin); !ok || fx.ID == "" {
		t.Fatalf("login fix: %+v", login.Fixes)
	}
	// A login is done on screen, not by the core.
	if code, _ := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "request", "id": id, "fix": login.Fixes[0].ID}); code != http.StatusBadRequest {
		t.Fatalf("core did a screen fix: %d", code)
	}
}

// The port is held by what TealPrint itself still runs: the report names it and
// offers to stop it.
func TestTroublePortHeldByAnotherRun(t *testing.T) {
	b := newButtons(t)
	port, other := freePort(t), freePort(t)
	code, out := b.press(service(port))
	if code != 200 {
		t.Fatalf("first: %d %v", code, out)
	}
	first := out["id"].(string)
	b.waitState(first, verify.StateReady)
	second := map[string]any{"kind": "service", "title": "第二個", "command": fmt.Sprintf("go run ./srv %d", port), "open": fmt.Sprintf("http://127.0.0.1:%d/", other)}
	code, out = b.press(second)
	if code != 200 || out["started"] != true {
		t.Fatalf("second: %d %v", code, out)
	}
	id := out["id"].(string)
	b.runs.Wait(id, 90*time.Second)
	r := b.report("button", id)
	held, ok := findingIn(r, "out.port")
	if !ok {
		t.Fatalf("%+v", r.Findings)
	}
	if !strings.Contains(held.Seen, fmt.Sprint(port)) {
		t.Fatalf("port: %+v", held)
	}
	fx, ok := fixOf(held, dg.FixStop)
	if !ok {
		if runtime.GOOS != "windows" {
			t.Skip("who holds a port is only read on Windows so far")
		}
		t.Fatalf("no stop: %+v", held)
	}
	if fx.Args["id"] != first || !strings.Contains(fx.Label, "小伺服器") {
		t.Fatalf("stop fix: %+v", fx)
	}
	if code, out := b.as("user", "POST", "/diagnose/fix", map[string]any{"kind": "button", "id": id, "fix": fx.ID}); code != 200 || out["done"] != true {
		t.Fatalf("fix: %d %v", code, out)
	}
	if !verify.WaitFree(port, 10*time.Second) {
		t.Fatal("the port is still held")
	}
}
