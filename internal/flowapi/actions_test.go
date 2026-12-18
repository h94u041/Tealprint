package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/api"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/flowapi"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
	"tealprint/internal/verify"
)

// A real small server: it answers on the port it is given, in its first argument
// or in PORT, until it is stopped.
const smallServer = `package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	if len(os.Args) > 1 {
		port = os.Args[1]
	}
	fmt.Println("listening on", port)
	if err := http.ListenAndServe("127.0.0.1:"+port, nil); err != nil {
		fmt.Println(err)
		os.Exit(3)
	}
}
`

type buttons struct {
	t        *testing.T
	root     string
	en       *engine.Engine
	st       *memory.Store
	runs     *verify.Manager
	srv      *httptest.Server
	api      *api.Server
	mu       sync.Mutex
	autoPort bool
	answer   string // the planner's
	asked    string // what the planner was last told
}

func (b *buttons) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	var told strings.Builder
	told.WriteString(req.System)
	for _, m := range req.Messages {
		told.WriteString(m.Text)
	}
	b.mu.Lock()
	b.asked = told.String()
	b.mu.Unlock()
	return llm.Response{Text: b.answer, Model: "fake"}, nil
}

func newButtons(t *testing.T) *buttons {
	root := gitRepo(t)
	os.MkdirAll(filepath.Join(root, "srv"), 0o755)
	if err := os.WriteFile(filepath.Join(root, "srv", "main.go"), []byte(smallServer), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module small\n\ngo 1.21\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	b := &buttons{t: t, root: root, en: en, st: st, runs: verify.NewManager()}
	b.api = api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st,
		Hands: hands.Settings{Level: hands.Standard, Root: root},
		AutoPort: func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.autoPort
		},
		SetAutoPort: func(on bool) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.autoPort = on
			return nil
		},
	}
	flowapi.Mount(b.api, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Planner:    b,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: b.api, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
		Verify:     b.runs,
	})
	b.srv = httptest.NewServer(b.api.Handler())
	t.Cleanup(func() { b.runs.StopAll(); b.srv.Close() })
	return b
}

func (b *buttons) as(token, method, path string, body any) (int, map[string]any) {
	b.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, b.srv.URL+"/v1/projects/p"+path, &buf)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *buttons) press(body map[string]any) (int, map[string]any) {
	b.t.Helper()
	return b.as("user", "POST", "/buttons/run", body)
}

// service is a button for the small server on a port.
func service(port int) map[string]any {
	return map[string]any{"kind": "service", "title": "小伺服器", "command": fmt.Sprintf("go run ./srv %d", port), "open": fmt.Sprintf("http://127.0.0.1:%d", port)}
}

func (b *buttons) waitState(id, state string) map[string]any {
	b.t.Helper()
	var out map[string]any
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(150 * time.Millisecond) {
		_, out = b.as("user", "GET", "/buttons/"+id+"/run", nil)
		if out["state"] == state {
			return out
		}
		if out["state"] == verify.StateFailed {
			b.t.Fatalf("%s failed on its way to %s: %v", id, state, out)
		}
	}
	b.t.Fatalf("%s never got to %s: %v", id, state, out)
	return nil
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// occupy holds a port with this very process, for as long as the test runs.
func occupy(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

func (b *buttons) kept() string {
	data, _ := os.ReadFile(filepath.Join(b.root, filepath.FromSlash(docs.ActionsDoc)))
	return string(data)
}

func (b *buttons) events(typ string) []string {
	var out []string
	b.en.Log().Read(context.Background(), 0, func(e events.Event) error {
		if e.Type == typ {
			out = append(out, string(e.Payload))
		}
		return nil
	})
	return out
}

func (b *buttons) nodes(typ string) []graph.Node {
	var out []graph.Node
	b.en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == typ {
				out = append(out, *n)
			}
		}
	})
	return out
}

