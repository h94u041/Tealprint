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
// about the baseline; 分析拆解 asks first, then writes sentences bound to commits;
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
		`{"groups": [{"intent": "計算傷害", "sentence": "攻擊會依公式扣血。", "under": "戰鬥", "paths": ["src/combat/damage.ts", "not/there.ts"]},
			{"intent": "沒有檔案的一組", "sentence": "不會寫進去。", "under": "戰鬥", "paths": ["not/there.ts"]}]}`,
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
		Docs      map[string]string `json:"docs"`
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
	if len(rel.Sentences) != 1 || len(rel.Sentences[0].IDs) != 0 || len(rel.Sentences[0].Blocks) != 1 || !strings.Contains(rel.Docs[".tealprint/tealprint.md"], "敵人") {
		t.Fatalf("a sentence with no hashid, in a dashed block: %+v", rel)
	}

	// 分析拆解 spends nothing until you agree.
	var started struct {
		Question string `json:"question"`
		Started  bool   `json:"started"`
	}
	call("POST", "/tig/analyze", nil, &started)
	if started.Started || started.Question == "" {
		t.Fatalf("it asks first: %+v", started)
	}
	if strings.Contains(fileText(t, doc), "攻擊") {
		t.Fatal("wrote before you agreed")
	}
	if code := call("POST", "/questions/"+started.Question+"/answer", map[string]any{"answer": "開始分析"}, nil); code != 200 {
		t.Fatalf("answer: %d", code)
	}
	bound := func() string {
		rel = relations{}
		call("GET", "/tig/relations", nil, &rel)
		for _, x := range rel.Sentences {
			if x.Text == "攻擊會依公式扣血。" && len(x.IDs) == 1 && len(x.Blocks) == 1 {
				return x.IDs[0]
			}
		}
		return ""
	}
	end := time.Now().Add(10 * time.Second)
	for bound() == "" && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
	}
	id := bound()
	if id == "" {
		t.Fatalf("no bound sentence: %+v", rel)
	}
	// A guess waits in the inferred document until you agree with it.
	inferred := filepath.Join(filepath.Dir(doc), "inferred.md")
	if text := fileText(t, inferred); !strings.Contains(text, "攻擊會依公式扣血。 <tig l=\"") || strings.Contains(text, "不會寫進去") {
		t.Fatalf("the guesses:\n%s", text)
	}
	if text := fileText(t, doc); strings.Contains(text, "攻擊") {
		t.Fatalf("a guess in the design:\n%s", text)
	}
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
	var withIntents struct {
		Sentences []struct {
			Text    string `json:"text"`
			Intents []struct {
				Short string `json:"short"`
			} `json:"intents"`
		} `json:"sentences"`
	}
	call("GET", "/tig/relations", nil, &withIntents)
	intent := ""
	for _, x := range withIntents.Sentences {
		if x.Text == "攻擊會依公式扣血。" && len(x.Intents) == 1 {
			intent = x.Intents[0].Short
		}
	}
	if code := call("POST", "/tig/intent", map[string]any{"intent": intent, "action": "confirm", "under": "戰鬥"}, nil); code != 200 {
		t.Fatalf("confirm %q: %d", intent, code)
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
