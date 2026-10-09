package docs_test

import (
	"context"
	"encoding/json"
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
			{"text": "這個遊戲給誰玩？", "options": ["自己", "朋友", "公開發行"]},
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
				raw, _ := json.Marshal(map[string]any{"id": q.ID, "attrs": map[string]any{"answer": "朋友", "status": "answered"}})
				answer = append(answer, engine.Command{Type: engine.UpdateNode, ExpectedRevision: q.Revision, Payload: raw})
			}
		}
	})
	if _, err := en.Execute(ctx, events.ActorUser, answer); err != nil {
		t.Fatal(err)
	}
	answers, open := docs.Questions(en, docID)
	if open != 0 || len(answers) != 2 {
		t.Fatalf("answers = %v, open = %d", answers, open)
	}
	if err := docs.Write(ctx, env, docID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[1], "答：朋友") {
		t.Errorf("the writer did not see the answers")
	}
	data, err := os.ReadFile(filepath.Join(root, ".tealprint", "project.md"))
	if err != nil || !strings.Contains(string(data), "給朋友玩") {
		t.Fatalf("the file: %q %v", data, err)
	}
	if !written() {
		t.Fatal("the project has its working document now")
	}
	var blocks []string
	en.Projection().Read(func(g *graph.Graph, _ int64) { blocks = docs.Blocks(g, docID) })
	if len(blocks) != 1 || blocks[0] != "combat" {
		t.Errorf("linked blocks = %v", blocks)
	}

	// The user edits the file outside TealPrint: recorded as their version.
	os.WriteFile(filepath.Join(root, ".tealprint", "project.md"), []byte("# 戰鬥遊戲\n\n## 目的\n公開發行的回合制戰鬥。\n"), 0o644)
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

// A document written by someone else (or cloned) is taken in.
func TestAnExistingProjectDocumentIsTakenIn(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755)
	os.WriteFile(filepath.Join(root, ".tealprint", "project.md"), []byte("# 已經寫好的文檔\n"), 0o644)
	if _, err := docs.Sync(ctx, en, st, root); err != nil {
		t.Fatal(err)
	}
	var ok bool
	en.Projection().Read(func(g *graph.Graph, _ int64) { ok = docs.Written(g) })
	if !ok {
		t.Fatal("the existing document was not taken in")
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