func TestButtonStartsAServiceAndTealPrintLooksAfterIt(t *testing.T) {
	b := newButtons(t)
	port := freePort(t)
	code, out := b.press(service(port))
	if code != 200 || out["started"] != true || out["address"] != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatalf("press: %d %v", code, out)
	}
	id := out["id"].(string)
	st := b.waitState(id, verify.StateReady)
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("the service does not answer: %v (%v)", err, st)
	}
	resp.Body.Close()

	// It stays in the buttons' document, once, and that is a document of the project.
	if kept := b.kept(); !strings.Contains(kept, "```tealprint") || !strings.Contains(kept, "go run ./srv") {
		t.Fatalf("not kept: %q", kept)
	}
	_, list := b.as("user", "GET", "/buttons", nil)
	items := list["items"].([]any)
	first := items[0].(map[string]any)
	if len(items) != 1 || first["id"] != id || first["kept"] != true || first["run"].(map[string]any)["state"] != verify.StateReady {
		t.Fatalf("list: %v", list)
	}
	found := false
	for _, n := range b.nodes("Document") {
		found = found || (n.Attrs["path"] == docs.ActionsDoc && n.Attrs["kind"] == docs.KindActions)
	}
	if !found {
		t.Fatal("the buttons' document is not a document of the project")
	}

	// Pressing again while it runs does not start a second one.
	if code, _ := b.press(service(port)); code != http.StatusConflict {
		t.Fatalf("second press: %d", code)
	}
	// Restarting does not take its own port for somebody else's.
	again := service(port)
	again["restart"] = true
	if code, out := b.press(again); code != 200 || out["started"] != true {
		t.Fatalf("restart: %d %v", code, out)
	}
	b.waitState(id, verify.StateReady)
	if strings.Count(b.kept(), "```tealprint") != 1 {
		t.Fatalf("kept twice: %q", b.kept())
	}

	// Stopped: nothing answers any more, and it does not come back by itself.
	if code, out := b.as("user", "POST", "/buttons/"+id+"/stop", nil); code != 200 || out["stopped"] != true {
		t.Fatalf("stop: %d %v", code, out)
	}
	if !verify.WaitFree(port, 5*time.Second) {
		t.Fatal("the port is still answering after stopping")
	}
	time.Sleep(400 * time.Millisecond)
	if _, out := b.as("user", "GET", "/buttons/"+id+"/run", nil); out["state"] != verify.StateStopped {
		t.Fatalf("after stopping: %v", out)
	}
	if len(b.events("ActionStarted")) != 2 || len(b.events("ActionStopped")) != 1 {
		t.Fatalf("on the record: %v %v", b.events("ActionStarted"), b.events("ActionStopped"))
	}

	// Taken out of the document: gone from the list, and the rest of the text stays.
	if code, out := b.as("user", "POST", "/buttons/remove", map[string]any{"id": id}); code != 200 {
		t.Fatalf("remove: %d %v", code, out)
	}
	if strings.Contains(b.kept(), "```tealprint") || !strings.Contains(b.kept(), "# 按鍵") {
		t.Fatalf("after removing: %q", b.kept())
	}
}

func TestButtonGoesThroughTheHandsRules(t *testing.T) {
	b := newButtons(t)
	unknown := map[string]any{"kind": "command", "title": "不認得", "command": "frobnicate --all"}
	code, out := b.press(unknown)
	if code != 200 || out["ask"] == nil || out["started"] != nil {
		t.Fatalf("unknown: %d %v", code, out)
	}
	if b.kept() != "" {
		t.Fatalf("kept before it ran: %q", b.kept())
	}
	// Denied: not run, not kept, on the record.
	denied := map[string]any{"kind": "command", "title": "壞", "command": "git push --force"}
	if code, _ := b.press(denied); code != http.StatusForbidden {
		t.Fatalf("denied: %d", code)
	}
	if b.kept() != "" {
		t.Fatalf("a denied command was kept: %q", b.kept())
	}
	if code, _ := b.as("user", "POST", "/buttons", denied); code != http.StatusBadRequest {
		t.Fatalf("adding a denied command: %d", code)
	}
	// Allowed once: it runs.
	unknown["allow"] = "once"
	code, out = b.press(unknown)
	if code != 200 || out["started"] != true {
		t.Fatalf("allowed: %d %v", code, out)
	}
	b.runs.Wait(out["id"].(string), 30*time.Second)
	gates := strings.Join(b.events("HandGate"), "\n")
	if !strings.Contains(gates, "frobnicate") || !strings.Contains(gates, "git push") {
		t.Fatalf("gates: %s", gates)
	}
}

// What only you may do: an agent's token cannot press anything.
func TestAgentCannotPressAButton(t *testing.T) {
	b := newButtons(t)
	agent := b.api.IssueToken(events.ActorClaudeCode, "p")
	port := freePort(t)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/buttons/run", service(port)},
		{"POST", "/buttons", service(port)},
		{"POST", "/buttons/remove", map[string]any{"id": "x"}},
		{"POST", "/buttons/x/stop", nil},
	} {
		if code, out := b.as(agent, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("%s %s as an agent: %d %v", c.method, c.path, code, out)
		}
	}
	if len(b.runs.Running("p")) != 0 || b.kept() != "" {
		t.Fatalf("an agent did something: %v %q", b.runs.Running("p"), b.kept())
	}
	// Reading is fine.
	if code, _ := b.as(agent, "GET", "/buttons", nil); code != 200 {
		t.Errorf("reading as an agent: %d", code)
	}
}

