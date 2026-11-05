package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// gated is a planner that waits until its call is canceled, unless it has
// been given an answer.
type gated struct {
	mu      sync.Mutex
	answer  string
	started chan struct{}
	ended   chan error
}

func (g *gated) Complete(ctx context.Context, _ llm.Request) (llm.Response, error) {
	g.started <- struct{}{}
	g.mu.Lock()
	a := g.answer
	g.mu.Unlock()
	if a != "" {
		return llm.Response{Text: a, Model: "fake"}, nil
	}
	<-ctx.Done()
	g.ended <- ctx.Err()
	return llm.Response{}, ctx.Err()
}

func (g *gated) answerWith(text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answer = text
}

// A request's planning always ends (spec 7): interrupted when TealPrint
// closed while planning, canceled by you, stopped after the time limit, or
// planned. Failed ones can be sent again or removed. 「加入佇列」 always
// waits for your approval.
func TestPlanningAlwaysEnds(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	ctx := context.Background()
	mk := func(payload any) engine.Command {
		raw, _ := json.Marshal(payload)
		return engine.Command{Type: engine.CreateNode, Payload: raw}
	}
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		mk(map[string]any{"id": "old", "type": "Request", "attrs": map[string]any{"text": "上次的需求", "status": "planning"}}),
	}); err != nil {
		t.Fatal(err)
	}
	small := `{"goal": "小改", "risk": "low", "degree": "small", "sentences": [{"text": "做好了。", "under": ""}], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	pl := &gated{started: make(chan struct{}, 20), ended: make(chan error, 20)}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: ctx,
		// The default asking level builds a small proposal by itself.
		Safety: policy.SafetyNet{BlockRollback: true},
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
	nodes := func(kind string) []map[string]any {
		_, raw := call("GET", "/flow", nil)
		var out []map[string]any
		for _, x := range raw[kind].([]any) {
			out = append(out, x.(map[string]any))
		}
		return out
	}
	request := func(id string) map[string]any {
		for _, r := range nodes("requests") {
			if r["id"] == id {
				return r["attrs"].(map[string]any)
			}
		}
		t.Fatalf("no request %s", id)
		return nil
	}
	waitRequest := func(id, what string, ok func(map[string]any) bool) map[string]any {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if a := request(id); ok(a) {
				return a
			}
		}
		t.Fatalf("timed out waiting for %s: %+v", what, request(id))
		return nil
	}
	started := func() {
		t.Helper()
		select {
		case <-pl.started:
		case <-time.After(10 * time.Second):
			t.Fatal("planning did not start")
		}
	}
	send := func(body map[string]any) string {
		t.Helper()
		code, out := call("POST", "/requests", body)
		if code != 200 {
			t.Fatalf("request: %d %v", code, out)
		}
		return out["request"].(string)
	}

	// 1. Left planning by an earlier run: interrupted when the project is opened.
	flowapi.RecoverPlanning(ctx, project)
	if a := request("old"); a["status"] != policy.StatusFailed || a["errorCode"] != "interrupted" {
		t.Fatalf("an interrupted planning: %v %v", a["status"], a["errorCode"])
	}

	// 2. Canceled: the model call stops and nothing comes of it. A planning
	// of this run is never taken for an interrupted one.
	id := send(map[string]any{"text": "慢慢來"})
	if a := request(id); a["status"] != policy.StatusPlanning || a["planningSince"] == nil {
		t.Fatalf("a new request plans, and says since when: %v", a)
	}
	started()
	flowapi.RecoverPlanning(ctx, project)
	if a := request(id); a["status"] != policy.StatusPlanning {
		t.Fatalf("a running planning was marked: %v", a["status"])
	}
	if code, _ := call("POST", "/requests/"+id+"/cancel", nil); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	select {
	case err := <-pl.ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("the model call ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceling did not stop the model call")
	}
	time.Sleep(200 * time.Millisecond)
	if a := request(id); a["status"] != "canceled" {
		t.Fatalf("after canceling: %v", a["status"])
	}
	if code, _ := call("POST", "/requests/"+id+"/cancel", nil); code != http.StatusConflict {
		t.Fatalf("canceling twice: %d", code)
	}

	// 3. Too long: stopped after the limit, with a reason.
	restore := flowapi.SetPlanLimit(300 * time.Millisecond)
	id = send(map[string]any{"text": "很久"})
	a := waitRequest(id, "the time limit", func(a map[string]any) bool { return a["status"] == policy.StatusFailed })
	restore()
	if a["errorCode"] != "timeout" || !strings.Contains(fmt.Sprint(a["error"]), "已停止") {
		t.Fatalf("stopped by the limit: %v %v", a["errorCode"], a["error"])
	}

	// 4. Sent again: planned as it was sent, the failure cleared.
	pl.answerWith(small)
	if code, _ := call("POST", "/requests/"+id+"/retry", nil); code != 200 {
		t.Fatalf("retry: %d", code)
	}
	a = waitRequest(id, "the retried planning", func(a map[string]any) bool { return a["status"] == "planned" })
	if a["errorCode"] != nil || a["error"] != nil {
		t.Errorf("the failure stayed: %v %v", a["errorCode"], a["error"])
	}
	if code, _ := call("POST", "/requests/"+id+"/retry", nil); code != http.StatusConflict {
		t.Fatalf("retrying a planned request: %d", code)
	}
	// Removed: it leaves the work list.
	if code, _ := call("POST", "/requests/old/drop", nil); code != 200 || request("old")["status"] != "dropped" {
		t.Fatalf("drop: %d %v", code, request("old")["status"])
	}

	// 5. 「加入佇列」: even where a small proposal would build by itself, it waits.
	if code, _ := call("POST", "/requests", map[string]any{"text": "x", "scope": []string{blocks.RestID}, "build": true, "queue": true}); code != http.StatusBadRequest {
		t.Fatalf("build and queue at once: %d", code)
	}
	queued := send(map[string]any{"text": "排隊", "scope": []string{blocks.RestID}, "queue": true})
	waitRequest(queued, "the queued proposal", func(a map[string]any) bool { return a["status"] == "planned" })
	time.Sleep(300 * time.Millisecond)
	var status any
	for _, cs := range nodes("changeSets") {
		if attrs := cs["attrs"].(map[string]any); attrs["request"] == queued {
			status = attrs["status"]
		}
	}
	if status != policy.StatusProposed {
		t.Fatalf("a queued proposal must wait for approval, got %v", status)
	}
}
