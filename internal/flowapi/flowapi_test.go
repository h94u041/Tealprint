package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// planner answers with a question first, then (after the answer) a clean proposal.
type planner struct {
	mu      sync.Mutex
	calls   int
	prompts []string
}

func (p *planner) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.prompts = append(p.prompts, req.Messages[0].Text)
	questions := `[{"text": "暴擊倍率是固定還是看武器？", "options": ["固定 2 倍", "看武器"]}]`
	if p.calls > 1 {
		questions = `[]`
	}
	return llm.Response{Text: `{"goal": "支援暴擊", "risk": "low",
		"items": [{"block": "B1", "degree": "small", "summary": "加入暴擊", "targetStatus": "constructed"}],
		"newBlocks": [], "newDependencies": [], "doneWhen": ["暴擊時傷害加倍"],
		"questions": ` + questions + `, "gaps": []}`, Model: "fake"}, nil
}

type builder struct{ root string }

func (b builder) Name() string { return "fake" }
func (b builder) Build(_ context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	on(build.Action{Kind: "tool", Tool: "Write", Summary: "src/combat/crit.ts"})
	os.WriteFile(filepath.Join(b.root, "src", "combat", "crit.ts"), []byte("export const crit = 2;\n"), 0o644)
	on(build.Action{Kind: "mark", Blocks: []string{"combat"}, Mark: &build.Mark{Op: build.OpAdd, Path: "src/combat/crit.ts", Detail: "export const crit = 2;"}})
	return build.Outcome{Summary: "done"}, nil
}

type oneProject struct{ rt api.Runtime }

func (o oneProject) List() []api.ProjectInfo { return []api.ProjectInfo{{ID: "p"}} }
func (o oneProject) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, nil
}
func (o oneProject) Runtime(context.Context, string) (api.Runtime, error) { return o.rt, nil }

func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src", "combat"), 0o755)
	os.WriteFile(filepath.Join(dir, "src", "combat", "damage.ts"), []byte("export const d = 1;\n"), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	return dir
}

