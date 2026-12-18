package docs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/capability"
	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// model answers the questions call, then the writing call.
type model struct {
	mu      sync.Mutex
	prompts []string
}

func (m *model) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prompts = append(m.prompts, req.Messages[0].Text)
	if _, ok := req.Schema["properties"].(map[string]any)["questions"]; ok {
		return llm.Response{Text: `{"summary": "一個回合制戰鬥遊戲", "questions": [
			{"text": "這個遊戲給誰玩？", "header": "玩家", "multiSelect": false, "choices": [
				{"label": "自己", "description": "自己玩", "detail": "不用顧慮別人的裝置。"},
				{"label": "朋友", "description": "給朋友玩", "detail": "要能分享。"}]},
			{"text": "要支援手機嗎？", "options": ["要", "不要"]}]}`}, nil
	}
	return llm.Response{Text: `{"markdown": "# 戰鬥遊戲\n\n## 目的\n給朋友玩的回合制戰鬥。\n", "blocks": ["B1"]}`}, nil
}

func setup(t *testing.T) (*engine.Engine, *memory.Store, string) {
	t.Helper()
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	raw, _ := json.Marshal(map[string]any{"id": "combat", "type": "Block", "attrs": map[string]any{"name": "戰鬥", "status": "constructed"}})
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	return en, st, t.TempDir()
}

// The project document: questions first, then the document, linked to blocks;
// every version on record.
func TestProjectDocumentIsAskedThenWritten(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	os.WriteFile(filepath.Join(root, "README.md"), []byte("# 戰鬥遊戲\n"), 0o644)
	m := &model{}
	env := docs.Env{Engine: en, Objects: st, Root: root, Files: []string{"README.md", "src/combat/damage.ts"}, LLM: m}

	written := func() bool {
		var ok bool
		en.Projection().Read(func(g *graph.Graph, _ int64) { ok = docs.Written(g) })
		return ok
	}
	if written() {
		t.Fatal("a new project has no working document")
	}
	docID, err := docs.Ask(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[0], "戰鬥遊戲") || !strings.Contains(m.prompts[0], "戰鬥") {
		t.Errorf("the model did not see the README and the blueprint:\n%s", m.prompts[0])
	}
	// It is written after the questions are answered.
	if err := docs.Write(ctx, env, docID); err != docs.ErrOpenQuestions {
		t.Fatalf("write with open questions = %v", err)
	}
	var answer []engine.Command
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if e.Type == "asks_about" && e.To == docID {
				q, _ := g.Node(e.From)
				// Described options (spec 25) and the older labels-only form.
				if q.Attrs["header"] == "玩家" && (fmt.Sprint(q.Attrs["options"]) != "[自己 朋友]" || len(q.Attrs["choices"].([]any)) != 2) {
					t.Errorf("question = %v", q.Attrs)
				}
				if q.Attrs["header"] == nil && fmt.Sprint(q.Attrs["options"]) != "[要 不要]" {
					t.Errorf("question = %v", q.Attrs)
				}
				raw, _ := json.Marshal(map[string]any{"id": q.ID, "attrs": map[string]any{"answer": "朋友", "status": "answered"}})
				answer = append(answer, engine.Command{Type: engine.UpdateNode, ExpectedRevision: q.Revision, Payload: raw})
			}
		}
	})
	if _, err := en.Execute(ctx, events.ActorUser, answer); err != nil {
		t.Fatal(err)
	}
	// Something added while waiting is an answer of its own (spec 25).
	if err := docs.Supplement(ctx, en, docID, "要有排行榜"); err != nil {
		t.Fatal(err)
	}
	answers, open := docs.Questions(en, docID)
	if open != 0 || len(answers) != 3 || docs.Supplements(en, docID) != 1 {
		t.Fatalf("answers = %v, open = %d", answers, open)
	}
	if err := docs.Write(ctx, env, docID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[1], "答：朋友") || !strings.Contains(m.prompts[1], "問："+docs.SupplementQuestion+"\n  答：要有排行榜") {
		t.Errorf("the writer did not see the answers:\n%s", m.prompts[1])
	}
	data, err := os.ReadFile(filepath.Join(root, ".tealprint", "tealprint.md"))
	if err != nil || !strings.Contains(string(data), "給朋友玩") {
		t.Fatalf("the file: %q %v", data, err)
	}
	if !written() {
		t.Fatal("the project has its working document now")
	}

	// The user edits the file outside TealPrint: recorded as their version.
	os.WriteFile(filepath.Join(root, ".tealprint", "tealprint.md"), []byte("# 戰鬥遊戲\n\n## 目的\n公開發行的回合制戰鬥。\n"), 0o644)
	edits, err := docs.Sync(ctx, en, st, root)
	if err != nil || len(edits) != 1 || edits[0].Version != 2 || !strings.Contains(edits[0].Before, "給朋友玩") {
		t.Fatalf("sync = %+v %v", edits, err)
	}
	if again, _ := docs.Sync(ctx, en, st, root); len(again) != 0 {
		t.Fatalf("an edit is recorded once: %+v", again)
	}
	versions, _ := docs.Versions(ctx, en.Log(), docID)
	if len(versions) != 2 || versions[0].Actor != events.ActorTealPrint || versions[1].Actor != events.ActorUser {
		t.Fatalf("versions = %+v", versions)
	}
}

