package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// waiter answers like docModel, one call at a time: each call says what it
// is on started, streams on the tail, and answers once released.
type waiter struct {
	mu      sync.Mutex
	prompts []string
	started chan string
	release chan struct{}
}

func (m *waiter) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	props, _ := req.Schema["properties"].(map[string]any)
	what, text := "plan", `{"goal": "施工", "risk": "low", "degree": "small", "sentences": [{"text": "做好了。", "under": ""}], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	switch {
	case props["markdown"] != nil:
		what, text = "write", `{"markdown": "# 遊戲\n\n## 目的\n給朋友玩。\n", "blocks": []}`
	case props["summary"] != nil:
		what, text = "ask", `{"summary": "一個遊戲", "questions": [{"text": "給誰玩？", "header": "玩家", "multiSelect": false, "choices": [
			{"label": "朋友", "description": "給朋友玩", "detail": "要能分享。"}, {"label": "公開", "description": "公開發行", "detail": "要上架。"}]}]}`
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, what+"\n"+req.Messages[0].Text)
	m.mu.Unlock()
	var tap llm.Tap
	if f, ok := llm.TapOf(ctx).(llm.Forker); ok {
		tap = f.Fork()
		tap.Begin(llm.Call{Task: req.Task, Provider: "fake", Sent: what})
		tap.Piece(llm.Piece{Kind: llm.PieceThinking, Text: "想一下"})
	}
	m.started <- what
	<-m.release
	resp := llm.Response{Text: text, Model: "fake"}
	if tap != nil {
		tap.Piece(llm.Piece{Kind: llm.PieceText, Text: text})
		tap.End(resp, nil)
	}
	return resp, nil
}

// What the user adds while waiting is used this time (spec 25): added while
// the questions are prepared, it goes into the writing; while writing, the
// document is written again; while planning, the request is planned again.
// The working document's calls are on its tail.
func TestSupplementsAreUsedThisTime(t *testing.T) {
	root := gitRepo(t)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	m := &waiter{started: make(chan string, 4), release: make(chan struct{})}
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    m,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any, out any) int {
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
	next := func(want string) {
		t.Helper()
		select {
		case got := <-m.started:
			if got != want {
				t.Fatalf("the model was called for %s, want %s", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no call for %s", want)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	type node struct {
		ID    string         `json:"id"`
		Attrs map[string]any `json:"attrs"`
	}
	flow := func() (out struct {
		Requests   []node `json:"requests"`
		ChangeSets []node `json:"changeSets"`
		Questions  []node `json:"questions"`
	}) {
		call("GET", "/flow", nil, &out)
		return out
	}
	document := func() (d struct {
		Status  string `json:"status"`
		Version int    `json:"version"`
	}) {
		var out struct {
			Documents []json.RawMessage `json:"documents"`
		}
		call("GET", "/docs", nil, &out)
		if len(out.Documents) > 0 {
			json.Unmarshal(out.Documents[0], &d)
		}
		return d
	}

	// 1. Preparing the questions: on the document's tail; a supplement waits for the writing.
	var asked struct {
		Document string `json:"document"`
	}
	call("POST", "/docs/project/ask", nil, &asked)
	if asked.Document == "" {
		t.Fatal("asking names the document")
	}
	next("ask")
	var tail struct {
		Entries []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"entries"`
		Live bool `json:"live"`
	}
	call("GET", "/live/"+asked.Document, nil, &tail)
	if !tail.Live || len(tail.Entries) < 2 || !strings.HasPrefix(tail.Entries[0].Text, "準備問題") {
		t.Fatalf("the document's tail while asking: %+v", tail)
	}
	if code := call("POST", "/docs/"+asked.Document+"/supplement", map[string]string{"text": "要有排行榜"}, nil); code != 200 {
		t.Fatalf("supplement: %d", code)
	}
	m.release <- struct{}{}
	var q string
	until("the question", func() bool {
		for _, x := range flow().Questions {
			if x.Attrs["kind"] == "doc" && x.Attrs["status"] == "open" {
				q = x.ID
			}
		}
		return q != ""
	})

	// 2. Writing: the first write has the supplement; one added while writing writes again.
	call("POST", "/questions/"+q+"/answer", map[string]string{"answer": "朋友"}, nil)
	next("write")
	call("POST", "/docs/"+asked.Document+"/supplement", map[string]string{"text": "支援手機"}, nil)
	m.release <- struct{}{}
	next("write")
	m.release <- struct{}{}
	until("the second version", func() bool { d := document(); return d.Version == 2 && d.Status != "writing" })
	m.mu.Lock()
	first, second := m.prompts[1], m.prompts[2]
	m.mu.Unlock()
	if !strings.Contains(first, "答：要有排行榜") || strings.Contains(first, "支援手機") || !strings.Contains(second, "答：支援手機") {
		t.Fatalf("the writes:\n%s\n---\n%s", first, second)
	}

	// 3. Planning: a supplement has the request planned again, with it.
	var sent map[string]string
	call("POST", "/requests", map[string]any{"text": "加暴擊", "queue": true}, &sent)
	next("plan")
	if code := call("POST", "/requests/"+sent["request"]+"/supplement", map[string]string{"text": "請用 three.js"}, nil); code != 200 {
		t.Fatalf("supplement the request: %d", code)
	}
	m.release <- struct{}{}
	next("plan")
	m.mu.Lock()
	again := m.prompts[len(m.prompts)-1]
	m.mu.Unlock()
	if !strings.Contains(again, "答：請用 three.js") {
		t.Fatalf("the plan again:\n%s", again)
	}
	m.release <- struct{}{}
	until("one live proposal", func() bool {
		live := 0
		for _, c := range flow().ChangeSets {
			if c.Attrs["status"] != policy.StatusSuperseded {
				live++
			}
		}
		return live == 1 && flow().Requests[0].Attrs["status"] == "planned"
	})
}