func TestTheWholeLoop(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "partial", "missing": []string{"暴擊"}}}),
		mk(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		{Type: engine.CreateEdge, Payload: edge},
	}); err != nil {
		t.Fatal(err)
	}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	pl := &planner{}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	call := func(method, path, token string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	flow := func() map[string][]map[string]any {
		_, raw := call("GET", "/flow", "user", nil)
		out := map[string][]map[string]any{}
		for k, v := range raw {
			for _, x := range v.([]any) {
				out[k] = append(out[k], x.(map[string]any))
			}
		}
		return out
	}
	attr := func(n map[string]any, k string) any { return n["attrs"].(map[string]any)[k] }
	waitFor := func(what string, ok func(map[string][]map[string]any) bool) map[string][]map[string]any {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			f := flow()
			if ok(f) {
				return f
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s: %+v", what, flow())
		return nil
	}

	// 1. The user's words become a request; planning runs in the background.
	if code, _ := call("POST", "/requests", "user", map[string]string{"text": "加入暴擊"}); code != 200 {
		t.Fatalf("request: %d", code)
	}
	f := waitFor("first proposal", func(f map[string][]map[string]any) bool {
		return len(f["changeSets"]) == 1 && len(f["questions"]) == 1
	})
	first := f["changeSets"][0]
	if attr(first, "status") != policy.StatusWaiting {
		t.Fatalf("first proposal status = %v", attr(first, "status"))
	}
	if !strings.Contains(pl.prompts[0], "戰鬥（部分施工）") {
		t.Errorf("planner prompt lacks the blueprint:\n%s", pl.prompts[0])
	}

	// 2. A proposal with an open question cannot be approved.
	if code, _ := call("POST", "/changesets/"+first["id"].(string)+"/approve", "user", nil); code != http.StatusConflict {
		t.Fatalf("approve with open question: %d", code)
	}
	// 3. Answer, re-plan.
	q := f["questions"][0]
	if code, _ := call("POST", "/questions/"+q["id"].(string)+"/answer", "user", map[string]string{"answer": "固定 2 倍"}); code != 200 {
		t.Fatal("answer failed")
	}
	if code, _ := call("POST", "/changesets/"+first["id"].(string)+"/replan", "user", nil); code != 200 {
		t.Fatal("replan failed")
	}
	f = waitFor("second proposal", func(f map[string][]map[string]any) bool { return len(f["changeSets"]) == 2 })
	second := f["changeSets"][0]
	if attr(second, "status") != policy.StatusProposed || attr(f["changeSets"][1], "status") != policy.StatusSuperseded {
		t.Fatalf("after replan: %v / %v", attr(second, "status"), attr(f["changeSets"][1], "status"))
	}
	if !strings.Contains(pl.prompts[1], "答：固定 2 倍") {
		t.Errorf("re-plan prompt lacks the answer")
	}

	// 4. The builder cannot approve its own work; the user can.
	builderToken := s.IssueToken(events.ActorClaudeCode, "p")
	if code, _ := call("POST", "/changesets/"+second["id"].(string)+"/approve", builderToken, nil); code != http.StatusForbidden {
		t.Fatalf("builder approved: %d", code)
	}
	if code, out := call("POST", "/changesets/"+second["id"].(string)+"/approve", "user", nil); code != 200 || out["building"] != true {
		t.Fatalf("approve: %d %v", code, out)
	}
	f = waitFor("construction", func(f map[string][]map[string]any) bool {
		for _, cs := range f["changeSets"] {
			if cs["id"] == second["id"] {
				return attr(cs, "status") == policy.StatusBuilt
			}
		}
		return false
	})

	// 5. Confirm; the block becomes constructed.
	if code, _ := call("POST", "/changesets/"+second["id"].(string)+"/confirm", "user", nil); code != 200 {
		t.Fatal("confirm failed")
	}
	if d, _ := en.Projection().Detail("combat"); d.Node.Attrs["status"] != "constructed" {
		t.Errorf("block status = %v", d.Node.Attrs["status"])
	}

	// 6. The block shows what was really done to it.
	get := func(path string) []byte {
		req, _ := http.NewRequest("GET", srv.URL+"/v1/projects/p"+path, nil)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return body
	}
	var marks []map[string]any
	json.Unmarshal(get("/blocks/combat/marks"), &marks)
	if len(marks) != 1 || marks[0]["goal"] != "支援暴擊" || marks[0]["mark"].(map[string]any)["path"] != "src/combat/crit.ts" {
		t.Fatalf("marks = %v", marks)
	}
	if got := string(get("/objects/" + marks[0]["mark"].(map[string]any)["detail"].(string))); got != "export const crit = 2;" {
		t.Errorf("mark detail = %q", got)
	}

	// 7. Marked again to another block, the change is shared: removing combat asks first.
	mk2, _ := json.Marshal(map[string]any{"id": "ui", "type": "Block", "attrs": map[string]any{"name": "介面", "status": "planned"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: mk2}}); err != nil {
		t.Fatal(err)
	}
	seq := int64(marks[0]["seq"].(float64))
	if code, _ := call("POST", fmt.Sprintf("/marks/%d/blocks", seq), "user", map[string]any{"blocks": []string{"ui"}}); code != 200 {
		t.Fatalf("mark again: %d", code)
	}
	if code, _ := call("POST", "/blocks/combat/remove", builderToken, nil); code != http.StatusForbidden {
		t.Fatalf("builder removed a block: %d", code)
	}
	code, out := call("POST", "/blocks/combat/remove", "user", nil)
	if code != 200 || out["removed"] != false || out["question"] == "" {
		t.Fatalf("remove combat = %d %v", code, out)
	}
	if code, _ := call("POST", "/questions/"+out["question"].(string)+"/answer", "user", map[string]string{"answer": build.RemovalKeep}); code != 200 {
		t.Fatal("answer removal failed")
	}
	if _, ok := en.Projection().Detail("combat"); !ok {
		t.Fatal("combat was removed although the user kept it")
	}
	if code, out := call("POST", "/blocks/ui/remove", "user", nil); code != 200 || out["removed"] != false {
		t.Fatalf("ui shares the change with combat, so removing it asks too: %d %v", code, out)
	}

	// 8. CRUD over one change: label it, then take it back (shared: confirm first).
	if code, _ := call("POST", fmt.Sprintf("/marks/%d/label", seq), "user", map[string]string{"label": "暴擊倍率", "note": "先用 2"}); code != 200 {
		t.Fatalf("label: %d", code)
	}
	if code, out := call("POST", fmt.Sprintf("/marks/%d/revert", seq), "user", map[string]any{}); code != http.StatusConflict || out["check"] == nil {
		t.Fatalf("revert a shared change without confirm = %d %v", code, out)
	}
	if code, out := call("POST", fmt.Sprintf("/marks/%d/revert", seq), "user", map[string]any{"confirm": true}); code != 200 {
		t.Fatalf("revert = %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "combat", "crit.ts")); err == nil {
		t.Error("the reverted file is still there")
	}
	json.Unmarshal(get("/blocks/combat/marks"), &marks)
	if m := marks[len(marks)-1]["mark"].(map[string]any); m["label"] != "暴擊倍率" || m["reverted"] != true {
		t.Errorf("after label and revert: %v", m)
	}

	// 9. Memory and policy.
	if code, _ := call("POST", "/memory", "user", map[string]any{"type": "FutureDirection", "text": "未來要支援 PvP", "blocks": []string{"combat"}}); code != 200 {
		t.Fatal("add memory failed")
	}
	if code, _ := call("POST", "/memory", "user", map[string]any{"type": "Wish", "text": "x"}); code != 400 {
		t.Fatal("unknown memory type accepted")
	}
	_, pol := call("GET", "/policy", "user", nil)
	for _, p := range pol["points"].([]any) {
		pt := p.(map[string]any)
		if pt["key"] == "changeset" && pt["effective"] != "always" {
			t.Errorf("without rollback the ChangeSet point must be 'always', got %v", pt["effective"])
		}
	}
}

// scripted answers each planning call with the next response.
type scripted struct {
	mu      sync.Mutex
	texts   []string
	calls   int
	prompts []string
}

func (p *scripted) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.texts[min(p.calls, len(p.texts)-1)]
	p.calls++
	p.prompts = append(p.prompts, req.Messages[0].Text)
	return llm.Response{Text: t, Model: "fake"}, nil
}

// next sets what the planner answers from now on.
func (p *scripted) next(texts ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.texts, p.calls = texts, 0
}

func (p *scripted) lastPrompt() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prompts[len(p.prompts)-1]
}

