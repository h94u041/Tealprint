package search_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/search/fts"
	"tealprint/capabilities/store/memory"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/projection"
	"tealprint/internal/search"
	"tealprint/internal/types"
)

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func command(typ string, payload any) engine.Command {
	raw, _ := json.Marshal(payload)
	return engine.Command{Type: typ, Payload: raw}
}

func project(t *testing.T) search.Source {
	t.Helper()
	root := t.TempDir()
	write(t, root, "src/combat/damage.go", "package combat\n\n// CritRate 是暴擊機率。\nfunc CritRate() float64 { return 0.1 }\n")
	write(t, root, "docs/notes.md", "# 筆記\n地圖格子大小為 8。\n")
	write(t, root, "assets/icon.png", "\x89PNG\x00\x00binary")
	reg := types.NewRegistry()
	st := memory.New()
	en := engine.New(st, projection.New(reg), reg, capability.NewRegistry())
	if _, err := en.Execute(context.Background(), events.ActorUser, []engine.Command{
		command(engine.CreateNode, map[string]any{"id": "crit", "type": "Definition", "attrs": map[string]any{"name": "暴擊", "meaning": "傷害乘上倍率的一擊", "aliases": []string{"crit", "會心一擊"}}}),
		command(engine.CreateNode, map[string]any{"id": "rule", "type": "Constraint", "attrs": map[string]any{"text": "暴擊倍率不能超過 3"}}),
	}); err != nil {
		t.Fatal(err)
	}
	return search.Source{Key: "p", Dir: t.TempDir(), Root: root,
		Graph: func(fn func(g *graph.Graph)) { en.Projection().Read(func(g *graph.Graph, _ int64) { fn(g) }) },
		Blocks: func(context.Context) []search.Block {
			return []search.Block{{ID: "combat", Name: "戰鬥", Body: "攻擊可以暴擊。\n會心一擊的倍率"}}
		},
		Files: func(ctx context.Context) ([]string, error) { return build.ProjectFiles(ctx, root, nil) },
	}
}

// counting wraps an index and counts what a sync writes.
type counting struct {
	search.Index
	put, deleted []string
}

func (c *counting) Put(ctx context.Context, docs []search.Doc) error {
	for _, d := range docs {
		c.put = append(c.put, d.ID)
	}
	return c.Index.Put(ctx, docs)
}

func (c *counting) Delete(ctx context.Context, ids []string) error {
	c.deleted = append(c.deleted, ids...)
	return c.Index.Delete(ctx, ids)
}

func ids(hits []search.Hit) string {
	var out []string
	for _, h := range hits {
		out = append(out, h.ID)
	}
	return strings.Join(out, ",")
}

func TestSearchFindsChineseEnglishAndAliases(t *testing.T) {
	p := project(t)
	pool := &search.Pool{Open: fts.Open}
	defer pool.Close()
	ctx := context.Background()

	// Asked by an alias: the term, the block and the rule about it, and the code.
	hits, err := pool.Search(ctx, p, "會心一擊的倍率想調高一點", nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := ids(hits)
	for _, want := range []string{"node:crit", "node:rule", "block:combat", "file:src/combat/damage.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, "icon.png") {
		t.Errorf("a binary file was indexed: %s", got)
	}
	// English, any case.
	if hits, _ := pool.Search(ctx, p, "critrate", []string{search.KindCode}, 5); ids(hits) != "file:src/combat/damage.go" {
		t.Errorf("critrate = %s", ids(hits))
	}
	// A two-character Chinese word.
	hits, _ = pool.Search(ctx, p, "地圖", nil, 5)
	if ids(hits) != "file:docs/notes.md" || !strings.Contains(hits[0].Excerpt, "地圖格子") {
		t.Errorf("地圖 = %+v", hits)
	}
}

func TestSyncIsIncremental(t *testing.T) {
	p := project(t)
	ix, err := fts.Open(p.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	c := &counting{Index: ix}
	ctx := context.Background()
	if err := search.Sync(ctx, c, p); err != nil {
		t.Fatal(err)
	}
	if len(c.put) != 5 { // 2 nodes, a block, 2 text files
		t.Fatalf("first sync put %v", c.put)
	}
	c.put = nil
	search.Sync(ctx, c, p)
	if len(c.put) != 0 {
		t.Fatalf("an unchanged project put %v", c.put)
	}
	write(t, p.Root, "docs/notes.md", "# 筆記\n地圖格子大小改為 12，並加上迷霧。\n")
	os.Remove(filepath.Join(p.Root, "src/combat/damage.go"))
	search.Sync(ctx, c, p)
	if strings.Join(c.put, ",") != "file:docs/notes.md" || strings.Join(c.deleted, ",") != "file:src/combat/damage.go" {
		t.Fatalf("put %v, deleted %v", c.put, c.deleted)
	}
	hits, _ := ix.Search(ctx, []string{"迷霧"}, nil, 5)
	if ids(hits) != "file:docs/notes.md" {
		t.Errorf("the change is not searchable: %s", ids(hits))
	}
	if hits, _ := ix.Search(ctx, []string{"CritRate"}, nil, 5); len(hits) != 0 {
		t.Errorf("a removed file is still found: %s", ids(hits))
	}
}

func TestTerms(t *testing.T) {
	vocab := []search.Synonyms{{"暴擊", "crit", "會心一擊"}, {"地圖"}}
	got := search.Terms("請把會心一擊加到 map grid 的戰鬥流程裡", vocab)
	want := []string{"暴擊", "crit", "會心一擊", "請把會", "把會心", "會心一", "心一擊", "一擊加", "擊加到", "map", "grid", "的戰鬥", "戰鬥流", "鬥流程", "流程裡"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("terms = %v", got)
	}
}
