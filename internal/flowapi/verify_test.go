package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/blocks"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
	"tealprint/internal/verify"
)

// spec 28: the files with their blocks, a request that starts from code you
// marked, and verifications run under the hands rules.
type spec28 struct {
	t       *testing.T
	root    string
	en      *engine.Engine
	pl      *planner
	dx      *diagnoser
	runs    *verify.Manager
	srv     *httptest.Server
	allowed []string
}

// diagnoser reads a failed verification's output (spec 29); planning goes to
// the planner.
type diagnoser struct {
	mu      sync.Mutex
	pl      *planner
	prompts []string
	answer  string
}

func (d *diagnoser) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.Task != llm.TaskVerify {
		return d.pl.Complete(ctx, req)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prompts = append(d.prompts, req.Messages[0].Text)
	// As the gateway does: the call goes to the tail it is given.
	tap := llm.TapOf(ctx).(llm.Forker).Fork()
	tap.Begin(llm.Call{Task: req.Task, Provider: "fake", Sent: req.Messages[0].Text})
	resp := llm.Response{Text: d.answer, Model: "fake"}
	tap.Piece(llm.Piece{Kind: llm.PieceText, Text: d.answer})
	tap.End(resp, nil)
	return resp, nil
}

func newSpec28(t *testing.T) *spec28 {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(typ string, payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: typ, Payload: raw}
	}
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		mk(engine.CreateNode, map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥"}}),
		mk(engine.CreateNode, map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		mk(engine.CreateEdge, map[string]any{"type": "binds", "from": "combat", "to": "art"}),
		mk(engine.CreateNode, map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{"goal": "加入暴擊", "status": "built", "verifyHow": []string{"跑測試"}}}),
	}); err != nil {
		t.Fatal(err)
	}
	s := &spec28{t: t, root: root, en: en, pl: &planner{}, runs: verify.NewManager()}
	s.dx = &diagnoser{pl: s.pl, answer: `{"cause": "bug", "summary": "程式的問題", "missing": []}`}
	srv := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st,
		Hands:    hands.Settings{Level: hands.Standard, Root: root},
		Remember: func(c string) error { s.allowed = append(s.allowed, c); return nil }}
	flowapi.Mount(srv, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    s.dx,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: srv, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
		Verify:     s.runs,
	})
	s.srv = httptest.NewServer(srv.Handler())
	t.Cleanup(func() { s.runs.StopAll(); s.srv.Close() })
	return s
}

func (s *spec28) call(method, path string, body any) (int, map[string]any) {
	s.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, s.srv.URL+"/v1/projects/p"+path, &buf)
	req.Header.Set("Authorization", "Bearer user")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw any
	json.NewDecoder(resp.Body).Decode(&raw)
	out, _ := raw.(map[string]any)
	if list, ok := raw.([]any); ok {
		out = map[string]any{"list": list}
	}
	return resp.StatusCode, out
}

// verification adds one as the builder would (through the graph).
func (s *spec28) verification(id string, attrs map[string]any) {
	attrs["changeSet"] = "cs"
	node, _ := json.Marshal(map[string]any{"id": id, "type": "Verification", "attrs": attrs})
	edge, _ := json.Marshal(map[string]any{"type": "verifies", "from": id, "to": "cs"})
	if _, err := s.en.Execute(context.Background(), events.ActorAgent, []engine.Command{
		{Type: engine.CreateNode, Payload: node}, {Type: engine.CreateEdge, Payload: edge}}); err != nil {
		s.t.Fatal(err)
	}
}

func (s *spec28) request(id string) map[string]any {
	var attrs map[string]any
	s.en.Projection().Read(func(g *graph.Graph, _ int64) {
		if n, ok := g.Node(id); ok {
			attrs = n.Attrs
		}
	})
	return attrs
}