// "施工" on a block (spec 13.1): the click is the approval. A clean proposal
// is built at once; questions come first when there are any; a proposal that
// reaches outside the block waits for an explicit approval.
func TestBuildOnBlock(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "planned"}}),
		mk(map[string]any{"id": "ui", "type": "Block", "attrs": map[string]any{"name": "介面", "status": "planned"}}),
		mk(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		{Type: engine.CreateEdge, Payload: edge},
	}); err != nil {
		t.Fatal(err)
	}
	proposal := func(items, questions string) string {
		return `{"goal": "施工", "risk": "low", "items": ` + items + `, "newBlocks": [], "newDependencies": [],
			"doneWhen": ["可以用"], "questions": ` + questions + `, "gaps": []}`
	}
	one := `[{"block": "B1", "degree": "small", "summary": "做出來", "targetStatus": "constructed"}]`
	both := `[{"block": "B1", "degree": "small", "summary": "做出來", "targetStatus": "constructed"},
		{"block": "B2", "degree": "small", "summary": "也改", "targetStatus": "constructed"}]`
	pl := &scripted{texts: []string{
		proposal(one, `[{"text": "這個建議已經過時：要照原本的設計嗎？", "options": ["照原本", "改成新的"]}]`),
		proposal(one, `[]`),
		proposal(both, `[]`),
	}}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	changeSets := func() []map[string]any {
		_, raw := call("GET", "/flow", nil)
		var out []map[string]any
		for _, x := range raw["changeSets"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	attrs := func(n map[string]any) map[string]any { return n["attrs"].(map[string]any) }
	waitFor := func(what string, ok func([]map[string]any) bool) []map[string]any {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if cs := changeSets(); ok(cs) {
				return cs
			}
		}
		t.Fatalf("timed out waiting for %s: %+v", what, changeSets())
		return nil
	}

	// 施工 needs the block it is for.
	if code, _ := call("POST", "/requests", map[string]any{"text": "施工", "build": true}); code != http.StatusBadRequest {
		t.Fatalf("build without scope: %d", code)
	}

	// 1. An outdated suggestion: 施工 becomes a question first.
	if code, _ := call("POST", "/requests", map[string]any{"text": "施工「戰鬥」", "scope": []string{"combat"}, "build": true}); code != 200 {
		t.Fatalf("request: %d", code)
	}
	cs := waitFor("the question", func(cs []map[string]any) bool { return len(cs) == 1 })
	if attrs(cs[0])["status"] != policy.StatusWaiting {
		t.Fatalf("with a question the proposal must wait: %v", attrs(cs[0])["status"])
	}
	_, raw := call("GET", "/flow", nil)
	q := raw["questions"].([]any)[0].(map[string]any)
	call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "照原本"})

	// 2. Answered and sent: that is 施工. The re-plan is approved and built without another click.
	if code, _ := call("POST", "/changesets/"+cs[0]["id"].(string)+"/replan", nil); code != 200 {
		t.Fatal("replan failed")
	}
	cs = waitFor("the construction", func(cs []map[string]any) bool {
		return len(cs) == 2 && (attrs(cs[0])["status"] == policy.StatusBuilt || attrs(cs[0])["status"] == policy.StatusFailed)
	})
	if attrs(cs[0])["status"] != policy.StatusBuilt {
		t.Fatalf("施工 did not build: %v %v", attrs(cs[0])["status"], attrs(cs[0])["error"])
	}

	questions := func() []map[string]any {
		_, raw := call("GET", "/flow", nil)
		var out []map[string]any
		for _, x := range raw["questions"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	open := func(kind string) map[string]any {
		for _, q := range questions() {
			if attrs(q)["kind"] == kind && attrs(q)["status"] == "open" {
				return q
			}
		}
		return nil
	}
	waitQuestion := func(kind string) map[string]any {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if q := open(kind); q != nil {
				return q
			}
		}
		t.Fatalf("no open %s question; flow: %+v", kind, changeSets())
		return nil
	}
	answer := func(q map[string]any, a string) {
		t.Helper()
		if code, out := call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": a}); code != 200 {
			t.Fatalf("answer %q: %d %v", a, code, out)
		}
	}
	builtNow := func(what string, n int) []map[string]any {
		return waitFor(what, func(cs []map[string]any) bool {
			return len(cs) == n && (attrs(cs[0])["status"] == policy.StatusBuilt || attrs(cs[0])["status"] == policy.StatusFailed)
		})
	}
	build := func() {
		call("POST", "/requests", map[string]any{"text": "施工「介面」", "scope": []string{"ui"}, "build": true})
	}

	// 3. Reaching other features: a question, not a silent approval.
	pl.next(proposal(both, `[]`))
	build()
	q = waitQuestion("build_outside")
	if !strings.Contains(fmt.Sprint(attrs(q)["text"]), "戰鬥") {
		t.Fatalf("the question names the other feature: %v", attrs(q)["text"])
	}
	// "This block only": planned again for the block alone.
	answer(q, "只做這個積木（其他的改成虛線積木）")
	q = waitQuestion("build_outside") // the fake planner still reaches out
	if !strings.Contains(pl.lastPrompt(), "只完成鎖定的積木本身") {
		t.Errorf("the re-plan was not told to keep to the block")
	}
	answer(q, "取消")
	waitFor("the cancelled proposal", func(cs []map[string]any) bool { return attrs(cs[0])["status"] == policy.StatusRejected })

	// The planner may judge a change outside the block small: then it tells instead of asking.
	minor := `[{"block": "B1", "degree": "small", "summary": "做出來", "targetStatus": "constructed", "minor": "只改一行共用設定"},
		{"block": "B2", "degree": "small", "summary": "也改", "targetStatus": "constructed", "minor": "只改一行共用設定"}]`
	pl.next(proposal(minor, `[]`))
	n0 := len(changeSets()) + 1
	build()
	cs = builtNow("the judged construction", n0)
	if !strings.Contains(fmt.Sprint(attrs(cs[0])["notice"]), "只改一行共用設定") || open("build_outside") != nil {
		t.Fatalf("judged small: no question, the reason shown: %v", attrs(cs[0])["notice"])
	}
	pl.next(proposal(both, `[]`))

	// Going on builds it; after three times TealPrint has learned and only tells.
	for i := 0; i < 3; i++ {
		n := len(changeSets()) + 1
		build()
		answer(waitQuestion("build_outside"), "照樣施工（包含這些功能）")
		if cs := builtNow("going on", n); attrs(cs[0])["status"] != policy.StatusBuilt {
			t.Fatalf("going on did not build: %v", attrs(cs[0])["status"])
		}
	}
	n := len(changeSets()) + 1
	build()
	cs = builtNow("the learned construction", n)
	if !strings.Contains(fmt.Sprint(attrs(cs[0])["notice"]), "沒有問你") || open("build_outside") != nil {
		t.Fatalf("learned: no question, a notice: %v", attrs(cs[0])["notice"])
	}

	// 4. Major or high risk: the block alone first; the rest becomes dashed
	// blocks, and TealPrint asks whether to keep them.
	risky := `{"goal": "大改", "risk": "high", "items": ` + one + `, "newBlocks": [], "newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	narrowed := `{"goal": "只做戰鬥", "risk": "low", "items": ` + one + `,
		"newBlocks": [{"ref": "N1", "name": "音效", "description": "之後再做", "parent": "", "files": [], "status": "planned"}],
		"newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	pl.next(risky, narrowed)
	n = len(changeSets()) + 2 // the risky proposal, then the narrowed one
	call("POST", "/requests", map[string]any{"text": "施工「戰鬥」", "scope": []string{"combat"}, "build": true})
	cs = builtNow("the narrowed construction", n)
	if attrs(cs[0])["status"] != policy.StatusBuilt || attrs(cs[1])["status"] != policy.StatusSuperseded {
		t.Fatalf("narrowed: %v / %v", attrs(cs[0])["status"], attrs(cs[1])["status"])
	}
	q = waitQuestion("build_scope")
	if !strings.Contains(fmt.Sprint(attrs(q)["text"]), "音效") {
		t.Fatalf("the scope question names the dashed block: %v", attrs(q)["text"])
	}
	exists := func(name string) bool {
		found := false
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			for _, n := range g.Nodes() {
				if n.Type == "Block" && n.Attrs["name"] == name {
					found = true
				}
			}
		})
		return found
	}
	if !exists("音效") {
		t.Fatal("the dashed block was not made")
	}
	answer(q, "不要，移除這些虛線積木")
	if exists("音效") {
		t.Fatal("the dashed block is still there after removing it")
	}

	// 5. An ordinary request is never approved by itself.
	pl.next(proposal(one, `[]`))
	n = len(changeSets()) + 1
	if code, _ := call("POST", "/requests", map[string]any{"text": "看看就好", "scope": []string{"combat"}}); code != 200 {
		t.Fatal("plain request failed")
	}
	cs = waitFor("the plain proposal", func(cs []map[string]any) bool { return len(cs) == n })
	time.Sleep(200 * time.Millisecond)
	if st := attrs(changeSets()[0])["status"]; st != policy.StatusProposed {
		t.Fatalf("a plain request must wait for approval, got %v", st)
	}
}