// tig writing its marks is not anyone editing the document.
func TestOnlyMarksChangingIsNotAnEdit(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	path := filepath.Join(root, ".tealprint", "tealprint.md")
	os.MkdirAll(filepath.Dir(path), 0o755)
	write := func(s string) []docs.Edit {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		edits, err := docs.Sync(ctx, en, st, root)
		if err != nil {
			t.Fatal(err)
		}
		return edits
	}
	write("# 遊戲\n\n可以存檔。  \n\n| a | b |\n")
	for _, c := range []struct {
		what, content string
		marksOnly     bool
	}{
		{"a mark added", "# 遊戲\n\n可以存檔。 <tig l=\"05df3c\"/>\n\n| a | b |\n", true},
		{"a mark changed, with n", "# 遊戲\n\n可以存檔。 <tig l=\"6f966a\" n=\"2\"/>\n\n| a | b |\n", true},
		{"a mark in a table", "# 遊戲\n\n可以存檔。 <tig l=\"6f966a\" n=\"2\"/>\n\n| a | b <tig l=\"4ab628\"/> |\n", true},
		{"marks taken out", "# 遊戲\n\n可以存檔。\n\n| a | b |\n", true},
		{"a word changed, with a mark", "# 遊戲\n\n可以讀檔。 <tig l=\"05df3c\"/>\n\n| a | b |\n", false},
		{"a line added", "# 遊戲\n\n可以讀檔。 <tig l=\"05df3c\"/>\n\n連線對戰。\n\n| a | b |\n", false},
	} {
		edits := write(c.content)
		if len(edits) != 1 || edits[0].MarksOnly != c.marksOnly {
			t.Errorf("%s: %+v", c.what, edits)
		}
	}
}

// A document written by someone else (or cloned) is taken in.
func TestAnExistingProjectDocumentIsTakenIn(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755)
	os.WriteFile(filepath.Join(root, ".tealprint", "tealprint.md"), []byte("# 已經寫好的文檔\n"), 0o644)
	if _, err := docs.Sync(ctx, en, st, root); err != nil {
		t.Fatal(err)
	}
	var ok bool
	en.Projection().Read(func(g *graph.Graph, _ int64) { ok = docs.Written(g) })
	if !ok {
		t.Fatal("the existing document was not taken in")
	}
}