func TestFilesAndStartingFromCode(t *testing.T) {
	s := newSpec28(t)
	os.WriteFile(filepath.Join(s.root, "src", "combat", "damage.ts"), []byte("export const d = 1;\n\nexport function hit(a: number) {\n  return a * d;\n}\n"), 0o644)

	code, out := s.call("GET", "/files", nil)
	if code != 200 {
		t.Fatalf("files: %d %v", code, out)
	}
	files, _ := out["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] != "src/combat/damage.ts" || files[0].(map[string]any)["block"] != blocks.RestID {
		t.Fatalf("files = %v", files)
	}
	code, out = s.call("GET", "/files/content?path="+url.QueryEscape("src/combat/damage.ts"), nil)
	if code != 200 || out["block"] != blocks.RestID || !strings.Contains(out["text"].(string), "function hit") || out["binary"] != false {
		t.Fatalf("content: %d %v", code, out)
	}
	// Nothing outside the project, nor Git's own data.
	os.WriteFile(filepath.Join(filepath.Dir(s.root), "secret.txt"), []byte("x"), 0o644)
	for _, p := range []string{"../secret.txt", ".git/config", filepath.Join(filepath.Dir(s.root), "secret.txt"), "src/combat"} {
		if code, _ := s.call("GET", "/files/content?path="+url.QueryEscape(p), nil); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}

	// A request from a marked function: the planner gets the lines and is
	// told the work may go beyond them.
	code, out = s.call("POST", "/requests", map[string]any{"text": "傷害要算暴擊",
		"anchor": map[string]any{"intent": "change", "path": "src/combat/damage.ts", "start": 3, "end": 5, "label": "function hit"}})
	if code != 200 {
		t.Fatalf("request: %d %v", code, out)
	}
	req := s.request(out["request"].(string))
	anchor, _ := req["anchor"].(map[string]any)
	if anchor["path"] != "src/combat/damage.ts" || anchor["block"] != blocks.RestID || anchor["label"] != "function hit" {
		t.Fatalf("anchor = %v", req["anchor"])
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && func() bool { s.pl.mu.Lock(); defer s.pl.mu.Unlock(); return len(s.pl.prompts) == 0 }() {
		time.Sleep(20 * time.Millisecond)
	}
	s.pl.mu.Lock()
	prompt := s.pl.prompts[0]
	s.pl.mu.Unlock()
	for _, want := range []string{"## 起點", "施工變更", "第 3–5 行（function hit）", "return a * d;", "不是範圍的限制", "屬於積木：還沒對照的舊程式"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("planner prompt lacks %q:\n%s", want, prompt)
		}
	}
	if code, _ := s.call("POST", "/requests", map[string]any{"text": "x",
		"anchor": map[string]any{"intent": "change", "path": "src/combat/damage.ts", "start": 40, "end": 41}}); code != http.StatusBadRequest {
		t.Errorf("lines outside the file: %d", code)
	}
}

func TestVerificationsRunUnderTheHandsRules(t *testing.T) {
	s := newSpec28(t)
	s.verification("v1", map[string]any{"title": "印出版本", "kind": "command", "command": "go version", "where": "輸出有 go version"})
	s.verification("v2", map[string]any{"title": "會失敗", "kind": "command", "command": "frobnicate --all", "where": "輸出"})
	s.verification("v3", map[string]any{"title": "照著做", "kind": "steps", "where": "畫面",
		"steps": []map[string]string{{"do": "按打亂", "expect": "方塊被打亂"}, {"do": "轉回來", "expect": "六面同色"}}})

	code, out := s.call("GET", "/verifications", nil)
	stages, _ := out["list"].([]any)
	if code != 200 || len(stages) != 1 {
		t.Fatalf("stages: %d %v", code, out)
	}
	stage := stages[0].(map[string]any)
	if stage["goal"] != "加入暴擊" || len(stage["items"].([]any)) != 3 || stage["verifyHow"].([]any)[0] != "跑測試" {
		t.Fatalf("stage = %v", stage)
	}

	// Allowed by the rules: it runs.
	if code, out := s.call("POST", "/verifications/v1/run", nil); code != 200 || out["started"] != true {
		t.Fatalf("run v1: %d %v", code, out)
	}
	s.runs.Wait("v1", 30*time.Second)
	if _, out := s.call("GET", "/verifications/v1/run", nil); out["state"] != verify.StatePassed || !strings.Contains(out["output"].(string), "go version") {
		t.Fatalf("v1 run = %v", out)
	}
	// Unknown to the rules: asked right there; once allowed, it runs (and fails).
	if code, out := s.call("POST", "/verifications/v2/run", nil); code != 200 || out["ask"] == nil {
		t.Fatalf("run v2: %d %v", code, out)
	}
	if _, ran := s.runs.Status("v2"); ran {
		t.Fatal("a command the rules ask about ran before you answered")
	}
	if code, _ := s.call("POST", "/verifications/v2/run", map[string]string{"allow": "always"}); code != 200 {
		t.Fatalf("allow v2: %d", code)
	}
	if len(s.allowed) != 1 || s.allowed[0] != "frobnicate --all" {
		t.Fatalf("allowed for good = %v", s.allowed)
	}
	s.runs.Wait("v2", 30*time.Second)
	if st, _ := s.runs.Status("v2"); st.State != verify.StateFailed {
		t.Fatalf("v2 = %+v", st)
	}
	// Steps have nothing to run.
	if code, _ := s.call("POST", "/verifications/v3/run", nil); code != http.StatusBadRequest {
		t.Fatalf("run steps: %d", code)
	}
	// Every decision is on the record.
	gates := 0
	s.en.Log().Read(context.Background(), 0, func(e events.Event) error {
		if e.Type == "HandGate" && bytes.Contains(e.Payload, []byte(`"verification"`)) {
			gates++
		}
		return nil
	})
	if gates != 3 { // v1 allowed by the rules; v2 asked, then allowed by you
		t.Fatalf("hand gates = %d, want 3", gates)
	}

	// Not passed: one click makes a request that starts from it.
	code, out = s.call("POST", "/verifications/v2/fail", map[string]any{"note": "指令不存在"})
	if code != 200 {
		t.Fatalf("fail: %d %v", code, out)
	}
	req := s.request(out["request"].(string))
	start, _ := req["start"].(string)
	if !strings.Contains(req["text"].(string), "驗證「會失敗」沒有通過：指令不存在") || !strings.Contains(start, "frobnicate --all") ||
		!strings.Contains(start, "結束代碼") || !strings.Contains(start, "加入暴擊") || req["scope"] != nil {
		t.Fatalf("request = %v\nstart:\n%s", req["text"], start)
	}
	code, out = s.call("POST", "/verifications/v3/fail", map[string]any{"steps": []int{1}})
	if code != 200 || !strings.Contains(s.request(out["request"].(string))["start"].(string), "沒有通過的步驟 2：轉回來") {
		t.Fatalf("failed step: %d %v", code, out)
	}
	if code, _ := s.call("POST", "/verifications/cs/run", nil); code != http.StatusNotFound {
		t.Fatalf("not a verification: %d", code)
	}
}