// Changes made outside TealPrint are confirmed before the next construction
// (spec 9, R7): one question per block; recorded as "外部修改" marks (the
// diff, rollable on its own) or rolled back; learned after three times.
func TestExternalChangesAreConfirmedBeforeBuilding(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}}),
		mk(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		{Type: engine.CreateEdge, Payload: edge},
	}); err != nil {
		t.Fatal(err)
	}
	pl := &scripted{texts: []string{`{"goal": "施工", "risk": "low", "items": [{"block": "B1", "degree": "small", "summary": "做", "targetStatus": "constructed"}],
		"newBlocks": [], "newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`}}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	flow := func(k string) []map[string]any {
		_, raw := call("GET", "/flow", nil)
		var out []map[string]any
		for _, x := range raw[k].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	attrs := func(n map[string]any) map[string]any { return n["attrs"].(map[string]any) }
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s: %+v", what, flow("changeSets"))
	}
	newestBuilt := func(n int) bool {
		cs := flow("changeSets")
		return len(cs) == n && attrs(cs[0])["status"] == policy.StatusBuilt
	}
	openExternal := func() map[string]any {
		for _, q := range flow("questions") {
			if attrs(q)["kind"] == "external" && attrs(q)["status"] == "open" {
				return q
			}
		}
		return nil
	}
	build1 := func() {
		call("POST", "/requests", map[string]any{"text": "施工「戰鬥」", "scope": []string{"combat"}, "build": true})
	}
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	write := func(rel, content string) {
		os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o644)
	}

	// The first construction: what was there before is the baseline, not external.
	build1()
	until("the first construction", func() bool { return newestBuilt(1) })
	if openExternal() != nil {
		t.Fatal("code that was there before TealPrint is not an external change")
	}

	// Someone edits a file and adds one outside TealPrint.
	write("src/combat/damage.ts", "export const d = 2;\n")
	write("src/combat/extra.ts", "export const extra = true;\n")
	build1()
	var q map[string]any
	until("the question about external changes", func() bool { q = openExternal(); return q != nil })
	text := fmt.Sprint(attrs(q)["text"])
	if !strings.Contains(text, "戰鬥") || !strings.Contains(text, "damage.ts") || !strings.Contains(text, "extra.ts") {
		t.Fatalf("one question for the block, naming the changes: %s", text)
	}
	if cs := flow("changeSets"); attrs(cs[0])["status"] != policy.StatusApproved || attrs(cs[0])["waitingExternal"] != true {
		t.Fatalf("the construction waits for the answer: %v", attrs(cs[0]))
	}
	call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "記下來（是這個積木的改動）"})
	until("the construction after recording", func() bool { return newestBuilt(2) })
	marks, _ := build.ReadMarks(context.Background(), en.Log())
	var ext []build.MarkRecord
	for _, m := range marks {
		if m.Fields["external"] == true {
			ext = append(ext, m)
		}
	}
	if len(ext) != 2 || ext[0].Actor != events.ActorUser || ext[0].Blocks[0] != "combat" {
		t.Fatalf("external marks = %+v", ext)
	}
	var damage build.MarkRecord
	for _, m := range ext {
		if m.Path() == "src/combat/damage.ts" {
			damage = m
		}
	}
	if !strings.Contains(fmt.Sprint(damage.Fields["preview"]), "+export const d = 2;") {
		t.Errorf("the mark is the diff: %v", damage.Fields["preview"])
	}

	// One external change can be rolled back on its own.
	if code, out := call("POST", "/marks/"+strconv.FormatInt(damage.Seq, 10)+"/revert", nil); code != 200 {
		t.Fatalf("revert the external change: %d %v", code, out)
	}
	if got := read("src/combat/damage.ts"); got != "export const d = 1;\n" {
		t.Fatalf("after rolling back: %q", got)
	}
	if read("src/combat/extra.ts") == "" {
		t.Fatal("the other external change was rolled back too")
	}

	// "Changed by mistake": the files go back to how TealPrint left them.
	write("src/combat/damage.ts", "export const d = 9;\n")
	build1()
	until("the next question", func() bool { q = openExternal(); return q != nil })
	call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "改錯了，回滾成 TealPrint 上次留下的樣子"})
	until("the construction after rolling back", func() bool { return newestBuilt(3) })
	if got := read("src/combat/damage.ts"); got != "export const d = 1;\n" {
		t.Fatalf("rolled back to: %q", got)
	}

	// Recording three times teaches TealPrint; then it records by itself and says so.
	for i := 0; i < 3; i++ {
		write("src/combat/damage.ts", fmt.Sprintf("export const d = %d;\n", 10+i))
		build1()
		until("a question", func() bool { q = openExternal(); return q != nil })
		call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "記下來（是這個積木的改動）"})
		until("the construction", func() bool { return newestBuilt(4 + i) })
	}
	write("src/combat/damage.ts", "export const d = 20;\n")
	build1()
	until("the learned construction", func() bool { return newestBuilt(7) })
	cs := flow("changeSets")
	if openExternal() != nil || !strings.Contains(fmt.Sprint(attrs(cs[0])["notice"]), "沒有問你") {
		t.Fatalf("learned: no question, a notice: %v", attrs(cs[0])["notice"])
	}
}

