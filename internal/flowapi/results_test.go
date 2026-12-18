package flowapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/verify"
)

// stagesOf reads the verification page's list.
func (b *buttons) stagesOf(t *testing.T) []map[string]any {
	t.Helper()
	req, _ := http.NewRequest("GET", b.srv.URL+"/v1/projects/p/verifications", nil)
	req.Header.Set("Authorization", "Bearer user")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A new project has nothing to look at yet: the page reads a list, even an empty one.
func TestNothingToLookAtIsAnEmptyList(t *testing.T) {
	b := newButtons(t)
	req, _ := http.NewRequest("GET", b.srv.URL+"/v1/projects/p/verifications", nil)
	req.Header.Set("Authorization", "Bearer user")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if got := strings.TrimSpace(string(body)); got != "[]" {
		t.Fatalf("got %s, want []", got)
	}
}

// Asking on the page never ends in silence: until there is something to press, the page
// says what became of it. Asked anywhere else, it stays where it was asked.
func TestWhatYouAskedHereSaysWhatBecameOfIt(t *testing.T) {
	b := newButtons(t)
	node := func(id, typ string, attrs map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"id": id, "type": typ, "attrs": attrs})
		if _, err := b.en.Execute(t.Context(), events.ActorTealPrint, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
			t.Fatal(err)
		}
	}
	asked := func(id, status string, more map[string]any) {
		t.Helper()
		attrs := map[string]any{"name": id, "text": id, "status": status, "verify": true}
		for k, v := range more {
			attrs[k] = v
		}
		node(id, "Request", attrs)
	}
	asked("r-looking", "planning", nil)
	asked("r-broken", "failed", map[string]any{"error": "模型沒有回應"})
	asked("r-said", "answered", map[string]any{"reply": "這個專案還沒有東西可以看。"})
	asked("r-quiet", "answered", nil)
	asked("r-question", "planned", nil)
	node("c-question", "ChangeSet", map[string]any{"name": "問", "request": "r-question", "status": "waiting_answers", "goal": "先確認怎麼跑"})
	asked("r-proposal", "planned", nil)
	node("c-proposal", "ChangeSet", map[string]any{"name": "提", "request": "r-proposal", "status": "proposed", "goal": "先補一個測試"})
	asked("r-built", "planned", nil)
	node("c-built", "ChangeSet", map[string]any{"name": "好", "request": "r-built", "status": "built", "goal": "做好了"})
	asked("r-gone", "dropped", map[string]any{"reply": "不要了"})
	asked("r-stopped", "canceled", nil)
	node("r-elsewhere", "Request", map[string]any{"name": "elsewhere", "text": "elsewhere", "status": "planning"})

	got := map[string]map[string]any{}
	for _, s := range b.stagesOf(t) {
		if s["source"] == "request" {
			got[s["id"].(string)] = s
		}
	}
	want := map[string][2]string{
		"r-looking":  {"planning", ""},
		"r-broken":   {"failed", "模型沒有回應"},
		"r-said":     {"answered", "這個專案還沒有東西可以看。"},
		"r-question": {"waiting_answers", "先確認怎麼跑"},
		"r-proposal": {"proposed", "先補一個測試"},
	}
	for id, w := range want {
		s := got[id]
		if s == nil {
			t.Errorf("%s is not on the page", id)
			continue
		}
		reply, _ := s["reply"].(string)
		if s["status"] != w[0] || reply != w[1] {
			t.Errorf("%s: got %v %q, want %v", id, s["status"], reply, w)
		}
	}
	if got["r-question"] != nil && got["r-question"]["changeSet"] != "c-question" {
		t.Errorf("the question leads nowhere: %v", got["r-question"]["changeSet"])
	}
	for _, id := range []string{"r-quiet", "r-built", "r-gone", "r-stopped", "r-elsewhere"} {
		if got[id] != nil {
			t.Errorf("%s should not be on the page: %v", id, got[id])
		}
	}
}

func findStage(stages []map[string]any, source string) map[string]any {
	for _, s := range stages {
		if s["source"] == source {
			return s
		}
	}
	return nil
}

