package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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

// sameFileBuilder writes a file with the goal in it.
type sameFileBuilder struct {
	mu   sync.Mutex
	file string
}

func (*sameFileBuilder) Name() string { return "fake" }
func (b *sameFileBuilder) Build(_ context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	goal := job.Prompt[strings.Index(job.Prompt, "目標：")+len("目標："):]
	goal = goal[:strings.Index(goal, "\n")]
	os.MkdirAll(filepath.Join(job.Root, "src"), 0o755)
	os.WriteFile(filepath.Join(job.Root, filepath.FromSlash(b.file)), []byte(goal+"\n"), 0o644)
	return build.Outcome{Summary: "完成"}, nil
}

type poolEnv struct {
	t    *testing.T
	root string
	srv  *httptest.Server
}

func (e poolEnv) call(method, path string, body, out any) int {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, e.srv.URL+"/v1/projects/p"+path, &buf)
	req.Header.Set("Authorization", "Bearer user")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

type poolNode struct {
	ID    string         `json:"id"`
	Attrs map[string]any `json:"attrs"`
}

type poolFlow struct {
	ChangeSets []poolNode `json:"changeSets"`
	Questions  []poolNode `json:"questions"`
}

func (e poolEnv) wait(what string, ok func(poolFlow) bool) poolFlow {
	e.t.Helper()
	var f poolFlow
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		f = poolFlow{}
		e.call("GET", "/flow", nil, &f)
		if ok(f) {
			return f
		}
	}
	e.t.Fatalf("%s: %+v", what, f)
	return f
}

func (e poolEnv) status(id string) any {
	e.t.Helper()
	var f poolFlow
	e.call("GET", "/flow", nil, &f)
	for _, c := range f.ChangeSets {
		if c.ID == id {
			return c.Attrs["status"]
		}
	}
	return nil
}

// request plans one and approves it, and returns it finished.
func (e poolEnv) request(goal string, base map[string]any) poolNode {
	e.t.Helper()
	if code := e.call("POST", "/requests", map[string]any{"text": goal}, nil); code >= 300 {
		e.t.Fatalf("request: %d", code)
	}
	var cs poolNode
	e.wait("the proposal of "+goal, func(f poolFlow) bool {
		for _, c := range f.ChangeSets {
			if c.Attrs["goal"] == goal && c.Attrs["status"] == policy.StatusProposed {
				cs = c
				return true
			}
		}
		return false
	})
	if base != nil {
		if code := e.call("POST", "/changesets/"+cs.ID+"/base", base, nil); code != 200 {
			e.t.Fatalf("base: %d", code)
		}
	}
	if code := e.call("POST", "/changesets/"+cs.ID+"/approve", nil, nil); code != 200 {
		e.t.Fatalf("approve: %d", code)
	}
	e.wait("building "+goal, func(f poolFlow) bool {
		for _, c := range f.ChangeSets {
			if c.ID == cs.ID && c.Attrs["status"] == policy.StatusBuilt {
				cs = c
				return true
			}
		}
		return false
	})
	return cs
}

func (e poolEnv) open(kind string) poolNode {
	e.t.Helper()
	var q poolNode
	e.wait("the question "+kind, func(f poolFlow) bool {
		for _, x := range f.Questions {
			if x.Attrs["status"] == "open" && x.Attrs["kind"] == kind {
				q = x
				return true
			}
		}
		return false
	})
	return q
}

// poolServer has a planner naming each request's goal, a builder writing one file,
// and every result left for you to accept.
func poolServer(t *testing.T) poolEnv {
	t.Helper()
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
	pl := plannerByGoal{}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Files:      func(context.Context, string) ([]string, error) { return []string{"src/combat/damage.ts"}, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: &sameFileBuilder{file: "src/combat/damage.ts"}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return poolEnv{t: t, root: root, srv: srv}
}

func (e poolEnv) file() string {
	e.t.Helper()
	data, _ := os.ReadFile(filepath.Join(e.root, "src", "combat", "damage.ts"))
	return string(data)
}

// The whole way: a finished construction stays out of the project until you accept
// it, two on the same file ask when the second goes in, and taking one back asks
// about what stands on it.
func TestThePool(t *testing.T) {
	e := poolServer(t)
	original := e.file()

	// Independent of each other, both touching one file.
	first := e.request("第一個", map[string]any{"kind": "accepted"})
	second := e.request("第二個", map[string]any{"kind": "accepted"})
	if e.file() != original {
		t.Fatalf("the project changed before anyone accepted: %q", e.file())
	}
	var out map[string]any
	if code := e.call("POST", "/changesets/"+first.ID+"/confirm", nil, &out); code != 200 || out["ok"] != true {
		t.Fatalf("accept: %d %v", code, out)
	}
	if e.file() != "第一個\n" {
		t.Fatalf("accepted: %q", e.file())
	}

	// The second one clashes: nothing moves, and you are asked.
	out = nil
	if code := e.call("POST", "/changesets/"+second.ID+"/confirm", nil, &out); code != 200 || out["conflict"] != true {
		t.Fatalf("clash: %d %v", code, out)
	}
	q := e.open("merge_conflict")
	if !strings.Contains(fmt.Sprint(q.Attrs["text"]), "src/combat/damage.ts") || e.file() != "第一個\n" || e.status(second.ID) != policy.StatusBuilt {
		t.Fatalf("%v %q %v", q.Attrs["text"], e.file(), e.status(second.ID))
	}
	if code := e.call("POST", "/questions/"+q.ID+"/answer", map[string]any{"answer": "用這次施工的版本蓋過去"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	if e.file() != "第二個\n" || e.status(second.ID) != policy.StatusConfirmed {
		t.Fatalf("%q %v", e.file(), e.status(second.ID))
	}

	// One on top of another. Asked to accept the top one first, it says no.
	third := e.request("第三個", map[string]any{"kind": "accepted"})
	fourth := e.request("第四個", map[string]any{"kind": "candidate", "on": third.ID})
	if code := e.call("POST", "/changesets/"+fourth.ID+"/confirm", nil, nil); code == 200 {
		t.Fatal("accepted before what it stands on")
	}
	if e.file() != "第二個\n" {
		t.Fatalf("%q", e.file())
	}
	// The one below is taken back: what stands on it asks what to do.
	if code := e.call("POST", "/changesets/"+third.ID+"/undo", nil, nil); code != 200 {
		t.Fatalf("undo: %d", code)
	}
	q = e.open("base_gone")
	if q.Attrs["changeSet"] != fourth.ID {
		t.Fatalf("%v", q.Attrs)
	}
	if code := e.call("POST", "/changesets/"+fourth.ID+"/confirm", nil, nil); code == 200 {
		t.Fatal("accepted on what was taken back")
	}
	if code := e.call("POST", "/questions/"+q.ID+"/answer", map[string]any{"answer": "丟棄這次施工"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	if e.status(fourth.ID) != policy.StatusUndone || e.file() != "第二個\n" {
		t.Fatalf("%v %q", e.status(fourth.ID), e.file())
	}
}

// plannerByGoal plans a request as a goal of its own words, on one file.
type plannerByGoal struct{}

func (plannerByGoal) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	text := req.Messages[0].Text
	goal := text[strings.Index(text, "## 需求\n")+len("## 需求\n"):]
	goal = goal[:strings.Index(goal, "\n")]
	return llm.Response{Text: `{"goal":"` + goal + `","risk":"low","degree":"small","sentences":[],"related":[],"files":["src/combat/damage.ts"],"doneWhen":["可以用"],"questions":[],"gaps":[]}`, Model: "fake"}, nil
}
