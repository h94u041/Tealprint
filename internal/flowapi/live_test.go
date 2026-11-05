package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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
	"tealprint/internal/ids"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// streamer is a planner that streams like the gateway does: a call on its
// own fork of the tail, half of the answer, then the rest once released.
type streamer struct {
	answer  string
	started chan struct{}
	release chan struct{}
}

func (s *streamer) Complete(ctx context.Context, _ llm.Request) (llm.Response, error) {
	tap := llm.TapOf(ctx).(llm.Forker).Fork()
	tap.Begin(llm.Call{Task: llm.TaskPlan, Provider: "fake", Sent: "請規劃：加暴擊"})
	tap.Piece(llm.Piece{Kind: llm.PieceThinking, Text: "先看", Raw: `{"t":1}`})
	tap.Piece(llm.Piece{Kind: llm.PieceThinking, Text: "積木", Delta: true, Raw: `{"t":2}`})
	s.started <- struct{}{}
	<-s.release
	tap.Piece(llm.Piece{Kind: llm.PieceText, Text: s.answer, Raw: `{"t":3}`})
	resp := llm.Response{Text: s.answer, Model: "fake", Usage: llm.Usage{InputTokens: 5, OutputTokens: 7}}
	tap.End(resp, nil)
	return resp, nil
}

// The tail of the queue (spec 23): what the AI does while planning is read
// as it comes, by a cursor; once finished it is on the record and readable
// after a restart; a ChangeSet's tail starts with its request's planning;
// work from before the tail existed shows what the record has.
func TestTheQueueHasATail(t *testing.T) {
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
		mk(map[string]any{"id": "old", "type": "Request", "attrs": map[string]any{"text": "以前的需求", "status": "planned"}}),
	}); err != nil {
		t.Fatal(err)
	}
	small := `{"goal": "小改", "risk": "low", "degree": "small", "sentences": [{"text": "做好了。", "under": ""}], "doneWhen": ["可以用"], "questions": [], "gaps": []}`
	pl := &streamer{answer: small, started: make(chan struct{}, 1), release: make(chan struct{})}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: ctx,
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
		json.NewDecoder(resp.Body).Decode(out)
		return resp.StatusCode
	}
	type entry struct {
		N       int64  `json:"n"`
		Call    string `json:"call"`
		Kind    string `json:"kind"`
		Text    string `json:"text"`
		Delta   bool   `json:"delta"`
		Raw     string `json:"raw"`
		Subject string `json:"subject"`
	}
	type tail struct {
		Entries []entry `json:"entries"`
		Cursor  string  `json:"cursor"`
		Live    bool    `json:"live"`
	}
	read := func(id, cursor string) tail {
		t.Helper()
		var out tail
		if code := call("GET", "/live/"+id+"?cursor="+cursor, nil, &out); code != 200 {
			t.Fatalf("tail of %s: %d", id, code)
		}
		return out
	}
	kinds := func(es []entry) string {
		var k []string
		for _, e := range es {
			k = append(k, e.Kind+":"+e.Text)
		}
		return strings.Join(k, " | ")
	}

	// 1. While planning: what has come so far, and that it is still going.
	var sent map[string]string
	call("POST", "/requests", map[string]any{"text": "加暴擊", "scope": []string{blocks.RestID}, "queue": true}, &sent)
	id := sent["request"]
	select {
	case <-pl.started:
	case <-time.After(10 * time.Second):
		t.Fatal("planning did not start")
	}
	first := read(id, "")
	if !first.Live || first.Cursor != id+":4" || kinds(first.Entries) != "call:規劃 · fake | sent:請規劃：加暴擊 | thinking:先看 | thinking:積木" {
		t.Fatalf("while planning: live %v cursor %q\n%s", first.Live, first.Cursor, kinds(first.Entries))
	}
	if again := read(id, first.Cursor); len(again.Entries) != 0 || again.Cursor != first.Cursor {
		t.Fatalf("nothing new: %+v", again)
	}
	withAI := func() string {
		var flow struct {
			Tails []string `json:"tails"`
		}
		call("GET", "/flow", nil, &flow)
		return strings.Join(flow.Tails, ",")
	}
	if got := withAI(); got != id {
		t.Fatalf("items with a tail: %q", got)
	}

	// 2. What is new after the cursor, until it ends.
	close(pl.release)
	var rest tail
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if rest = read(id, first.Cursor); !rest.Live && len(rest.Entries) == 2 {
			break
		}
	}
	if rest.Live || len(rest.Entries) != 2 || rest.Entries[0].Kind != llm.PieceText || rest.Entries[1].Kind != llm.PieceDone || rest.Entries[0].N != 5 {
		t.Fatalf("the rest: %+v", rest)
	}

	// 3. After a restart: the record, joined into whole pieces.
	var cs string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && cs == ""; time.Sleep(30 * time.Millisecond) {
		var flow map[string][]map[string]any
		call("GET", "/flow", nil, &flow)
		for _, c := range flow["changeSets"] {
			if c["attrs"].(map[string]any)["request"] == id {
				cs = c["id"].(string)
			}
		}
	}
	flowapi.ForgetTails()
	kept := read(id, "")
	if kept.Live || kinds(kept.Entries) != "call:規劃 · fake | sent:請規劃：加暴擊 | thinking:先看積木 | text:"+small+" | done:fake · 輸入 5 tokens（快取讀 0）· 輸出 7 tokens" {
		t.Fatalf("kept:\n%s", kinds(kept.Entries))
	}
	if kept.Entries[2].Raw != "{\"t\":1}\n{\"t\":2}" || kept.Entries[2].N != 0 {
		t.Fatalf("the raw lines of the thinking: %+v", kept.Entries[2])
	}

	// 4. A ChangeSet's tail starts with its request's planning.
	if cs == "" {
		t.Fatal("no ChangeSet")
	}
	both := read(cs, "")
	if len(both.Entries) != 5 || both.Entries[0].Subject != id || both.Cursor != id+":0,"+cs+":0" {
		t.Fatalf("the ChangeSet's tail: %q %s", both.Cursor, kinds(both.Entries))
	}

	// 5. Before the tail existed: the call's answer from the record.
	answer, _ := st.PutObject(ctx, []byte(`{"type":"message","content":[{"type":"thinking","thinking":"嗯"},{"type":"text","text":"{\"goal\":\"舊\"}"}]}`))
	raw, _ := json.Marshal(map[string]any{"task": "plan", "provider": "claude", "model": "m", "request": "old", "responseObject": answer, "usage": llm.Usage{InputTokens: 3, OutputTokens: 4}})
	if _, err := en.Record(ctx, []events.Draft{{ID: ids.New(), Type: "LLMCalled", Stream: events.StreamAction, Actor: events.ActorTealPrint, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	if got := withAI(); got != id+",old" && got != "old,"+id {
		t.Fatalf("items with a tail, after a restart and with an old record: %q", got)
	}
	old := read("old", "")
	if len(old.Entries) != 5 || !strings.Contains(old.Entries[0].Text, "舊紀錄") || old.Entries[1].Text != "嗯" || old.Entries[2].Text != `{"goal":"舊"}` ||
		!strings.Contains(old.Entries[3].Raw, `"thinking":"嗯"`) || old.Entries[4].Kind != llm.PieceDone {
		t.Fatalf("the old record:\n%s", kinds(old.Entries))
	}
}
