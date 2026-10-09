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