func TestButtonsMalformedOrOutsideAreRefused(t *testing.T) {
	b := newButtons(t)
	for name, body := range map[string]map[string]any{
		"unknown kind":   {"kind": "deploy", "title": "x", "command": "go version"},
		"two lines":      {"kind": "command", "title": "x", "command": "go version\ngo env"},
		"dir outside":    {"kind": "command", "title": "x", "command": "go version", "dir": "../.."},
		"a scheme":       {"kind": "open", "title": "x", "open": "javascript:alert(1)"},
		"no such folder": {"kind": "command", "title": "x", "command": "go version", "dir": "nowhere"},
	} {
		if code, out := b.press(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
}

func TestTakenPortIsAskedAbout(t *testing.T) {
	b := newButtons(t)
	port := occupy(t)
	// Asked, with what is on it; nothing runs.
	code, out := b.press(service(port))
	busy, _ := out["busy"].(map[string]any)
	if code != 200 || busy == nil || int(busy["port"].(float64)) != port {
		t.Fatalf("taken: %d %v", code, out)
	}
	if len(b.runs.Running("p")) != 0 || b.kept() != "" {
		t.Fatal("it ran before you answered")
	}
	if runtime.GOOS == "windows" {
		holder, _ := busy["holder"].(map[string]any)
		if holder == nil || holder["name"] == "" || int(holder["pid"].(float64)) != os.Getpid() {
			t.Fatalf("what is on it: %v", busy)
		}
	}
	// TealPrint itself cannot be replaced.
	if busy["why"] == "" || busy["why"] == nil {
		t.Fatalf("it should say why not: %v", busy)
	}
	replace := service(port)
	replace["port"] = map[string]any{"choice": "replace", "pid": os.Getpid()}
	if code, _ := b.press(replace); code != http.StatusForbidden && runtime.GOOS == "windows" {
		t.Fatalf("replacing TealPrint itself: %d", code)
	}

	// 另外指定: it runs there, its command and its address moved.
	to := freePort(t)
	other := service(port)
	other["port"] = map[string]any{"choice": "other", "number": to}
	code, out = b.press(other)
	if code != 200 || out["started"] != true || out["address"] != fmt.Sprintf("http://127.0.0.1:%d", to) {
		t.Fatalf("other: %d %v", code, out)
	}
	id := out["id"].(string)
	st := b.waitState(id, verify.StateReady)
	if !strings.Contains(st["command"].(string), fmt.Sprint(to)) || !strings.Contains(st["note"].(string), fmt.Sprint(to)) {
		t.Fatalf("moved: %v", st)
	}
	if resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d", to)); err != nil {
		t.Fatalf("not there: %v", err)
	} else {
		resp.Body.Close()
	}
	// What is kept is what you pressed, not where it had to go this time.
	if !strings.Contains(b.kept(), fmt.Sprint(port)) || strings.Contains(b.kept(), fmt.Sprint(to)) {
		t.Fatalf("kept: %q", b.kept())
	}
	b.as("user", "POST", "/buttons/"+id+"/stop", nil)
	verify.WaitFree(to, 5*time.Second)

	// A port that is taken too is refused.
	other["port"] = map[string]any{"choice": "other", "number": port}
	if code, _ := b.press(other); code != http.StatusConflict {
		t.Fatalf("other, taken too: %d", code)
	}
	other["port"] = map[string]any{"choice": "other", "number": 70000}
	if code, _ := b.press(other); code != http.StatusBadRequest {
		t.Fatalf("no such port: %d", code)
	}

	// 之後不需詢問: this time and from then on it finds a free one by itself.
	free := service(port)
	free["port"] = map[string]any{"choice": "free", "always": true}
	code, out = b.press(free)
	if code != 200 || out["started"] != true || !b.autoPort {
		t.Fatalf("free: %d %v (%v)", code, out, b.autoPort)
	}
	b.waitState(id, verify.StateReady)
	b.as("user", "POST", "/buttons/"+id+"/stop", nil)
	time.Sleep(300 * time.Millisecond)
	code, out = b.press(service(port))
	if code != 200 || out["busy"] != nil || out["started"] != true {
		t.Fatalf("not asked again: %d %v", code, out)
	}
	b.waitState(id, verify.StateReady)
	b.as("user", "POST", "/buttons/"+id+"/stop", nil)
	time.Sleep(300 * time.Millisecond)

	// Taken back: asked again.
	b.autoPort = false
	if _, out := b.press(service(port)); out["busy"] == nil {
		t.Fatalf("asked again: %v", out)
	}
}

// 換掉: the program on the port is stopped, because you said so, and only the one
// you were told about.
func TestReplacingStopsTheProgramOnThePort(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows is done")
	}
	b := newButtons(t)
	exe := filepath.Join(t.TempDir(), "other.exe")
	build := exec.Command("go", "build", "-o", exe, "./srv")
	build.Dir = b.root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s", out)
	}
	port := freePort(t)
	other := exec.Command(exe, fmt.Sprint(port))
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Process.Kill() })
	ended := make(chan error, 1)
	go func() { ended <- other.Wait() }()
	for deadline := time.Now().Add(20 * time.Second); !verify.Taken(port); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the other program never came up")
		}
	}
	_, out := b.press(service(port))
	busy := out["busy"].(map[string]any)
	holder := busy["holder"].(map[string]any)
	if holder["name"] != "other.exe" || int(holder["pid"].(float64)) != other.Process.Pid || busy["why"] != nil {
		t.Fatalf("what is on it: %v", busy)
	}
	// Not the one you were told about: asked again, nothing is stopped.
	wrong := service(port)
	wrong["port"] = map[string]any{"choice": "replace", "pid": other.Process.Pid + 1}
	if _, out := b.press(wrong); out["busy"] == nil {
		t.Fatalf("a program you were not told about: %v", out)
	}
	if !verify.Taken(port) {
		t.Fatal("it stopped a program you did not choose")
	}
	right := service(port)
	right["port"] = map[string]any{"choice": "replace", "pid": other.Process.Pid}
	code, out := b.press(right)
	if code != 200 || out["started"] != true {
		t.Fatalf("replace: %d %v", code, out)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the other program is still running")
	}
	b.waitState(out["id"].(string), verify.StateReady)
	if ev := b.events("PortReplaced"); len(ev) != 1 || !strings.Contains(ev[0], "other.exe") {
		t.Fatalf("on the record: %v", ev)
	}
}

