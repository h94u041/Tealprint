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

// The document viewer's whole way (spec 32): opening a project with code asks once
// about the baseline; 逆向標記 asks first, then proposes sentences bound to commits;
// the relations show them, and a sentence leads to its set, which a request starts
// from.
func TestDocumentViewerAndAnalysis(t *testing.T) {
	root := gitRepo(t)
	doc := filepath.Join(root, ".tealprint", "tealprint.md")
	os.MkdirAll(filepath.Dir(doc), 0o755)
	os.WriteFile(doc, []byte("# 專案\n\n## 戰鬥\n\n敵人會被打倒。\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	pl := &scripted{texts: []string{
		`{"matches": [{"line": "L99", "quote": "", "files": ["src/combat/damage.ts"], "why": "沒有這一句"}],
			"sentences": [{"sentence": "攻擊會依公式扣血。", "under": "戰鬥", "files": ["src/combat/damage.ts", "not/there.ts"], "why": "damage.ts 算血量"},
			{"sentence": "不會寫進去。", "under": "戰鬥", "files": ["not/there.ts"], "why": "沒有這個檔案"}]}`,
		`{"goal": "調整傷害", "risk": "low", "degree": "small", "sentences": [], "files": [], "doneWhen": ["可以用"], "questions": [], "gaps": []}`,
	}}

	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Cache: t.TempDir()}
	if err := build.OpenTig(context.Background(), project, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Files:      func(context.Context, string) ([]string, error) { return []string{"src/combat/damage.ts"}, nil },
		Planner:    pl,
		Runner:     &build.Runner{Builder: builder{root}, Tokens: s, MCPURL: func(string) string { return "" }},
		Background: context.Background(),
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

	// Opening a project is like git init: it asks nothing and records no commit.
	var status struct {
		Joined  bool `json:"joined"`
		Commits int  `json:"commits"`
	}
	raw := map[string]any{}
	call("GET", "/tig", nil, &raw)
	if _, asks := raw["askBaseline"]; asks {
		t.Fatalf("it asks: %+v", raw)
	}
	call("GET", "/tig", nil, &status)
	if !status.Joined || status.Commits != 0 {
		t.Fatalf("opened with code: %+v", status)
	}

	type relations struct {
		Docs      map[string]string `json:"docs"` // no longer sent: texts come from docs/{id}
		Sentences []struct {
			Text   string   `json:"text"`
			IDs    []string `json:"ids"`
			Blocks []string `json:"blocks"`
		} `json:"sentences"`
		Blocks []struct {
			ID     string `json:"id"`
			Kind   string `json:"kind"`
			Dashed bool   `json:"dashed"`
		} `json:"blocks"`
	}
	var rel relations
	call("GET", "/tig/relations", nil, &rel)
	if len(rel.Sentences) != 1 || len(rel.Sentences[0].IDs) != 0 || len(rel.Sentences[0].Blocks) != 1 || !strings.Contains(rel.Sentences[0].Text, "敵人") || rel.Docs != nil {
		t.Fatalf("a sentence with no hashid, in a dashed block, and no document texts: %+v", rel)
	}

	// The list is light; one document comes with its texts (P4).
	var list struct {
		Documents []struct {
			ID      string `json:"id"`
			Path    string `json:"path"`
			Content string `json:"content"`
		} `json:"documents"`
	}
	call("GET", "/docs", nil, &list)
	if len(list.Documents) == 0 || list.Documents[0].Content != "" {
		t.Fatalf("the list carries no texts: %+v", list)
	}
	var full struct{ Documents []struct{ Content string } }
	call("GET", "/docs?content=1", nil, &full)
	if len(full.Documents) == 0 || !strings.Contains(full.Documents[0].Content, "敵人") {
		t.Fatalf("asked with content=1: %+v", full)
	}
	var one struct {
		ID      string `json:"id"`
		Content string `json:"content"`
		Text    string `json:"text"`
	}
	call("GET", "/docs/"+list.Documents[0].ID, nil, &one)
	if one.ID != list.Documents[0].ID || !strings.Contains(one.Content, "敵人") || !strings.Contains(one.Text, "敵人") {
		t.Fatalf("one document with what it is kept as and the file now: %+v", one)
	}
	if code := call("GET", "/docs/nope", nil, nil); code != 404 {
		t.Fatalf("an unknown document: %d", code)
	}

	// 逆向標記: the program's part costs nothing and finds nothing to go on here, so
	// the AI's part asks before it spends anything.
	var started struct {
		Question  string `json:"question"`
		Started   bool   `json:"started"`
		Proposed  int    `json:"proposed"`
		OpenFiles int    `json:"openFiles"`
	}
	call("POST", "/tig/analyze", nil, &started)
	if started.Started || started.Question == "" || started.Proposed != 0 || started.OpenFiles == 0 {
		t.Fatalf("it asks first: %+v", started)
	}
	if strings.Contains(fileText(t, doc), "攻擊") {
		t.Fatal("wrote before you agreed")
	}
	if code := call("POST", "/questions/"+started.Question+"/answer", map[string]any{"answer": "讓 AI 讀"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	type linked struct {
		Sentences []struct {
			Text    string   `json:"text"`
			IDs     []string `json:"ids"`
			Blocks  []string `json:"blocks"`
			Intents []struct {
				Short string `json:"short"`
				Links []struct {
					Commit string   `json:"commit"`
					State  string   `json:"state"`
					By     string   `json:"by"`
					Reason string   `json:"reason"`
					Files  []string `json:"files"`
				} `json:"links"`
			} `json:"intents"`
		} `json:"sentences"`
	}
	var props linked
	proposed := func() int {
		props = linked{}
		call("GET", "/tig/relations", nil, &props)
		for i, x := range props.Sentences {
			if x.Text == "攻擊會依公式扣血。" && len(x.Intents) == 1 && len(x.Intents[0].Links) == 1 {
				return i
			}
		}
		return -1
	}
	end := time.Now().Add(10 * time.Second)
	for proposed() < 0 && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
	}
	at := proposed()
	if at < 0 {
		t.Fatalf("no proposal: %+v", props)
	}
	// A proposal binds nothing: no commit on the sentence, and the file stays open.
	guess := props.Sentences[at]
	link := guess.Intents[0].Links[0]
	if len(guess.IDs) != 0 || link.State != "proposed" || link.By != "ai" || link.Reason != "damage.ts 算血量" || fmt.Sprint(link.Files) != "[src/combat/damage.ts]" {
		t.Fatalf("the proposal: %+v", guess)
	}
	for _, x := range props.Sentences {
		if x.Text == "不會寫進去。" {
			t.Fatal("a sentence with no file on the list got in")
		}
	}
	// A guess waits in the inferred document until you agree with it.
	inferred := filepath.Join(filepath.Dir(doc), "inferred.md")
	if text := fileText(t, inferred); !strings.Contains(text, "攻擊會依公式扣血。 <tig l=\"") || strings.Contains(text, "不會寫進去") {
		t.Fatalf("the guesses:\n%s", text)
	}
	if text := fileText(t, doc); strings.Contains(text, "攻擊") {
		t.Fatalf("a guess in the design:\n%s", text)
	}
	id := link.Commit
	var seen struct {
		Kind string `json:"kind"`
		Work struct {
			Acceptance string `json:"acceptance"`
		} `json:"work"`
	}
	if code := call("GET", "/tig/show?ref="+id, nil, &seen); code != 200 || seen.Kind != "work" || seen.Work.Acceptance != "accepted" {
		t.Fatalf("show: %d %+v", code, seen)
	}
	var listed struct {
		Documents []struct {
			Kind string `json:"kind"`
		} `json:"documents"`
	}
	call("GET", "/docs", nil, &listed)
	if !strings.Contains(fmt.Sprint(listed.Documents), "inferred") {
		t.Fatalf("the document list: %+v", listed)
	}
	// Agreeing that the code goes with it agrees with the sentence too.
	intent := guess.Intents[0].Short
	if code := call("POST", "/tig/link", map[string]any{"intent": intent, "work": id, "state": "confirmed"}, nil); code != 200 {
		t.Fatalf("confirm %q: %d", intent, code)
	}
	rel = relations{}
	call("GET", "/tig/relations", nil, &rel)
	matched := false
	for _, x := range rel.Sentences {
		matched = matched || (x.Text == "攻擊會依公式扣血。" && len(x.IDs) == 1 && x.IDs[0] == id && len(x.Blocks) == 1)
	}
	if !matched {
		t.Fatalf("confirmed, it binds: %+v", rel)
	}
	if text := fileText(t, doc); !strings.Contains(text, "攻擊會依公式扣血。 <tig l=\"") {
		t.Fatalf("confirmed, the design:\n%s", text)
	}
	if text := fileText(t, inferred); strings.Contains(text, "攻擊") {
		t.Fatalf("confirmed, the guesses:\n%s", text)
	}

	// The sentence leads to its commit and files; a path that is not there did not get in.
	var set struct {
		Commits []struct {
			Short string `json:"short"`
		} `json:"commits"`
		Files []string `json:"files"`
	}
	call("POST", "/tig/set", map[string]any{"sentences": []string{"攻擊會依公式扣血。"}}, &set)
	if len(set.Commits) != 1 || set.Commits[0].Short != id || fmt.Sprint(set.Files) != "[src/combat/damage.ts]" {
		t.Fatalf("set: %+v", set)
	}

	// A request from that sentence starts from its set.
	var made struct {
		Request string `json:"request"`
	}
	if code := call("POST", "/requests", map[string]any{"text": "調整傷害", "seeds": map[string]any{"sentences": []string{"攻擊會依公式扣血。"}}, "queue": true}, &made); code != 200 && code != 202 {
		t.Fatalf("request: %d", code)
	}
	var flow struct {
		ChangeSets []struct {
			Attrs map[string]any `json:"attrs"`
		} `json:"changeSets"`
	}
	end = time.Now().Add(10 * time.Second)
	for len(flow.ChangeSets) == 0 && time.Now().Before(end) {
		call("GET", "/flow", nil, &flow)
		time.Sleep(50 * time.Millisecond)
	}
	if len(flow.ChangeSets) != 1 || !strings.Contains(fmt.Sprint(flow.ChangeSets[0].Attrs["set"]), "src/combat/damage.ts") {
		t.Fatalf("the proposal's set: %+v", flow.ChangeSets)
	}

	// Removing a construction that changed nothing takes it off the list.
	if code := call("POST", "/changesets/nothing/remove", nil, nil); code != http.StatusNotFound {
		t.Fatalf("removing what is not there: %d", code)
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
