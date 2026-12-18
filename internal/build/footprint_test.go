package build_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
)

func mustNode(t *testing.T, p build.Project, id string) *graph.Node {
	t.Helper()
	d, ok := p.Engine.Projection().Detail(id)
	if !ok {
		t.Fatalf("no %s", id)
	}
	return &d.Node
}

func readFootprint(t *testing.T, p build.Project, id string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(build.FootprintPath(id))))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// While it is a candidate nothing of it is in the project, a footprint included. Once
// it goes in, the file says what happened, and writing it is not a change anyone has
// to look at: not an outside change, not a file of the project, not something a
// reverse marking would read.
func TestAFootprint(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, nil)
	if err := build.TakeBaseline(ctx, p, "測試"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": "q", "type": "Question", "attrs": map[string]any{
		"changeSet": id, "kind": "plan", "status": "answered", "text": "要留多久？", "options": []string{"30 天"}, "answer": "30 天",
	}})}); err != nil {
		t.Fatal(err)
	}
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	var saw llm.Request
	build.RunReview(run, p, id, nil, answering(&saw, parseAnswer(t, `{"items":[{"code":"N1","verdict":"unknown","why":"","evidence":[]}],"unexplained":[]}`), nil))
	if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(build.FootprintPath(id)))); err == nil {
		t.Fatal("a footprint before anything went in")
	}

	if err := build.Confirm(ctx, p, id); err != nil {
		t.Fatal(err)
	}
	f := readFootprint(t, p, id)
	if f["version"] != float64(build.FootprintVersion) || f["goal"] != "刪除帳號" || f["request"] != "我要能刪除帳號" || f["status"] != "confirmed" {
		t.Errorf("%v", f)
	}
	proposal := f["proposal"].(map[string]any)
	if pins := proposal["pins"].([]any); len(pins) != 2 || pins[0].(map[string]any)["ref"] != "i7f3a#2" {
		t.Errorf("pins: %v", proposal["pins"])
	}
	if qs := f["questions"].([]any); len(qs) != 1 || qs[0].(map[string]any)["answer"] != "30 天" {
		t.Errorf("questions: %v", f["questions"])
	}
	review := f["verification"].(map[string]any)["review"].(map[string]any)
	if review["status"] != build.ReviewDone {
		t.Errorf("review: %v", review)
	}
	construction := f["construction"].(map[string]any)
	if construction["builderSaid"] != boast || construction["tree"] == nil || construction["ground"] == nil {
		t.Errorf("construction: %v", construction)
	}
	if f["decision"].(map[string]any)["merged"] != true {
		t.Errorf("decision: %v", f["decision"])
	}

	path := build.FootprintPath(id)
	_, changes, err := build.ExternalChanges(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if strings.Contains(c.Path, "footprint") {
			t.Errorf("it counts as an outside change: %+v", c)
		}
	}
	if files, _ := build.ProjectFiles(ctx, p.Root, nil); slices.Contains(files, path) {
		t.Errorf("it counts as the project's file: %v", files)
	}
	snap, err := build.TakeSnapshot(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := p.Tig().Content(ctx, snap.Tree, path); content != nil {
		t.Error("it is in a snapshot")
	}
	rev, err := p.Tig().Reverse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(rev.OpenFiles, path) {
		t.Errorf("reverse marking would read it: %v", rev.OpenFiles)
	}
}

// Discarding one is recorded too: someone taking over learns it was tried.
func TestADiscardedFootprint(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, nil)
	if err := build.Undo(ctx, p, id); err != nil {
		t.Fatal(err)
	}
	f := readFootprint(t, p, id)
	if d := f["decision"].(map[string]any); d["discarded"] != true || d["merged"] != false {
		t.Errorf("%v", d)
	}
}

// What looks like a secret does not reach the file, wherever it was.
func TestAFootprintHasNoSecrets(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, nil)
	const key = "sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789"
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{
		cmd(engine.CreateNode, 0, map[string]any{"id": "q", "type": "Question", "attrs": map[string]any{
			"changeSet": id, "kind": "plan", "status": "answered", "text": "金鑰放哪？", "answer": "API_KEY=" + key,
		}}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := build.Confirm(ctx, p, id); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(build.FootprintPath(id))))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), key) || strings.Contains(string(raw), "abcdefghijklmnop") {
		t.Errorf("the key reached the file:\n%s", raw)
	}
	if !strings.Contains(string(raw), "〔已過濾〕") {
		t.Errorf("no trace of filtering:\n%s", raw)
	}
}

func TestScrubSecrets(t *testing.T) {
	for _, secret := range []string{
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz",
		"ghp_abcdefghijklmnopqrstuvwxyz012345",
		"github_pat_abcdefghijklmnopqrstuvwxyz012345",
		"glpat-abcdefghijklmnopqrst",
		"xoxb-123456789012-abcdefghijkl",
		"AKIAIOSFODNN7EXAMPLE",
		"AIzaSyD-abcdefghijklmnopqrstuvwxyz012345",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTYifQ.abcdefghijklmnop",
		"Bearer abcdefghijklmnopqrstuvwxyz",
		"-----BEGIN RSA PRIVATE KEY-----\nabc\ndef\n-----END RSA PRIVATE KEY-----",
		`password: "hunter2hunter2"`,
		"token=abc123def456",
	} {
		out := build.ScrubSecrets("前面 " + secret + " 後面")
		if !strings.Contains(out, "〔已過濾〕") || !strings.Contains(out, "前面") {
			t.Errorf("%q -> %q", secret, out)
		}
		if strings.Contains(out, "hunter2") || strings.Contains(out, "abcdefghijkl") || strings.Contains(out, "abc123") || strings.Contains(out, "AKIAIOSFODNN7") {
			t.Errorf("%q -> %q", secret, out)
		}
	}
	for _, plain := range []string{"這句沒有祕密", "the token is valid", "password: ok", "git commit -m fix", "sk-short"} {
		if out := build.ScrubSecrets(plain); out != plain {
			t.Errorf("%q -> %q", plain, out)
		}
	}
}
