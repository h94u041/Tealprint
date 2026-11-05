package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// 暢通 (W1): the AI answers the planner's question, the proposal is planned
// again and starts without asking, and the result is confirmed; every
// decision can be read back.
func TestSmoothDecidesInTheUsersPlace(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "planned"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	proposal := func(questions string) string {
		return `{"goal": "加上爆擊", "risk": "low", "degree": "small", "sentences": [{"text": "做好了。", "under": ""}], "doneWhen": ["會爆擊"], "questions": ` + questions + `, "gaps": []}`
	}
	pl := &scripted{texts: []string{proposal(`[{"text": "爆擊幾倍？", "options": ["兩倍", "三倍"]}]`), proposal(`[]`)}}

	var mu sync.Mutex
	var asked []build.DecisionAsk
	decide := func(_ context.Context, a build.DecisionAsk) (build.Decision, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, a)
		return build.Decision{Answer: a.Options[0], Reason: "最符合需求"}, nil
	}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Decide: decide}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
		Safety:     policy.SafetyNet{BlockRollback: true},
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any, out any) int {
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
	if code := call("POST", "/requests", map[string]any{"text": "戰鬥加上爆擊"}, nil); code != 200 {
		t.Fatalf("request: %d", code)
	}

	var status string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end) && status != policy.StatusConfirmed; time.Sleep(50 * time.Millisecond) {
		var flow struct {
			ChangeSets []struct {
				Attrs map[string]any `json:"attrs"`
			} `json:"changeSets"`
		}
		call("GET", "/flow", nil, &flow)
		for _, cs := range flow.ChangeSets {
			if s, _ := cs.Attrs["status"].(string); s == policy.StatusConfirmed || status == "" {
				status = s
			}
		}
	}
	if status != policy.StatusConfirmed {
		t.Fatalf("暢通 should take it to confirmed without asking; got %q", status)
	}

	var decisions []build.DecisionRecord
	call("GET", "/decisions", nil, &decisions)
	var points []string
	for i := len(decisions) - 1; i >= 0; i-- {
		points = append(points, decisions[i].Point)
	}
	want := []string{build.PointPlan, build.PointApprove, build.PointResult}
	if len(points) != len(want) || points[0] != want[0] || points[1] != want[1] || points[2] != want[2] {
		t.Fatalf("decisions %v, want %v", points, want)
	}
	if decisions[2].Answer != "兩倍" || decisions[2].Reason != "最符合需求" || decisions[2].ChangeSet == "" {
		t.Fatalf("the plan decision: %+v", decisions[2])
	}
	mu.Lock()
	defer mu.Unlock()
	if asked[0].Context == "" || asked[0].Text != "爆擊幾倍？" {
		t.Fatalf("the AI should see the question and the construction: %+v", asked[0])
	}
}
