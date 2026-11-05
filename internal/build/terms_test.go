package build_test

import (
	"context"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/llm"
)

// termModel answers the term check and keeps what it was asked.
type termModel struct{ asked []llm.Request }

func (m *termModel) Complete(ctx context.Context, req llm.Request) (llm.Response, error) {
	m.asked = append(m.asked, req)
	return llm.Response{Text: `{"findings":[
		{"term":"暴擊","path":"src/combat/crit.ts","excerpt":"crit","problem":"用成了機率","suggestion":"改叫 critChance"},
		{"term":"不存在的詞","path":"src/combat/crit.ts","excerpt":"x","problem":"x","suggestion":"x"},
		{"term":"暴擊","path":"notes.txt","excerpt":"x","problem":"這個檔案沒改","suggestion":"x"}
	]}`}, nil
}

func TestTermsLookOnlyAtTheChanges(t *testing.T) {
	dir := plainFolder(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": "d1", "type": "Definition", "attrs": map[string]any{
		"name": "暴擊", "meaning": "傷害乘上倍率的一擊", "aliases": []string{"crit"},
	}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	model := &termModel{}
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }, Terms: model}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if len(model.asked) != 1 {
		t.Fatalf("asked %d times", len(model.asked))
	}
	req := model.asked[0]
	text := req.Messages[0].Text
	if req.Task != llm.TaskTerms || !strings.Contains(text, "暴擊：傷害乘上倍率的一擊（別名：crit）") || !strings.Contains(text, "+++ src/combat/crit.ts") {
		t.Fatalf("request:\n%s", text)
	}
	if strings.Contains(text, "notes.txt") || strings.Contains(text, "node_modules") {
		t.Fatalf("files the construction did not change were sent:\n%s", text)
	}
	d, _ := en.Projection().Detail("cs")
	res := d.Node.Attrs["result"].(map[string]any)
	terms, _ := res["terms"].([]any)
	if len(terms) != 1 {
		t.Fatalf("terms = %v", res["terms"])
	}
	f := terms[0].(map[string]any)
	if f["definition"] != "d1" || f["block"] == "" || f["path"] != "src/combat/crit.ts" {
		t.Fatalf("finding = %v", f)
	}
}