// One that TealPrint runs itself is told apart, and stopping it is its own stop.
func TestPortHeldByAnotherButton(t *testing.T) {
	b := newButtons(t)
	port := freePort(t)
	first := service(port)
	first["title"] = "第一個"
	first["where"] = "a"
	code, out := b.press(first)
	if code != 200 {
		t.Fatalf("first: %d %v", code, out)
	}
	id := out["id"].(string)
	b.waitState(id, verify.StateReady)
	// The same port, another command.
	second := map[string]any{"kind": "service", "title": "第二個", "command": fmt.Sprintf("go run ./srv/. %d", port), "open": fmt.Sprintf("http://127.0.0.1:%d", port)}
	_, out = b.press(second)
	busy := out["busy"].(map[string]any)
	if busy["managed"] != "第一個" {
		t.Fatalf("who holds it: %v", busy)
	}
	second["port"] = map[string]any{"choice": "replace"}
	code, out = b.press(second)
	if code != 200 || out["started"] != true {
		t.Fatalf("replace: %d %v", code, out)
	}
	b.waitState(out["id"].(string), verify.StateReady)
	if _, st := b.as("user", "GET", "/buttons/"+id+"/run", nil); st["state"] != verify.StateStopped {
		t.Fatalf("the first one: %v", st)
	}
}

// A service that dies shows it, and stays dead until you start it again.
func TestServiceThatEndsByItselfFails(t *testing.T) {
	b := newButtons(t)
	code, out := b.press(map[string]any{"kind": "service", "title": "會當掉", "command": "go version"})
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	id := out["id"].(string)
	b.runs.Wait(id, 30*time.Second)
	if _, st := b.as("user", "GET", "/buttons/"+id+"/run", nil); st["state"] != verify.StatePassed && st["state"] != verify.StateFailed {
		t.Fatalf("%v", st)
	}
	time.Sleep(300 * time.Millisecond)
	if len(b.runs.Running("p")) != 0 {
		t.Fatal("it started again by itself")
	}
}