// item is one verification as the verification page sees it.
func (s *spec28) item(id string) map[string]any {
	s.t.Helper()
	_, out := s.call("GET", "/verifications", nil)
	for _, st := range out["list"].([]any) {
		for _, it := range st.(map[string]any)["items"].([]any) {
			if it := it.(map[string]any); it["id"] == id {
				return it
			}
		}
	}
	s.t.Fatalf("no verification %s", id)
	return nil
}

// spec 29: what a verification needs is checked when you press it; what is
// missing is installed with you, under the hands rules; a failed run is read
// by the AI right away.
func TestVerificationNeedsAndDiagnosis(t *testing.T) {
	s := newSpec28(t)
	s.verification("v4", map[string]any{"title": "印出版本", "kind": "command", "command": "go version", "where": "輸出", "requires": []map[string]string{
		{"what": "Go", "check": "go version", "how": "到 go.dev 下載"},
		{"what": "某個套件", "check": "go list example.com/nothing", "install": "go env GOROOT"},
		{"what": "frob", "check": "frobcheck --version", "how": "自己裝"},
	}})

	// Something missing: the checks come back, nothing runs.
	code, out := s.call("POST", "/verifications/v4/run", nil)
	checks, _ := out["prepare"].([]any)
	if code != 200 || len(checks) != 3 {
		t.Fatalf("run with something missing: %d %v", code, out)
	}
	states := []string{}
	for _, c := range checks {
		states = append(states, c.(map[string]any)["state"].(string))
	}
	if strings.Join(states, ",") != "ok,missing,ask" {
		t.Fatalf("check states = %v", states)
	}
	if _, ran := s.runs.Status("v4"); ran {
		t.Fatal("it ran while something was missing")
	}
	// A check the rules ask about runs once you allow it.
	if _, out := s.call("POST", "/verifications/v4/requires/2/check", nil); out["ask"] == nil {
		t.Fatalf("check needing permission: %v", out)
	}
	if _, out := s.call("POST", "/verifications/v4/requires/2/check", map[string]string{"allow": "once"}); out["check"].(map[string]any)["state"] != "missing" {
		t.Fatalf("allowed check: %v", out)
	}
	// Installing runs in the background; its run is with the verification.
	if code, out := s.call("POST", "/verifications/v4/requires/1/install", nil); code != 200 || out["started"] != true {
		t.Fatalf("install: %d %v", code, out)
	}
	s.runs.Wait("v4/requires/1", 30*time.Second)
	if inst, _ := s.item("v4")["installs"].(map[string]any); inst["1"] == nil || inst["1"].(map[string]any)["state"] != verify.StatePassed {
		t.Fatalf("installs = %v", s.item("v4")["installs"])
	}
	if code, _ := s.call("POST", "/verifications/v4/requires/0/install", nil); code != http.StatusBadRequest {
		t.Fatalf("nothing to install with: %d", code)
	}
	if code, _ := s.call("POST", "/verifications/v4/requires/9/check", nil); code != http.StatusNotFound {
		t.Fatalf("no such need: %d", code)
	}
	// You can run it anyway.
	if code, out := s.call("POST", "/verifications/v4/run", map[string]any{"skipChecks": true}); code != 200 || out["started"] != true {
		t.Fatalf("run anyway: %d %v", code, out)
	}
	// Checks and installs are on the record with what they were for; a check
	// the rules let run is not.
	purposes := map[string]int{}
	s.en.Log().Read(context.Background(), 0, func(e events.Event) error {
		var g struct{ Purpose, Verification string }
		if e.Type == "HandGate" && json.Unmarshal(e.Payload, &g) == nil && g.Verification == "v4" {
			purposes[g.Purpose]++
		}
		return nil
	})
	if purposes["check"] != 2 || purposes["install"] != 1 || purposes["run"] != 1 { // the check asked, then allowed once
		t.Fatalf("hand gates by purpose = %v", purposes)
	}

	// Something to open: once what it needs is there, the app opens it.
	s.verification("v5", map[string]any{"title": "看報告", "kind": "open", "open": "report.html", "where": "報告"})
	if code, out := s.call("POST", "/verifications/v5/run", nil); code != 200 || out["open"] != true {
		t.Fatalf("open: %d %v", code, out)
	}

	// A failed run is read by the AI: something missing becomes one more need.
	s.dx.mu.Lock()
	s.dx.answer = `{"cause": "missing", "summary": "找不到 frob 指令", "missing": [
		{"what": "frob", "check": "frobcheck --version", "install": "npm install -g frob", "how": "到 frob.dev 下載"},
		{"what": "危險的", "check": "", "install": "git pull", "how": ""}]}`
	s.dx.mu.Unlock()
	s.verification("v6", map[string]any{"title": "會失敗", "kind": "command", "command": "go build ./nothing-here", "where": "輸出"})
	if code, out := s.call("POST", "/verifications/v6/run", nil); code != 200 || out["started"] != true {
		t.Fatalf("run v6: %d %v", code, out)
	}
	s.runs.Wait("v6", 60*time.Second)
	var dx map[string]any
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		run, _ := s.item("v6")["run"].(map[string]any)
		if dx, _ = run["diagnosis"].(map[string]any); dx != nil && dx["looking"] != true {
			break
		}
	}
	missing, _ := dx["missing"].([]any)
	if dx["cause"] != "missing" || dx["summary"] != "找不到 frob 指令" || len(missing) != 2 {
		t.Fatalf("diagnosis = %v", dx)
	}
	if bad := missing[1].(map[string]any); bad["install"] != nil { // the rules would never run it
		t.Fatalf("a refused install was kept: %v", bad)
	}
	s.dx.mu.Lock()
	prompt := s.dx.prompts[len(s.dx.prompts)-1]
	s.dx.mu.Unlock()
	if !strings.Contains(prompt, "go build ./nothing-here") || !strings.Contains(prompt, "結束代碼") {
		t.Fatalf("diagnosis prompt:\n%s", prompt)
	}
	// The AI's suggestion is installed like the builder's (index after them).
	if _, out := s.call("POST", "/verifications/v6/requires/0/install", nil); out["ask"] == nil {
		t.Fatalf("installing the AI's suggestion: %v", out)
	}
	// The call is on the record, on the verification's tail.
	transcripts := 0
	s.en.Log().Read(context.Background(), 0, func(e events.Event) error {
		if e.Type == flowapi.EventTranscript && bytes.Contains(e.Payload, []byte(`"subject":"v6"`)) {
			transcripts++
		}
		return nil
	})
	if transcripts != 1 {
		t.Fatalf("transcripts of the diagnosis = %d", transcripts)
	}
	// Running it again starts over.
	s.call("POST", "/verifications/v6/run", nil)
	if run, _ := s.item("v6")["run"].(map[string]any); run["diagnosis"] != nil && run["diagnosis"].(map[string]any)["cause"] == "missing" {
		t.Fatalf("an old diagnosis on a new run: %v", run)
	}
}