func itemsOf(stage map[string]any) []map[string]any {
	raw, _ := stage["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		out = append(out, it.(map[string]any))
	}
	return out
}

func (b *buttons) answeredRequest(t *testing.T, id, text string, scope []string, actions []map[string]any) {
	t.Helper()
	attrs := map[string]any{"name": text, "text": text, "status": "answered", "reply": "按下面的按鍵。", "actions": actions}
	if scope != nil {
		attrs["scope"] = scope
	}
	raw, _ := json.Marshal(map[string]any{"id": id, "type": "Request", "attrs": attrs})
	if _, err := b.en.Execute(t.Context(), events.ActorTealPrint, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
}

// Whatever offered it, it is listed the same way, and only once.
func TestEverythingToLookAtIsOnOnePage(t *testing.T) {
	b := newButtons(t)
	if stages := b.stagesOf(t); len(stages) != 0 {
		t.Fatalf("nothing yet: %v", stages)
	}
	asked := map[string]any{"kind": "command", "title": "跑測試", "command": "go version"}
	b.answeredRequest(t, "019a0000-0000-7000-8000-000000000001", "我要驗證成果", []string{"blockA"}, []map[string]any{
		asked,
		{"kind": "deploy", "title": "模型寫壞的", "command": "x"},
	})
	if code, out := b.as("user", "POST", "/buttons", map[string]any{"kind": "open", "title": "看文件", "open": "README.md"}); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	// Kept too, so it must not come twice.
	if code, out := b.as("user", "POST", "/buttons", asked); code != 200 {
		t.Fatalf("add: %d %v", code, out)
	}
	stages := b.stagesOf(t)
	request := findStage(stages, "request")
	if request == nil || request["goal"] != "我要驗證成果" || request["reply"] != "按下面的按鍵。" {
		t.Fatalf("request stage: %v", stages)
	}
	if blocks, _ := request["blocks"].([]any); len(blocks) != 1 || blocks[0] != "blockA" {
		t.Fatalf("it should know its block: %v", request["blocks"])
	}
	items := itemsOf(request)
	if len(items) != 1 || items[0]["title"] != "跑測試" || items[0]["source"] != "button" || items[0]["kept"] != true {
		t.Fatalf("what the model wrote that is not a button is left out: %v", items)
	}
	kept := findStage(stages, "kept")
	if kept == nil {
		t.Fatalf("kept stage: %v", stages)
	}
	if items := itemsOf(kept); len(items) != 1 || items[0]["title"] != "看文件" {
		t.Fatalf("a button that is listed above is not listed twice: %v", items)
	}
	if findStage(stages, "live") != nil {
		t.Fatalf("nothing runs: %v", stages)
	}
}

// What runs and is listed nowhere else can still be seen and stopped.
func TestWhatElseRunsIsListedToo(t *testing.T) {
	b := newButtons(t)
	s := verify.Button(verify.Spec{Kind: verify.KindCommand, Title: "慢的", Command: slowCommand()})
	b.runs.Start(t.Context(), verify.Job{ID: "elsewhere", Project: "p", Root: b.root, Kind: s.Kind, Command: s.Command, Title: s.Title})
	defer b.runs.Stop("elsewhere")
	live := findStage(b.stagesOf(t), "live")
	if live == nil {
		t.Fatal("it should be listed")
	}
	if items := itemsOf(live); len(items) != 1 || items[0]["id"] != "elsewhere" || items[0]["source"] != "live" {
		t.Fatalf("items: %v", items)
	}
}

// A command's result is also what it left behind, whatever that is.
func TestAButtonSaysWhatItProduced(t *testing.T) {
	b := newButtons(t)
	time.Sleep(150 * time.Millisecond) // what the test set up is older than the run
	spec := map[string]any{"kind": "command", "title": "產生", "command": "go version > made.txt"}
	code, out := b.as("user", "POST", "/buttons/run", spec)
	if code != 200 || out["started"] != true {
		t.Fatalf("run: %d %v", code, out)
	}
	id, _ := out["id"].(string)
	if !b.runs.Wait(id, 30*time.Second) {
		t.Fatal("it did not end")
	}
	stages := b.stagesOf(t)
	kept := findStage(stages, "kept")
	if kept == nil {
		t.Fatalf("stages: %v", stages)
	}
	run, _ := itemsOf(kept)[0]["run"].(map[string]any)
	produced, _ := run["produced"].([]any)
	if len(produced) != 1 || produced[0] != "made.txt" {
		t.Fatalf("produced: %v", run)
	}
}

func (b *buttons) rawFile(t *testing.T, who, path string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("GET", b.srv.URL+"/v1/projects/p/results/file?path="+path, nil)
	req.Header.Set("Authorization", "Bearer "+who)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data), resp.Header
}

