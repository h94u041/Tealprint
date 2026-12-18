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
	"testing"
	"time"

	"github.com/h94u041/tig"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// Editing a sentence between planning and approving is a question, not a surprise:
// going on follows the new words, the planner sees how far each line is agreed, and
// planning again keeps the answer.
func TestApprovingAfterTheWordsChanged(t *testing.T) {
	root := gitRepo(t)
	doc := filepath.Join(root, ".tealprint", "tealprint.md")
	os.MkdirAll(filepath.Dir(doc), 0o755)
	os.WriteFile(doc, []byte("# 專案\n\n## 戰鬥\n\n敵人會被打倒。\n\n敵人會逃跑。\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	pl := &scripted{texts: []string{
		`{"goal": "調整戰鬥", "risk": "low", "degree": "small", "sentences": [], "related": ["S1"], "files": ["src/combat/damage.ts"], "doneWhen": ["可以用"], "questions": [], "gaps": []}`,
	}}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Cache: t.TempDir()}
	ctx := context.Background()
	if err := build.OpenTig(ctx, project, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	if _, err := project.Tig().Mark(ctx, tig.MarkInput{Sentence: "敵人會被打倒。", State: tig.IntentConfirmed, By: tig.ByHuman, Via: tig.ViaDirect, Actor: events.ActorUser}); err != nil {
		t.Fatal(err)
	}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Files:      func(context.Context, string) ([]string, error) { return []string{"src/combat/damage.ts"}, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: ctx,
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body, out any) int {
		t.Helper()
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
		if out != nil {
			json.NewDecoder(resp.Body).Decode(out)
		}
		return resp.StatusCode
	}
	type node struct {
		ID    string         `json:"id"`
		Attrs map[string]any `json:"attrs"`
	}
	type flowState struct {
		ChangeSets []node `json:"changeSets"`
		Questions  []node `json:"questions"`
	}
	wait := func(what string, ok func(flowState) bool) flowState {
		t.Helper()
		var f flowState
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
			f = flowState{}
			call("GET", "/flow", nil, &f)
			if ok(f) {
				return f
			}
		}
		t.Fatalf("%s: %+v", what, f)
		return f
	}
	propose := func(text string, n int) node {
		t.Helper()
		if code := call("POST", "/requests", map[string]any{"text": text}, nil); code >= 300 {
			t.Fatalf("request: %d", code)
		}
		f := wait("the proposal", func(f flowState) bool {
			for _, c := range f.ChangeSets {
				if c.Attrs["status"] == policy.StatusProposed {
					return true
				}
			}
			return false
		})
		for _, c := range f.ChangeSets {
			if c.Attrs["status"] == policy.StatusProposed {
				return c
			}
		}
		t.Fatal("no proposal")
		return node{}
	}
	openQuestion := func() node {
		t.Helper()
		f := wait("the question", func(f flowState) bool {
			for _, q := range f.Questions {
				if q.Attrs["status"] == "open" && q.Attrs["kind"] == "stale_pins" {
					return true
				}
			}
			return false
		})
		for _, q := range f.Questions {
			if q.Attrs["status"] == "open" && q.Attrs["kind"] == "stale_pins" {
				return q
			}
		}
		return node{}
	}
	type approval struct {
		Building bool `json:"building"`
		Stale    bool `json:"stale"`
	}
	approve := func(id string) approval {
		t.Helper()
		var a approval
		if code := call("POST", "/changesets/"+id+"/approve", nil, &a); code != 200 {
			t.Fatalf("approve: %d", code)
		}
		return a
	}

	first := propose("調整戰鬥", 1)
	if !strings.Contains(pl.prompts[0], "已確認 i") || !strings.Contains(pl.prompts[0], "#1] 敵人會被打倒。") {
		t.Fatalf("the planner sees how far it is agreed:\n%s", pl.prompts[0])
	}
	if got := fmt.Sprint(first.Attrs["pins"]); !strings.Contains(got, "#1") {
		t.Fatalf("pins: %s", got)
	}

	// The words change while it waits for your approval.
	text := fileText(t, doc)
	os.WriteFile(doc, []byte(strings.Replace(text, "敵人會被打倒。", "敵人會被打到倒下。", 1)), 0o644)
	if a := approve(first.ID); a.Building || !a.Stale {
		t.Fatalf("approve: %+v", a)
	}
	q := openQuestion()
	if words := fmt.Sprint(q.Attrs["text"]); !strings.Contains(words, "「敵人會被打倒。」改成了「敵人會被打到倒下。」") {
		t.Fatal(words)
	}
	// Approving again does not ask twice.
	approve(first.ID)
	f := flowState{}
	call("GET", "/flow", nil, &f)
	open := 0
	for _, x := range f.Questions {
		if x.Attrs["status"] == "open" && x.Attrs["kind"] == "stale_pins" {
			open++
		}
	}
	if open != 1 {
		t.Fatalf("questions: %+v", f.Questions)
	}

	// Not yet: nothing moves, and it is still a proposal.
	if code := call("POST", "/questions/"+q.ID+"/answer", map[string]any{"answer": "先不要"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	wait("still a proposal", func(f flowState) bool {
		return len(f.ChangeSets) == 1 && f.ChangeSets[0].Attrs["status"] == policy.StatusProposed
	})

	// Plan it again: the answer reaches the planner, and the old one is replaced.
	approve(first.ID)
	q = openQuestion()
	if code := call("POST", "/questions/"+q.ID+"/answer", map[string]any{"answer": "重新規劃"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	var second node
	f = wait("the new proposal", func(f flowState) bool {
		for _, c := range f.ChangeSets {
			if c.ID != first.ID && c.Attrs["status"] == policy.StatusProposed {
				second = c
				return true
			}
		}
		return false
	})
	pl.mu.Lock()
	last := pl.prompts[len(pl.prompts)-1]
	pl.mu.Unlock()
	if !strings.Contains(last, "答：重新規劃") || !strings.Contains(last, "敵人會被打到倒下。") {
		t.Fatalf("the second plan:\n%s", last)
	}

	// Its pins are the new version, and approving it starts at once.
	if got := fmt.Sprint(second.Attrs["pins"]); !strings.Contains(got, "#2") {
		t.Fatalf("pins: %s", got)
	}
	if a := approve(second.ID); !a.Building || a.Stale {
		t.Fatalf("approve: %+v", a)
	}
	wait("built", func(f flowState) bool {
		for _, c := range f.ChangeSets {
			if c.ID == second.ID && c.Attrs["status"] == policy.StatusBuilt {
				return true
			}
		}
		return false
	})

	// Going on with the words as they are now, on a construction that is another
	// plan of the same line.
	if code := call("POST", "/changesets/"+second.ID+"/confirm", nil, nil); code != 200 {
		t.Fatalf("confirm: %d", code)
	}
	third := propose("再調整戰鬥", 3)
	text = fileText(t, doc)
	os.WriteFile(doc, []byte(strings.Replace(text, "敵人會被打到倒下。", "敵人會被打到飛起來。", 1)), 0o644)
	if a := approve(third.ID); a.Building || !a.Stale {
		t.Fatalf("approve: %+v", a)
	}
	q = openQuestion()
	if code := call("POST", "/questions/"+q.ID+"/answer", map[string]any{"answer": build.AnswerPinNow}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	f = wait("built on the new words", func(f flowState) bool {
		for _, c := range f.ChangeSets {
			if c.ID == third.ID && c.Attrs["status"] == policy.StatusBuilt {
				return true
			}
		}
		return false
	})
	for _, c := range f.ChangeSets {
		if c.ID == third.ID && (!strings.Contains(fmt.Sprint(c.Attrs["set"]), "敵人會被打到飛起來。") || !strings.Contains(fmt.Sprint(c.Attrs["pins"]), "#3")) {
			t.Fatalf("what it stands on: %v %v", c.Attrs["set"], c.Attrs["pins"])
		}
	}
}
