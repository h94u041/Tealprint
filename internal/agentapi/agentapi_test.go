package agentapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/agentapi"
	"tealprint/internal/agentcmd"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/convo"
	"tealprint/internal/engine"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

type fake struct {
	mu   sync.Mutex
	runs []string // session|line
	on   agentcmd.RemoteEvents
	link *fakeLink
}

type fakeLink struct {
	mu       sync.Mutex
	answered []string
	stopped  bool
}

func (*fakeLink) URL() string     { return "https://claude.ai/code/session_x" }
func (*fakeLink) Session() string { return "s-new" }
func (l *fakeLink) Answer(id string, allow bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.answered = append(l.answered, fmt.Sprint(id, allow))
	return nil
}
func (l *fakeLink) Stop() error { l.mu.Lock(); l.stopped = true; l.mu.Unlock(); return nil }

func (*fake) Name() string    { return "Claude Code" }
func (*fake) Available() bool { return true }
func (*fake) Commands(string) []agentcmd.Command {
	return []agentcmd.Command{{Name: "compact", Source: "builtin"}}
}
func (f *fake) Run(_ context.Context, _, session, _, line string) (agentcmd.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs = append(f.runs, session+"|"+line)
	if session == "" {
		session = "s-new"
	}
	return agentcmd.Result{Text: "好了", Session: session}, nil
}
func (f *fake) Connect(root, session, name string, on agentcmd.RemoteEvents) (agentcmd.Link, error) {
	f.on, f.link = on, &fakeLink{}
	f.runs = append(f.runs, "remote|"+session+"|"+name)
	return f.link, nil
}

type oneProject struct{ rt api.Runtime }

func (o oneProject) List() []api.ProjectInfo { return []api.ProjectInfo{{ID: "p"}} }
func (o oneProject) Create(context.Context, string, string) (api.ProjectInfo, error) {
	return api.ProjectInfo{}, nil
}
func (o oneProject) Runtime(context.Context, string) (api.Runtime, error) { return o.rt, nil }

// R2–R4: a command runs on the project's conversation only after you
// confirm it, unless it is on the list; "from now on" puts it there.
func TestAgentCommands(t *testing.T) {
	reg := types.NewRegistry()
	en := engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: t.TempDir(), Engine: en}
	agent := &fake{}
	var direct []string
	remotes := agentcmd.NewRemotes()
	defer remotes.StopAll()
	agentapi.Mount(s, agentapi.Deps{
		Project: func(context.Context, string) (build.Project, error) { return project, nil },
		Keeper: func(p build.Project) convo.Keeper {
			return convo.Keeper{Engine: p.Engine, Root: p.Root, Project: "demo"}
		},
		Agents:  []agentcmd.Agent{agent},
		Remotes: remotes,
		Direct:  func(string) []string { return direct },
		Allow:   func(_, c string) error { direct = append(direct, c); return nil },
	})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	call := func(method, path string, body any) map[string]any {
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
		return out
	}

	if out := call("POST", "/agent/run", map[string]any{"line": "/compact"}); out["needsConfirm"] != true || out["target"] != "TealPrint · demo · 專案" || len(agent.runs) != 0 {
		t.Fatalf("not on the list: it should ask first: %v %v", out, agent.runs)
	}
	if out := call("POST", "/agent/run", map[string]any{"line": "/compact 只留決定", "confirm": true, "always": true}); out["text"] != "好了" || !slices.Contains(direct, "compact") {
		t.Fatalf("confirmed: %v %v", out, direct)
	}
	if out := call("POST", "/agent/run", map[string]any{"line": "/compact"}); out["text"] != "好了" {
		t.Fatalf("on the list, it runs without asking: %v", out)
	}
	// The first run started the project's conversation; the next continued it.
	if !slices.Equal(agent.runs, []string{"|/compact 只留決定", "s-new|/compact"}) {
		t.Fatalf("runs %v", agent.runs)
	}
	turns, _ := convo.Turns(context.Background(), en.Log(), "", false)
	if len(turns) != 2 || turns[0].Sent != "/compact 只留決定" || turns[0].Reply != "好了" || turns[1].Session != "s-new" {
		t.Fatalf("the runs should be turns of the project's conversation: %+v", turns)
	}

	// Remote Control: asked first too, then on, on the project's conversation.
	if out := call("POST", "/agent/remote", map[string]any{"on": true}); out["needsConfirm"] != true {
		t.Fatalf("remote control should ask first: %v", out)
	}
	if out := call("POST", "/agent/remote", map[string]any{"on": true, "confirm": true}); out["on"] != true || out["url"] != "https://claude.ai/code/session_x" || out["session"] != "s-new" || agent.runs[len(agent.runs)-1] != "remote|s-new|TealPrint · demo · 專案" {
		t.Fatalf("remote on: %v %v", out, agent.runs)
	}
	if out := call("POST", "/agent/remote", map[string]any{"on": true, "confirm": true}); out["error"] == nil {
		t.Fatalf("already on: %v", out)
	}
	// What it asks waits here until answered; answered on the phone, it goes.
	agent.on.Bridge("connected")
	agent.on.Ask(agentcmd.Ask{ID: "a1", Tool: "Bash", Detail: "echo hi"})
	agent.on.Ask(agentcmd.Ask{ID: "a2", Tool: "Edit"})
	agent.on.Settled("a2")
	info := call("GET", "/agent", nil)
	remote := info["remote"].(map[string]any)
	if remote["on"] != true || remote["bridge"] != "connected" || len(remote["asks"].([]any)) != 1 || remote["asks"].([]any)[0].(map[string]any)["detail"] != "echo hi" {
		t.Fatalf("info: %v", info)
	}
	if out := call("POST", "/agent/remote/answer", map[string]any{"id": "a1", "allow": true}); len(out["asks"].([]any)) != 0 || !slices.Equal(agent.link.answered, []string{"a1true"}) {
		t.Fatalf("answer: %v %v", out, agent.link.answered)
	}
	if out := call("POST", "/agent/remote/answer", map[string]any{"id": "a1", "allow": true}); out["error"] == nil {
		t.Fatalf("answered twice: %v", out)
	}
	// A turn on the phone is a turn of the project's conversation.
	agent.on.Turn(agentcmd.Turn{Session: "s-new", Sent: "從手機", Reply: "收到"})
	turns, _ = convo.Turns(context.Background(), en.Log(), "", false)
	if len(turns) != 3 || turns[2].Sent != "從手機" || turns[2].Reply != "收到" {
		t.Fatalf("phone turn: %+v", turns)
	}
	if out := call("POST", "/agent/remote", map[string]any{"on": false}); out["on"] == true || !agent.link.stopped {
		t.Fatalf("remote off: %v", out)
	}
	// It ended on its own: it says why.
	call("POST", "/agent/remote", map[string]any{"on": true, "confirm": true})
	agent.on.Ended(errors.New("not logged in"))
	if remote := call("GET", "/agent", nil)["remote"].(map[string]any); remote["on"] == true || !strings.Contains(remote["ended"].(string), "not logged in") {
		t.Fatalf("ended: %v", remote)
	}
}
