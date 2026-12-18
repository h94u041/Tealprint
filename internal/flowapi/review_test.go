package flowapi_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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

// reviewingPlanner plans with a check that the rules will ask about, and answers a
// review as a reviewer would. It keeps what the reviewer was shown.
type reviewingPlanner struct {
	mu     sync.Mutex
	review string
}

func (p *reviewingPlanner) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	if req.Task == llm.TaskVerify {
		p.mu.Lock()
		p.review = req.Messages[0].Text
		p.mu.Unlock()
		return llm.Response{Text: `{"items":[{"code":"D1","verdict":"conformant","why":"改了傷害計算","evidence":[{"source":"src/combat/damage.ts","quote":"第一個"}]}],"unexplained":[]}`, Model: "fake"}, nil
	}
	text := req.Messages[0].Text
	goal := text[strings.Index(text, "## 需求\n")+len("## 需求\n"):]
	goal = goal[:strings.Index(goal, "\n")]
	return llm.Response{Text: `{"goal":"` + goal + `","risk":"low","degree":"small","sentences":[],"related":[],"files":["src/combat/damage.ts"],"doneWhen":["傷害有變"],"checks":["some-unknown-tool --check"],"questions":[],"gaps":[]}`, Model: "fake"}, nil
}

// The whole way: the planned check is asked about first, it can be skipped, and what
// comes back is on the stage and the construction. The project does not move.
func TestReviewRoute(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Cache: t.TempDir()}
	if err := build.SetPolicy(context.Background(), en, policy.SafetyNet{}, "result", policy.Always, events.ActorUser, "測試"); err != nil {
		t.Fatal(err)
	}
	pl := &reviewingPlanner{}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Files:      func(context.Context, string) ([]string, error) { return []string{"src/combat/damage.ts"}, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: &sameFileBuilder{file: "src/combat/damage.ts"}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	e := poolEnv{t: t, root: root, srv: srv}
	original := e.file()

	cs := e.request("第一個", map[string]any{"kind": "accepted"})
	if strs := cs.Attrs["checks"]; strs == nil {
		t.Fatalf("no checks: %v", cs.Attrs)
	}

	// The rules do not know the check: it is asked about before anything runs.
	var asked struct {
		Started bool `json:"started"`
		Ask     []struct {
			Command string `json:"command"`
		} `json:"ask"`
	}
	if code := e.call("POST", "/changesets/"+cs.ID+"/review", map[string]any{}, &asked); code != 200 || asked.Started || len(asked.Ask) != 1 || asked.Ask[0].Command != "some-unknown-tool --check" {
		t.Fatalf("%d %+v", code, asked)
	}
	if code := e.call("POST", "/changesets/"+cs.ID+"/review", map[string]any{"allow": "whatever"}, nil); code != 400 {
		t.Fatalf("%d", code)
	}
	var started map[string]bool
	if code := e.call("POST", "/changesets/"+cs.ID+"/review", map[string]any{"allow": "skip"}, &started); code != 200 || !started["started"] {
		t.Fatalf("%d %v", code, started)
	}
	var review map[string]any
	e.wait("the review", func(f poolFlow) bool {
		for _, c := range f.ChangeSets {
			if c.ID == cs.ID {
				review, _ = c.Attrs["review"].(map[string]any)
				return review != nil && review["status"] == build.ReviewDone
			}
		}
		return false
	})
	raw, _ := json.Marshal(review)
	if !strings.Contains(string(raw), "conformant") || !strings.Contains(string(raw), "你跳過了") {
		t.Fatalf("%s", raw)
	}
	pl.mu.Lock()
	shown := pl.review
	pl.mu.Unlock()
	if !strings.Contains(shown, "傷害有變") || strings.Contains(shown, "第一個\n") == false {
		t.Fatalf("%s", shown)
	}
	if e.file() != original {
		t.Fatalf("the project moved: %q", e.file())
	}

	// On the page of verifications too, and accepting does not depend on it.
	var stages []struct {
		ChangeSet string `json:"changeSet"`
		Review    *struct {
			Status string `json:"status"`
		} `json:"review"`
		Candidate bool     `json:"candidate"`
		HasResult bool     `json:"hasResult"`
		Checks    []string `json:"checks"`
	}
	e.call("GET", "/verifications", nil, &stages)
	for _, st := range stages {
		if st.ChangeSet == cs.ID && (st.Review == nil || !st.Candidate || !st.HasResult || len(st.Checks) != 1) {
			t.Fatalf("%+v", st)
		}
	}
	var out map[string]any
	if code := e.call("POST", "/changesets/"+cs.ID+"/confirm", nil, &out); code != 200 || out["ok"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if e.file() != "第一個\n" {
		t.Fatalf("%q", e.file())
	}
}
