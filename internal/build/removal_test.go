package build_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

func recordMark(t *testing.T, en *engine.Engine, blocks []string, fields map[string]any) {
	t.Helper()
	fields["blocks"] = blocks
	raw, _ := json.Marshal(fields)
	if _, err := en.Record(context.Background(), []events.Draft{{ID: ids.New(), Type: "ChangeMarked", Stream: events.StreamAction, Actor: events.ActorAgent, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
}

func owner(en *engine.Engine, path string) (binds, shares []string) {
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if a, ok := g.Node(e.To); ok && a.Attrs["path"] == path {
				switch e.Type {
				case "binds":
					binds = append(binds, e.From)
				case "shares":
					shares = append(shares, e.From)
				}
			}
		}
	})
	return
}

func TestRemovingABlockAsksAboutSharedChanges(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, "src/combat/damage.ts", "x")
	write(t, dir, "src/combat/crit.ts", "x")
	write(t, dir, "src/map/grid.ts", "x")
	p, en := setup(t, dir)
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		cmd(engine.CreateNode, 0, map[string]any{"id": "save", "type": "Block", "attrs": map[string]any{"name": "存檔", "status": "constructed"}}),
	}); err != nil {
		t.Fatal(err)
	}
	recordMark(t, en, []string{"combat", "save"}, map[string]any{"op": "add", "path": "src/combat/crit.ts"})
	recordMark(t, en, []string{"map"}, map[string]any{"op": "modify", "path": "src/map/grid.ts"})
	recordMark(t, en, []string{"combat", "map"}, map[string]any{"op": "install", "command": "npm install left-pad"})

	shared, err := build.RemovalCheck(ctx, p, "combat")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range shared {
		got = append(got, s.Path+s.Command+"→"+strings.Join(s.Names, "+"))
	}
	if strings.Join(got, ",") != "npm install left-pad→地圖,src/combat/crit.ts→存檔" {
		t.Fatalf("shared = %v", got)
	}

	// Nobody can remove the block without the check; the AI cannot even mark it checked.
	d, _ := en.Projection().Detail("combat")
	if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "combat", "attrs": map[string]any{"removal": "checked"}})}); err == nil {
		t.Fatal("the AI marked a block as checked for removal")
	}

	// Removing asks first (a question), and keeping changes nothing.
	q, _, err := build.RequestRemoval(ctx, p, "combat")
	if err != nil || q == "" {
		t.Fatalf("request removal = (%q, %v)", q, err)
	}
	qd, _ := en.Projection().Detail(q)
	if qd.Node.Attrs["kind"] != "removal" || !strings.Contains(qd.Node.Attrs["text"].(string), "也屬於「存檔」") {
		t.Fatalf("question = %v", qd.Node.Attrs)
	}
	if text, err := build.AnswerRemoval(ctx, p, q, build.RemovalKeep); err != nil || text != "" {
		t.Fatalf("keep = (%q, %v)", text, err)
	}
	if _, ok := en.Projection().Detail("combat"); !ok {
		t.Fatal("the block was removed although the user kept it")
	}
	if _, err := build.AnswerRemoval(ctx, p, q, build.RemovalMove); err == nil {
		t.Fatal("an answered question was answered again")
	}

	// Asking the AI returns a request to plan.
	q2, _, _ := build.RequestRemoval(ctx, p, "combat")
	if text, err := build.AnswerRemoval(ctx, p, q2, build.RemovalAI); err != nil || !strings.Contains(text, "「戰鬥」") {
		t.Fatalf("ask the AI = (%q, %v)", text, err)
	}

	// Moving: the block goes, the shared file stays with the other block.
	q3, _, _ := build.RequestRemoval(ctx, p, "combat")
	if _, err := build.AnswerRemoval(ctx, p, q3, build.RemovalMove); err != nil {
		t.Fatal(err)
	}
	if _, ok := en.Projection().Detail("combat"); ok {
		t.Fatal("the block is still there")
	}
	if binds, _ := owner(en, "src/combat/crit.ts"); strings.Join(binds, ",") != "save" {
		t.Errorf("crit.ts is owned by %v, want save", binds)
	}

	// A block nothing else contains goes right away.
	if q, _, err := build.RequestRemoval(ctx, p, "map"); err != nil || q != "" {
		t.Fatalf("remove map = (%q, %v)", q, err)
	}
}

func TestUserMarksAgain(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, "src/map/grid.ts", "x")
	p, en := setup(t, dir)
	recordMark(t, en, []string{"map"}, map[string]any{"op": "modify", "path": "src/map/grid.ts", "detail": "h"})
	marks, _ := build.ReadMarks(ctx, en.Log())
	if err := build.AddMarkBlocks(ctx, p, marks[0].Seq, []string{"combat"}); err != nil {
		t.Fatal(err)
	}
	marks, _ = build.ReadMarks(ctx, en.Log())
	if len(marks) != 2 || marks[1].Actor != events.ActorUser || strings.Join(marks[1].Blocks, ",") != "combat" || marks[1].Path() != "src/map/grid.ts" {
		t.Fatalf("marks = %+v", marks)
	}
	if _, shares := owner(en, "src/map/grid.ts"); strings.Join(shares, ",") != "combat" {
		t.Errorf("grid.ts shared by %v, want combat", shares)
	}
	// Now removing the map asks: the change is contained by combat too.
	if q, _, _ := build.RequestRemoval(ctx, p, "map"); q == "" {
		t.Fatal("a block whose change is marked to another block was removed without asking")
	}
}