// A new project gets its main document when it is opened: only its title, not
// a version, so 開始問答 still writes the first one.
func TestANewProjectGetsItsMainDocument(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	path := filepath.Join(root, ".tealprint", "tealprint.md")
	if wrote, err := docs.Seed(ctx, en, root, "Catsyphus"); err != nil || !wrote {
		t.Fatalf("seed = %v %v", wrote, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "# Catsyphus\n" {
		t.Fatalf("main document = %q", data)
	}
	project := func() graph.Node {
		var n graph.Node
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			if d := docs.ProjectDoc(g); d != nil {
				n = *d
			}
		})
		return n
	}
	written := func() bool {
		var ok bool
		en.Projection().Read(func(g *graph.Graph, _ int64) { ok = docs.Written(g) })
		return ok
	}
	if d := project(); d.Attrs["status"] != docs.StatusNew || d.Attrs["version"] != nil {
		t.Fatalf("the document: %v", d.Attrs)
	}
	// Not taken in as yours, not even with tig's mark on the title.
	os.WriteFile(path, []byte("# Catsyphus <tig l=\"05df3c\"/>\n"), 0o644)
	if edits, err := docs.Sync(ctx, en, st, root); err != nil || len(edits) != 0 || written() {
		t.Fatalf("sync took the title in: %+v %v", edits, err)
	}
	if err := docs.Refresh(ctx, en, st, root, ".tealprint/tealprint.md", events.ActorTealPrint, "同步文檔的行標記"); err != nil || written() {
		t.Fatalf("a mark on the title made a version: %v", err)
	}
	// Opened again: what is there stays.
	if wrote, _ := docs.Seed(ctx, en, root, "Catsyphus"); wrote {
		t.Fatal("seeded twice")
	}
	// 開始問答 starts on the same document and writes its first version.
	m := &model{}
	env := docs.Env{Engine: en, Objects: st, Root: root, LLM: m}
	docID, err := docs.Ask(ctx, env)
	if err != nil || docID != project().ID || project().Attrs["status"] != docs.StatusAsking {
		t.Fatalf("ask = %s %v (%v)", docID, err, project().Attrs)
	}
	if strings.Contains(m.prompts[0], "現在的工作文檔") {
		t.Errorf("the title was given as a document to update:\n%s", m.prompts[0])
	}

	// Written in by you before any questions: that is your first version.
	en2, st2, root2 := setup(t)
	docs.Seed(ctx, en2, root2, "遊戲")
	path2 := filepath.Join(root2, ".tealprint", "tealprint.md")
	os.WriteFile(path2, []byte("# 遊戲\n\n## 目的\n挑戰 BOSS 的單機遊戲。\n"), 0o644)
	if _, err := docs.Sync(ctx, en2, st2, root2); err != nil {
		t.Fatal(err)
	}
	var ok bool
	en2.Projection().Read(func(g *graph.Graph, _ int64) { ok = docs.Written(g) })
	if !ok {
		t.Fatal("what you wrote in the title's document was not taken in")
	}
	// A written main document you removed stays removed.
	os.Remove(path2)
	if wrote, _ := docs.Seed(ctx, en2, root2, "遊戲"); wrote {
		t.Fatal("a removed document was written again")
	}
}

// The second layer: a request that needed clarifying gets its own document.
func TestRequestDocument(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	raw, _ := json.Marshal(map[string]any{"id": "cs", "type": "ChangeSet", "attrs": map[string]any{
		"goal": "支援暴擊", "items": []map[string]any{{"block": "combat", "name": "戰鬥", "summary": "加入暴擊", "degree": "small"}},
		"doneWhen": []string{"暴擊時傷害加倍"},
	}})
	if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{{Type: engine.CreateNode, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	if id, _ := docs.WriteRequestDoc(ctx, en, st, root, "cs", nil); id != "" {
		t.Fatal("a request that needed no clarifying gets no document")
	}
	id, err := docs.WriteRequestDoc(ctx, en, st, root, "cs", []plan.Answer{{Question: "倍率？", Answer: "固定 2 倍"}})
	if err != nil || id == "" {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail(id)
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(d.Node.Attrs["path"].(string))))
	if err != nil || !strings.Contains(string(data), "固定 2 倍") || !strings.Contains(string(data), "暴擊時傷害加倍") {
		t.Fatalf("request document: %s %v", data, err)
	}
	if !strings.HasPrefix(d.Node.Attrs["path"].(string), ".tealprint/work/") {
		t.Errorf("path = %v", d.Node.Attrs["path"])
	}
}

func TestTheProjectDocumentMovesToItsNewName(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755)
	old := filepath.Join(root, ".tealprint", "project.md")
	os.WriteFile(old, []byte("# 舊名字的文檔\n"), 0o644)
	// Taken in under the old name, as an older TealPrint did.
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: []byte(`{"id":"pd","type":"Document","attrs":{"kind":"project","path":".tealprint/project.md"}}`)}}); err != nil {
		t.Fatal(err)
	}
	moved, err := docs.MigrateProjectDoc(ctx, en, root)
	if err != nil || len(moved) != 2 {
		t.Fatalf("moved %v %v", moved, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("the old file should be gone")
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".tealprint", "tealprint.md")); string(data) != "# 舊名字的文檔\n" {
		t.Fatal("content not moved")
	}
	d, _ := en.Projection().Detail("pd")
	if d.Node.Attrs["path"] != docs.ProjectPath || d.Node.Provisional {
		t.Fatalf("document: %+v", d.Node)
	}
	// Once moved, nothing more happens.
	if moved, _ := docs.MigrateProjectDoc(ctx, en, root); len(moved) != 0 {
		t.Fatal("moved twice")
	}
	_ = st
}
