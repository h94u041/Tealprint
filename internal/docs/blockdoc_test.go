package docs_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tealprint/internal/docs"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
)

// comparer answers 比對文檔 calls in order.
type comparer struct {
	mu      sync.Mutex
	answers []string
	prompts []string
}

func (c *comparer) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.prompts = append(c.prompts, req.Messages[0].Text)
	a := c.answers[0]
	c.answers = c.answers[1:]
	return llm.Response{Text: a}, nil
}

// 比對文檔 (E4/E8): the block's own document, the parts of other documents
// about it and its code are put next to the project document; a block with no
// document gets one; the 不符文檔 mark is TealPrint's, so provisional.
func TestCompareABlockWithTheDocuments(t *testing.T) {
	ctx := context.Background()
	en, st, root := setup(t)
	os.MkdirAll(filepath.Join(root, ".tealprint"), 0o755)
	os.MkdirAll(filepath.Join(root, "src", "combat"), 0o755)
	os.WriteFile(filepath.Join(root, "src", "combat", "turn.go"), []byte("package combat\n\nfunc Turn() int { return 1 }\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".tealprint", "project.md"), []byte("# 戰鬥遊戲\n\n## 目的\n給朋友玩。\n\n## 戰鬥\n每回合雙方各行動一次，先手由速度決定。\n\n## 商店\n買裝備。\n"), 0o644)
	if _, err := docs.Sync(ctx, en, st, root); err != nil {
		t.Fatal(err)
	}
	art, _ := json.Marshal(map[string]any{"id": "art", "type": "Artifact", "attrs": map[string]any{"path": "src/combat"}})
	edge, _ := json.Marshal(map[string]any{"type": "binds", "from": "combat", "to": "art"})
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.CreateNode, Payload: art}, {Type: engine.CreateEdge, Payload: edge}}); err != nil {
		t.Fatal(err)
	}
	m := &comparer{answers: []string{
		`{"summary": "先手規則沒有做", "conforms": false, "mismatches": [{"text": "專案文檔說先手由速度決定，程式碼沒有速度", "source": "專案工作文檔「戰鬥」"}], "blockDoc": "# 戰鬥\n\n每回合呼叫 Turn。\n"}`,
		`{"summary": "一致", "conforms": true, "mismatches": [], "blockDoc": ""}`,
	}}
	env := docs.Env{Engine: en, Objects: st, Root: root, LLM: m}

	check, err := docs.Compare(ctx, env, "combat")
	if err != nil {
		t.Fatal(err)
	}
	// What was read: only the project document's section about it, plus its code.
	p := m.prompts[0]
	if !strings.Contains(p, "先手由速度決定") || strings.Contains(p, "## 其他文檔裡關於它的部分：商店") || !strings.Contains(p, "func Turn()") || !strings.Contains(p, "還沒有") {
		t.Fatalf("prompt:\n%s", p)
	}
	if !check.Wrote || check.Conforms || len(check.Mismatches) != 1 {
		t.Fatalf("check = %+v", check)
	}
	data, err := os.ReadFile(filepath.Join(root, ".tealprint", "blocks", "戰鬥.md"))
	if err != nil || !strings.Contains(string(data), "每回合呼叫 Turn") {
		t.Fatalf("the block document: %q %v", data, err)
	}
	d, _ := en.Projection().Detail("combat")
	if !strings.Contains(str(d.Node.Attrs["docMismatch"]), "速度") || !d.Node.Provisional || d.Node.Attrs["docCheck"] == nil {
		t.Fatalf("block after compare: %+v provisional=%v", d.Node.Attrs, d.Node.Provisional)
	}

	// You edit the block document outside TealPrint; the next comparison reads your version, and conforming takes the mark away.
	os.WriteFile(filepath.Join(root, ".tealprint", "blocks", "戰鬥.md"), []byte("# 戰鬥\n\n先手由速度決定（還沒做）。\n"), 0o644)
	if _, err := docs.Sync(ctx, en, st, root); err != nil {
		t.Fatal(err)
	}
	check, err = docs.Compare(ctx, env, "combat")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[1], "先手由速度決定（還沒做）") || check.Wrote || !check.Conforms {
		t.Fatalf("second compare: %+v\n%s", check, m.prompts[1])
	}
	d, _ = en.Projection().Detail("combat")
	if d.Node.Attrs["docMismatch"] != nil {
		t.Fatalf("the mark stayed: %v", d.Node.Attrs["docMismatch"])
	}
	var own *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) { own = docs.BlockDoc(g, "combat") })
	if own == nil || own.Attrs["path"] != ".tealprint/blocks/戰鬥.md" {
		t.Fatalf("block document node: %+v", own)
	}
}

func str(v any) string { s, _ := v.(string); return s }