func TestAResultFileIsOnlyInTheProjectAndOnlyForYou(t *testing.T) {
	b := newButtons(t)
	os.MkdirAll(filepath.Join(b.root, "out"), 0o755)
	os.WriteFile(filepath.Join(b.root, "out", "chart.svg"), []byte("<svg/>"), 0o644)
	code, body, head := b.rawFile(t, "user", "out/chart.svg")
	if code != 200 || body != "<svg/>" {
		t.Fatalf("file: %d %q", code, body)
	}
	// The page decides how to draw it: the answer itself is never something to run.
	if head.Get("Content-Type") != "application/octet-stream" || head.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", head)
	}
	outside := filepath.Join(filepath.Dir(b.root), "secret.txt")
	os.WriteFile(outside, []byte("secret"), 0o644)
	defer os.Remove(outside)
	for _, path := range []string{"../secret.txt", "out/../../secret.txt", ".git/config", outside, "nothing.txt"} {
		if code, body, _ := b.rawFile(t, "user", path); code == 200 || strings.Contains(body, "secret") {
			t.Errorf("%s: %d %q", path, code, body)
		}
	}
	if code, body, _ := b.rawFile(t, b.api.IssueToken(events.ActorClaudeCode, "p"), "out/chart.svg"); code != 403 {
		t.Fatalf("an agent's token: %d %q", code, body)
	}
}

func TestAskingWhetherAPageCanBeShown(t *testing.T) {
	b := newButtons(t)
	refuses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
	}))
	defer refuses.Close()
	allows := httptest.NewServer(http.NotFoundHandler())
	defer allows.Close()
	if code, out := b.as("user", "POST", "/frame", map[string]any{"url": refuses.URL}); code != 200 || out["refusal"] == "" {
		t.Fatalf("refuses: %d %v", code, out)
	}
	if code, out := b.as("user", "POST", "/frame", map[string]any{"url": allows.URL}); code != 200 || out["refusal"] != "" {
		t.Fatalf("allows: %d %v", code, out)
	}
	for _, url := range []string{"file:///C:/x", "javascript:alert(1)", "README.md"} {
		if code, _ := b.as("user", "POST", "/frame", map[string]any{"url": url}); code != 400 {
			t.Errorf("%s: %d", url, code)
		}
	}
	if code, _ := b.as(b.api.IssueToken(events.ActorClaudeCode, "p"), "POST", "/frame", map[string]any{"url": allows.URL}); code != 403 {
		t.Fatalf("an agent's token: %d", code)
	}
}

// A window can only be asked for by you, and only of this project's runs.
func TestGoingToAWindowIsYours(t *testing.T) {
	b := newButtons(t)
	if code, _ := b.as(b.api.IssueToken(events.ActorClaudeCode, "p"), "POST", "/buttons/x/focus", nil); code != 403 {
		t.Fatalf("an agent's token: %d", code)
	}
	if code, out := b.as("user", "POST", "/buttons/nothing/focus", nil); code != 200 || out["focused"] != false {
		t.Fatalf("nothing there: %d %v", code, out)
	}
	b.runs.Start(t.Context(), verify.Job{ID: "theirs", Project: "other", Root: b.root, Kind: verify.KindCommand, Command: slowCommand()})
	defer b.runs.Stop("theirs")
	if code, _ := b.as("user", "POST", "/buttons/theirs/focus", nil); code != 404 {
		t.Fatalf("another project's run: %d", code)
	}
}

// slowCommand runs long enough to be looked at.
func slowCommand() string {
	if runtime.GOOS == "windows" {
		return "ping -n 30 127.0.0.1"
	}
	return "sleep 30"
}