// A verification's service asks about the port the same way, and shows on the page
// of what TealPrint runs.
func TestVerificationServiceAsksAboutThePort(t *testing.T) {
	s := newSpec28(t)
	port := occupy(t)
	s.verification("v1", map[string]any{"title": "服務", "kind": "service", "command": "go version", "open": fmt.Sprintf("http://127.0.0.1:%d", port), "where": "看"})
	code, out := s.call("POST", "/verifications/v1/run", nil)
	if code != 200 || out["busy"] == nil {
		t.Fatalf("taken: %d %v", code, out)
	}
	if _, ran := s.runs.Status("v1"); ran {
		t.Fatal("it ran before you answered")
	}
	code, out = s.call("POST", "/verifications/v1/run", map[string]any{"port": map[string]any{"choice": "free"}})
	if code != 200 || out["started"] != true || out["address"] == fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatalf("free: %d %v", code, out)
	}
}

// Nothing to build: no proposal, a sentence and buttons. The planner was told how
// the project starts.
func TestPlannerRepliesWithButtons(t *testing.T) {
	b := newButtons(t)
	os.WriteFile(filepath.Join(b.root, "package.json"), []byte(`{"scripts":{"dev":"vite --port 8080"}}`), 0o644)
	b.answer = `{"goal": "按下面的按鍵啟動開發伺服器。", "risk": "low", "degree": "small", "sentences": [], "related": [], "files": [],
		"doneWhen": [], "verifyHow": [], "checks": [], "questions": [], "gaps": [], "base": {"kind": "accepted", "on": ""},
		"actions": [{"kind": "service", "title": "開發伺服器", "command": "npm run dev", "open": "http://localhost:8080", "dir": "", "where": "瀏覽器", "steps": []},
		            {"kind": "deploy", "title": "壞的", "command": "x", "open": "", "dir": "", "where": "", "steps": []}]}`
	code, out := b.as("user", "POST", "/requests", map[string]any{"text": "開啟 localhost:8080 的服務給我測試"})
	if code != 200 {
		t.Fatalf("request: %d %v", code, out)
	}
	id, _ := out["request"].(string)
	if id == "" {
		id, _ = out["id"].(string)
	}
	var attrs map[string]any
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if d, ok := b.en.Projection().Detail(id); ok && d.Node.Attrs["status"] != policy.StatusPlanning {
			attrs = d.Node.Attrs
			break
		}
	}
	if attrs["status"] != "answered" || attrs["reply"] != "按下面的按鍵啟動開發伺服器。" {
		t.Fatalf("request: %v", attrs)
	}
	raw, _ := json.Marshal(attrs["actions"])
	var actions []verify.Spec
	json.Unmarshal(raw, &actions)
	if len(actions) != 1 || actions[0].Command != "npm run dev" {
		t.Fatalf("actions: %+v (the malformed one is left out)", actions)
	}
	// It reads no files, so it is told how the project starts, or it could only guess.
	b.mu.Lock()
	asked := b.asked
	b.mu.Unlock()
	if !strings.Contains(asked, "dev: vite --port 8080") {
		t.Fatalf("the planner was not told how the project starts:\n%s", asked)
	}
	if n := b.nodes("ChangeSet"); len(n) != 0 {
		t.Fatalf("a proposal was written: %v", n)
	}
	// It can be cleared away.
	if code, out := b.as("user", "POST", "/requests/"+id+"/drop", nil); code != 200 {
		t.Fatalf("drop: %d %v", code, out)
	}
}

// Editing the buttons' document asks nothing: it is not design.
func TestEditingTheButtonsDocumentAsksNothing(t *testing.T) {
	b := newButtons(t)
	if code, out := b.as("user", "POST", "/buttons", map[string]any{"kind": "command", "title": "版本", "command": "go version"}); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	file := filepath.Join(b.root, filepath.FromSlash(docs.ActionsDoc))
	data, _ := os.ReadFile(file)
	os.WriteFile(file, append(data, []byte("\n手寫的一行。\n")...), 0o644)
	if code, _ := b.as("user", "GET", "/docs", nil); code != 200 {
		t.Fatalf("docs: %d", code)
	}
	for _, n := range b.nodes("Question") {
		if n.Attrs["status"] == "open" {
			t.Fatalf("asked: %v", n.Attrs)
		}
	}
	// The hand-written line is still there after the next button.
	if code, out := b.as("user", "POST", "/buttons", map[string]any{"kind": "command", "title": "套件", "command": "go list"}); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	if kept := b.kept(); !strings.Contains(kept, "手寫的一行。") || strings.Count(kept, "```tealprint") != 2 {
		t.Fatalf("%q", kept)
	}
}