// docModel answers by what is asked: document questions, the document, or a plan.
type docModel struct{ mu sync.Mutex }

func (m *docModel) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	props, _ := req.Schema["properties"].(map[string]any)
	switch {
	case props["markdown"] != nil:
		return llm.Response{Text: `{"markdown": "# 遊戲\n\n## 目的\n給朋友玩。\n", "blocks": ["B1"]}`}, nil
	case props["summary"] != nil:
		return llm.Response{Text: `{"summary": "一個遊戲", "questions": [{"text": "給誰玩？", "options": ["朋友", "公開"]}]}`}, nil
	}
	return llm.Response{Text: `{"goal": "施工", "risk": "low", "items": [{"block": "B1", "degree": "small", "summary": "做", "targetStatus": "constructed"}],
		"newBlocks": [], "newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`}, nil
}

// Construction waits for the working document (spec 7): ask, answer, it is
// written; an edit to it can become a construction.
func TestWorkingDocumentComesFirst(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:           func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:           &docModel{},
		Runner:            &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background:        context.Background(),
		RequireProjectDoc: true,
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	list := func(k string) []map[string]any {
		path := "/flow"
		if k == "documents" {
			path = "/docs"
		}
		_, raw := call("GET", path, nil)
		var out []map[string]any
		for _, x := range raw[k].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	openQ := func(kind string) map[string]any {
		for _, q := range list("questions") {
			a := q["attrs"].(map[string]any)
			if a["kind"] == kind && a["status"] == "open" {
				return q
			}
		}
		return nil
	}

	// No document yet: a proposal can be made, but not built.
	call("POST", "/requests", map[string]any{"text": "加入暴擊"})
	until("the proposal", func() bool { return len(list("changeSets")) == 1 })
	cs := list("changeSets")[0]
	if code, out := call("POST", "/changesets/"+cs["id"].(string)+"/approve", nil); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out["error"]), "工作文檔") {
		t.Fatalf("building without a working document: %d %v", code, out)
	}

	// Questions first; answering the last one writes the document.
	call("POST", "/docs/project/ask", nil)
	var q map[string]any
	until("the document's question", func() bool { q = openQ("doc"); return q != nil })
	call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "朋友"})
	until("the written document", func() bool {
		d := list("documents")
		return len(d) == 1 && d[0]["status"] == "written" && strings.Contains(fmt.Sprint(d[0]["content"]), "給朋友玩")
	})
	doc := list("documents")[0]
	if doc["path"] != ".tealprint/project.md" || len(doc["blocks"].([]any)) != 1 {
		t.Fatalf("document = %v", doc)
	}

	// Now the construction can start.
	if code, out := call("POST", "/changesets/"+cs["id"].(string)+"/approve", nil); code != 200 {
		t.Fatalf("approve with the document: %d %v", code, out)
	}
	until("the construction", func() bool {
		c := list("changeSets")[0]["attrs"].(map[string]any)
		return c["status"] == policy.StatusBuilt
	})
	if openQ("external") != nil {
		t.Fatal("the document TealPrint wrote is not an external change")
	}

	// The user edits the document in TealPrint: asked whether to build from it.
	if code, _ := call("PUT", "/docs/"+doc["id"].(string), map[string]string{"content": "# 遊戲\n\n## 目的\n公開發行。\n"}); code != 200 {
		t.Fatal("save failed")
	}
	until("the question about the edit", func() bool { q = openQ("doc_changed"); return q != nil })
	if !strings.Contains(fmt.Sprint(q["attrs"].(map[string]any)["diff"]), "+公開發行。") {
		t.Errorf("the question carries the diff: %v", q["attrs"])
	}
	before := len(list("requests"))
	call("POST", "/questions/"+q["id"].(string)+"/answer", map[string]string{"answer": "依照修改提出施工"})
	until("the request from the edit", func() bool { return len(list("requests")) == before+1 })
	if text := fmt.Sprint(list("requests")[0]["attrs"].(map[string]any)["text"]); !strings.Contains(text, "公開發行") {
		t.Errorf("the request carries the edit: %s", text)
	}
	// An edit made to the file outside TealPrint is the user's version too.
	os.WriteFile(filepath.Join(root, ".tealprint", "project.md"), []byte("# 遊戲\n\n## 目的\n公開發行，支援手機。\n"), 0o644)
	until("the outside edit", func() bool {
		d := list("documents")
		return d[0]["version"].(float64) == 3 && openQ("doc_changed") != nil
	})
}

