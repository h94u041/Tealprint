package flowapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// What the screens need to lead from one thing to another: every intent and what
// happened to it, what two intents have to do with each other, which documents
// link to which, and every block a file is in.
func TestWhatTheScreensLinkThrough(t *testing.T) {
	root := gitRepo(t)
	dir := filepath.Join(root, ".tealprint")
	os.MkdirAll(dir, 0o755)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "tealprint.md"), []byte("# 專案\n\n細節見[付款](pay.md)，程式見[購物車](../src/cart.ts)，還有[不存在的](gone.md)。\n\n## 戰鬥\n\n敵人會被打倒。\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "pay.md"), []byte("# 付款文件\n\n回到[主文檔](tealprint.md)。\n\n可以刷卡。\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "lonely.md"), []byte("# 沒人連到\n\n孤單的一句。\n"), 0o644)
	os.WriteFile(filepath.Join(root, "src", "cart.ts"), []byte("export const cart = 1;\n"), 0o644)
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	s := api.New(oneProject{api.Runtime{Engine: en, Types: reg}}, "user")
	project := build.Project{ID: "p", Root: root, Engine: en, Objects: st, Cache: t.TempDir()}
	ctx := context.Background()
	if err := build.OpenTig(ctx, project, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	flowapi.Mount(s, flowapi.Deps{
		Project:    func(context.Context, string) (build.Project, error) { return project, nil },
		Files:      func(context.Context, string) ([]string, error) { return []string{"src/cart.ts"}, nil },
		Planner:    &scripted{},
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

	// What the documents say about each other: only what is written down.
	var graph struct {
		Docs []struct {
			Path   string `json:"path"`
			Title  string `json:"title"`
			Main   bool   `json:"main"`
			Orphan bool   `json:"orphan"`
			Files  int    `json:"files"`
		} `json:"docs"`
		Links []struct {
			From  string   `json:"from"`
			To    string   `json:"to"`
			Under []string `json:"under"`
		} `json:"links"`
		Missing []struct {
			Path    string `json:"path"`
			Message string `json:"message"`
		} `json:"missing"`
	}
	if code := call("GET", "/tig/docgraph", nil, &graph); code != 200 {
		t.Fatalf("docgraph: %d", code)
	}
	docs := map[string]string{}
	for _, d := range graph.Docs {
		switch {
		case d.Main:
			docs[d.Path] = "main " + d.Title + fmt.Sprint(d.Files)
		case d.Orphan:
			docs[d.Path] = "orphan " + d.Title
		default:
			docs[d.Path] = d.Title
		}
	}
	if docs[".tealprint/tealprint.md"] != "main 專案1" || docs[".tealprint/pay.md"] != "付款文件" || docs[".tealprint/lonely.md"] != "orphan lonely.md" {
		t.Fatalf("the documents: %+v", docs)
	}
	links := map[string]bool{}
	for _, l := range graph.Links {
		links[l.From+">"+l.To] = true
	}
	if len(links) != 2 || !links[".tealprint/tealprint.md>.tealprint/pay.md"] || !links[".tealprint/pay.md>.tealprint/tealprint.md"] {
		t.Fatalf("the links: %+v", graph.Links)
	}
	if len(graph.Missing) != 1 || !strings.Contains(graph.Missing[0].Message, "gone.md") {
		t.Fatalf("a link to nothing: %+v", graph.Missing)
	}

	// A document the chain reads is a document of the project, once; one it does
	// not read stays out.
	type listed struct {
		Documents []struct {
			Name    string `json:"name"`
			Kind    string `json:"kind"`
			Path    string `json:"path"`
			Version int    `json:"version"`
		} `json:"documents"`
	}
	for range 2 {
		var l listed
		call("GET", "/docs", nil, &l)
		kinds := map[string]string{}
		for _, d := range l.Documents {
			if _, twice := kinds[d.Path]; twice {
				t.Fatalf("listed twice: %+v", l.Documents)
			}
			kinds[d.Path] = fmt.Sprint(d.Kind, " ", d.Name, " ", d.Version)
		}
		if kinds[".tealprint/pay.md"] != "detail 付款文件 1" || kinds[".tealprint/tealprint.md"] == "" || kinds[".tealprint/lonely.md"] != "" {
			t.Fatalf("the documents listed: %+v", kinds)
		}
	}

	// Every intent, one that no longer stands too.
	repo := project.Tig()
	mark := func(sentence string, in tig.MarkInput) {
		t.Helper()
		in.Sentence, in.State, in.By, in.Via, in.Actor = sentence, tig.IntentConfirmed, tig.ByHuman, tig.ViaDirect, events.ActorUser
		if _, err := repo.Mark(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	mark("敵人會被打倒。", tig.MarkInput{})
	mark("可以刷卡。", tig.MarkInput{Path: ".tealprint/pay.md"})
	type row struct {
		Short string `json:"short"`
		Text  string `json:"text"`
		State string `json:"state"`
	}
	var intents []row
	call("GET", "/tig/intents", nil, &intents)
	short := map[string]string{}
	for _, i := range intents {
		short[i.Text] = i.Short
	}
	enemy, card := short["敵人會被打倒。"], short["可以刷卡。"]
	if len(intents) != 2 || enemy == "" || card == "" {
		t.Fatalf("the intents: %+v", intents)
	}

	// Your decision on a relation stands, and only a decision is taken here.
	if code := call("POST", "/tig/relate", map[string]any{"from": enemy, "to": card, "kind": "depends_on", "state": "proposed"}, nil); code != http.StatusConflict {
		t.Fatalf("a proposal is not a decision: %d", code)
	}
	if code := call("POST", "/tig/relate", map[string]any{"from": enemy, "to": card, "kind": "depends_on", "state": "confirmed", "reason": "打倒之後才收錢"}, nil); code != 200 {
		t.Fatalf("relate: %d", code)
	}
	var shown struct {
		Intent struct {
			Relations []struct {
				Kind  string `json:"kind"`
				With  string `json:"with"`
				State string `json:"state"`
				By    string `json:"by"`
			} `json:"relations"`
		} `json:"intent"`
	}
	call("GET", "/tig/show?ref="+enemy, nil, &shown)
	if r := shown.Intent.Relations; len(r) != 1 || r[0].With != card || r[0].State != "confirmed" || r[0].By != tig.ByHuman {
		t.Fatalf("the relation: %+v", r)
	}

	// What happened to an intent, in order, also after it stopped standing.
	if code := call("POST", "/tig/intent", map[string]any{"intent": card, "action": "retire", "reason": "不刷卡了"}, nil); code != 200 {
		t.Fatalf("retire: %d", code)
	}
	var history struct {
		Short string `json:"short"`
		State string `json:"state"`
		Log   []struct {
			Kind   string `json:"kind"`
			Reason string `json:"reason"`
		} `json:"log"`
	}
	if code := call("GET", "/tig/intents/"+url.PathEscape(card)+"/log", nil, &history); code != 200 {
		t.Fatalf("log: %d", code)
	}
	if history.Short != card || len(history.Log) < 2 || history.Log[len(history.Log)-1].Reason != "不刷卡了" {
		t.Fatalf("the history: %+v", history)
	}
	if code := call("GET", "/tig/intents/inothere/log", nil, nil); code != http.StatusNotFound {
		t.Fatalf("no such intent: %d", code)
	}
	intents = nil
	call("GET", "/tig/intents", nil, &intents)
	retired := false
	for _, i := range intents {
		retired = retired || (i.Short == card && i.State != tig.IntentConfirmed)
	}
	if len(intents) != 2 || !retired {
		t.Fatalf("one that no longer stands is still listed: %+v", intents)
	}

	// A commit says whether it was accepted, and a block which commits built it;
	// a file says every block it is in.
	if _, err := repo.StartWork(ctx, nil, "改購物車", events.ActorUser); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "src", "cart.ts"), []byte("export const cart = 2;\n"), 0o644)
	if _, err := repo.RecordStep(ctx, tig.StepInput{Kind: tig.StepEdit, Note: "改購物車"}); err != nil {
		t.Fatal(err)
	}
	w, err := repo.FinishWork(ctx, tig.ResultDone, nil)
	if err != nil {
		t.Fatal(err)
	}
	var commits []struct {
		Short      string `json:"short"`
		Acceptance string `json:"acceptance"`
	}
	if code := call("GET", "/tig/commits", nil, &commits); code != 200 || len(commits) != 1 || commits[0].Acceptance != "candidate" {
		t.Fatalf("the commit: %d %+v", code, commits)
	}
	mark("敵人會被打倒。", tig.MarkInput{IDs: []string{commits[0].Short}})
	build.ForgetPicture(project)
	var rel struct {
		Blocks []struct {
			ID      string   `json:"id"`
			Commits []string `json:"commits"`
		} `json:"blocks"`
	}
	call("GET", "/tig/relations", nil, &rel)
	built := ""
	for _, b := range rel.Blocks {
		if fmt.Sprint(b.Commits) == "["+commits[0].Short+"]" {
			built = b.ID
		}
	}
	if built == "" {
		t.Fatalf("no block says commit %s (%s) built it: %+v", commits[0].Short, w.ID, rel.Blocks)
	}
	var file struct {
		Block  string   `json:"block"`
		Blocks []string `json:"blocks"`
	}
	if code := call("GET", "/files/content?path="+url.QueryEscape("src/cart.ts"), nil, &file); code != 200 || fmt.Sprint(file.Blocks) != "["+built+"]" || file.Block != built {
		t.Fatalf("the file's blocks: %d %+v, want %s", code, file, built)
	}
}