// A working document already in the folder counts at once, even before
// anyone opened the documents (for example TealPrint's own, or a clone).
func TestAnExistingWorkingDocumentLetsConstructionStart(t *testing.T) {
	root := gitRepo(t)
	os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755)
	os.WriteFile(filepath.Join(root, ".tealprint", "project.md"), []byte("# 已經寫好的工作文檔\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:           func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:           &docModel{},
		Runner:            &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background:        context.Background(),
		RequireProjectDoc: true,
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	post := func(path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		json.NewEncoder(&buf).Encode(body)
		req, _ := http.NewRequest("POST", srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	post("/requests", map[string]any{"text": "加入暴擊"})
	var csID string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && csID == ""; time.Sleep(50 * time.Millisecond) {
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			for _, n := range g.Nodes() {
				if n.Type == "ChangeSet" && n.Attrs["status"] == policy.StatusProposed {
					csID = n.ID
				}
			}
		})
	}
	if code, out := post("/changesets/"+csID+"/approve", nil); code != 200 {
		t.Fatalf("approve with a document in the folder: %d %v", code, out)
	}
}

// Confirmation levels in force (spec 5.2, E10–E13): a proposal that is not
// major starts by itself; answers move the level; a result that is not major
// stays provisional until construction goes on; the Focus is always asked.
func TestConfirmationLevels(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}}),
		mk(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}}),
		{Type: engine.CreateEdge, Payload: edge},
	}); err != nil {
		t.Fatal(err)
	}
	small := `{"goal": "小改", "risk": "low", "items": [{"block": "B1", "degree": "small", "summary": "做"}], "newBlocks": [], "newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	big := `{"goal": "大改", "risk": "high", "items": [{"block": "B1", "degree": "major", "summary": "重寫"}], "newBlocks": [], "newDependencies": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	pl := &scripted{texts: []string{small}}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
		Safety:     policy.SafetyNet{BlockRollback: true},
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, srv.URL+"/v1/projects/p"+path, &buf)
		req.Header.Set("Authorization", "Bearer user")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	sets := func() []map[string]any {
		_, raw := call("GET", "/flow", nil)
		var out []map[string]any
		for _, x := range raw["changeSets"].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	a := func(n map[string]any) map[string]any { return n["attrs"].(map[string]any) }
	until := func(what string, ok func([]map[string]any) bool) []map[string]any {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if cs := sets(); ok(cs) {
				return cs
			}
		}
		t.Fatalf("timed out waiting for %s: %+v", what, sets())
		return nil
	}
	level := func(point string) string {
		_, raw := call("GET", "/policy", nil)
		for _, x := range raw["points"].([]any) {
			if p := x.(map[string]any); p["key"] == point {
				return p["effective"].(string)
			}
		}
		return ""
	}
	if level("changeset") != "if_major" || level("result") != "if_major" {
		t.Fatalf("defaults: %s %s", level("changeset"), level("result"))
	}

	// 1. Not major: it starts by itself, and the result stays provisional.
	call("POST", "/requests", map[string]any{"text": "小改"})
	cs := until("the automatic construction", func(cs []map[string]any) bool {
		return len(cs) == 1 && a(cs[0])["status"] == policy.StatusBuilt && a(cs[0])["provisionalResult"] != nil
	})
	if !strings.Contains(fmt.Sprint(a(cs[0])["notice"]), "自動開始施工") {
		t.Errorf("notice = %v", a(cs[0])["notice"])
	}
	first := cs[0]["id"].(string)

	// 2. Major: it waits; approving it is feedback. The next construction
	// makes the provisional result definite.
	approveBig := func(n int) {
		t.Helper()
		pl.next(big)
		call("POST", "/requests", map[string]any{"text": "大改"})
		cs := until("the major proposal", func(cs []map[string]any) bool { return len(cs) == n && a(cs[0])["status"] == policy.StatusProposed })
		if code, _ := call("POST", "/changesets/"+cs[0]["id"].(string)+"/approve", nil); code != 200 {
			t.Fatal("approve failed")
		}
		until("the major construction", func(cs []map[string]any) bool { return len(cs) == n && a(cs[0])["status"] == policy.StatusBuilt })
	}
	approveBig(2)
	for _, c := range sets() {
		if c["id"] == first && a(c)["status"] != policy.StatusConfirmed {
			t.Errorf("the provisional result was not made definite: %v", a(c)["status"])
		}
	}
	// A major result waits for you (it is not provisional).
	if a(sets()[0])["provisionalResult"] != nil {
		t.Error("a major result was left provisional")
	}

	// 3. Three approvals in a row relax the level one step, with a notice.
	approveBig(3)
	approveBig(4)
	if level("changeset") != "notify" {
		t.Fatalf("after three approvals: %s", level("changeset"))
	}
	if !strings.Contains(fmt.Sprint(a(sets()[0])["policyChange"]), "事後提示") {
		t.Errorf("the change is told: %v", a(sets()[0])["policyChange"])
	}

	// 4. Refusing tightens it again; and you can put it back yourself.
	pl.next(big)
	call("PUT", "/policy/changeset", map[string]any{"level": "always"})
	call("POST", "/requests", map[string]any{"text": "再大改"})
	cs = until("the proposal", func(cs []map[string]any) bool { return len(cs) == 5 && a(cs[0])["status"] == policy.StatusProposed })
	call("POST", "/changesets/"+cs[0]["id"].(string)+"/reject", nil)
	if level("changeset") != "always" {
		t.Errorf("after refusing at always: %s", level("changeset"))
	}
	call("POST", "/policy/changeset/reset", nil)
	if level("changeset") != "if_major" {
		t.Errorf("after reset: %s", level("changeset"))
	}
	if code, out := call("PUT", "/policy/rollback", map[string]any{"level": "never"}); code == 200 {
		t.Errorf("a locked point changed: %v", out)
	}
	if code, out := call("PUT", "/policy/retry", map[string]any{"level": "never"}); code == 200 {
		t.Errorf("a point the flow does not read changed: %v", out)
	}

	// 5. The Focus is always asked: a request locked to the block makes it Focus.
	pl.next(small)
	call("POST", "/requests", map[string]any{"text": "看一下戰鬥", "scope": []string{"combat"}})
	until("the scoped proposal", func(cs []map[string]any) bool { return len(cs) == 6 })
	pl.next(small)
	call("POST", "/requests", map[string]any{"text": "另一個小改"})
	cs = until("the held proposal", func(cs []map[string]any) bool { return len(cs) == 7 && a(cs[0])["held"] != nil })
	if a(cs[0])["status"] != policy.StatusProposed || !strings.Contains(fmt.Sprint(a(cs[0])["held"]), "Focus") {
		t.Fatalf("touching the Focus: %v %v", a(cs[0])["status"], a(cs[0])["held"])
	}
}
