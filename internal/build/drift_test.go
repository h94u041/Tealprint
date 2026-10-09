package build_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/graph"
)

func byName(en *engine.Engine, name string) *graph.Node {
	var out *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Attrs["name"] == name {
				c := *n
				out = &c
			}
		}
	})
	return out
}

func check(t *testing.T, p build.Project) drift.Report {
	t.Helper()
	code, err := p.Scan()
	if err != nil {
		t.Fatal(err)
	}
	var r drift.Report
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) { r = drift.Check(g, code) })
	return r
}

func TestUnownedCodeBecomesProvisionalBlocks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, "src/combat/damage.ts", "x")
	write(t, dir, "src/map/grid.ts", "x")
	write(t, dir, "src/audio/play.ts", "x")
	write(t, dir, "src/audio/mix/eq.ts", "x")
	write(t, dir, "main.ts", "x")
	p, en := setup(t, dir)

	n, err := build.Adopt(ctx, p)
	if err != nil || n != 2 {
		t.Fatalf("adopt = (%d, %v), want a block for src/audio and one for the root", n, err)
	}
	for _, f := range check(t, p).Findings {
		if f.Kind == "unowned_file" || f.Kind == "multiple_owners" {
			t.Errorf("after adopting: %s", f.Message)
		}
	}
	audio := byName(en, "未歸屬：src/audio")
	if audio == nil || !audio.Provisional {
		t.Fatalf("audio block = %+v", audio)
	}
	if n, _ := build.Adopt(ctx, p); n != 0 {
		t.Fatalf("second adopt made %d more blocks", n)
	}

	// Keep one as a feature of its own, merge the other into an existing block.
	if err := build.Resolve(ctx, p, audio.ID, build.Resolution{Action: "keep", Name: "音效"}); err != nil {
		t.Fatal(err)
	}
	if kept := byName(en, "音效"); kept == nil || kept.Provisional || kept.Attrs["origin"] != nil {
		t.Fatalf("kept = %+v", kept)
	}
	root := byName(en, "未歸屬：根目錄")
	if err := build.Resolve(ctx, p, root.ID, build.Resolution{Action: "merge", Into: "combat"}); err != nil {
		t.Fatal(err)
	}
	if byName(en, "未歸屬：根目錄") != nil || byName(en, "圖紙上沒有的程式碼") != nil {
		t.Fatal("the merged block or the empty area is still there")
	}
	for _, f := range check(t, p).Findings {
		if f.Kind == "unowned_file" {
			t.Errorf("after resolving: %s", f.Message)
		}
	}

	// Unhandled code becomes definite when the user goes on building.
	write(t, dir, "src/ui/menu.ts", "x")
	if n, _ := build.Adopt(ctx, p); n != 1 {
		t.Fatalf("new unowned code: %d blocks", n)
	}
	if _, err := build.Approve(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	if ui := byName(en, "未歸屬：src/ui"); ui == nil || ui.Provisional {
		t.Fatalf("after approving the next proposal: %+v", ui)
	}

	// Missing code: say it is only planned, or point at where it is.
	if err := build.Resolve(ctx, p, "map", build.Resolution{Action: "planned"}); err != nil {
		t.Fatal(err)
	}
	if m := byName(en, "地圖"); m.Attrs["status"] != "planned" {
		t.Fatalf("map status = %v", m.Attrs["status"])
	}
	for _, bad := range []string{"../outside", "src/nope"} {
		if err := build.Resolve(ctx, p, "map", build.Resolution{Action: "bind", Path: bad}); !errors.Is(err, build.ErrResolution) {
			t.Errorf("bind %s: %v", bad, err)
		}
	}
	if err := build.Resolve(ctx, p, "combat", build.Resolution{Action: "merge", Into: "map"}); !errors.Is(err, build.ErrResolution) {
		t.Errorf("merged a block that is on the blueprint: %v", err)
	}
}

func TestEmptyBlueprintAdoptsNothing(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "main.ts", "x")
	p, en := setup(t, dir)
	for _, id := range []string{"combat", "map"} {
		// A raw removal is refused; blocks go through the removal check.
		d, _ := en.Projection().Detail(id)
		if _, err := en.Execute(context.Background(), "user", []engine.Command{cmd(engine.RemoveNode, d.Node.Revision, map[string]any{"id": id})}); err == nil {
			t.Fatal("a block was removed without the removal check")
		}
		if q, _, err := build.RequestRemoval(context.Background(), p, id); err != nil || q != "" {
			t.Fatalf("remove %s = (%q, %v)", id, q, err)
		}
	}
	if n, _ := build.Adopt(context.Background(), p); n != 0 {
		t.Fatalf("adopted %d blocks into an empty blueprint", n)
	}
}

// Everything belongs to a block (spec 9): files that are not code go into the
// default blocks by kind, file by file, so a folder of code next to them still
// gets its own block and nothing has two owners.
func TestFilesThatAreNotCodeGoIntoDefaultBlocks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, dir, "src/combat/damage.ts", "x")
	write(t, dir, "src/map/grid.ts", "x")
	write(t, dir, "README.md", "# game")
	write(t, dir, "package.json", "{}")
	write(t, dir, ".gitignore", "dist/")
	write(t, dir, "vite.config.ts", "export default {}")
	write(t, dir, "assets/logo.png", "png")
	write(t, dir, "src/audio/play.ts", "x")
	write(t, dir, "src/audio/notes.txt", "todo")
	p, en := setup(t, dir)

	if _, err := build.Adopt(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, f := range check(t, p).Findings {
		if f.Kind == "unowned_file" || f.Kind == "multiple_owners" {
			t.Errorf("after adopting: %s", f.Message)
		}
	}
	owns := func(name string) []string {
		var out []string
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			for _, n := range g.Nodes() {
				if n.Attrs["name"] != name {
					continue
				}
				for _, e := range g.Edges() {
					if e.Type == "binds" && e.From == n.ID {
						a, _ := g.Node(e.To)
						out = append(out, a.Attrs["path"].(string))
					}
				}
			}
		})
		sort.Strings(out)
		return out
	}
	if got := owns("設定積木"); strings.Join(got, ",") != ".gitignore,package.json,vite.config.ts" {
		t.Errorf("settings = %v", got)
	}
	if got := owns("文件積木"); strings.Join(got, ",") != "README.md,src/audio/notes.txt" {
		t.Errorf("docs = %v", got)
	}
	if got := owns("其他檔案"); strings.Join(got, ",") != "assets/logo.png" {
		t.Errorf("other = %v", got)
	}
	// The code next to notes.txt is bound file by file, not as the whole folder.
	if got := owns("未歸屬：src/audio"); strings.Join(got, ",") != "src/audio/play.ts" {
		t.Errorf("audio code = %v", got)
	}
	area := byName(en, "專案檔案")
	if area == nil || area.Attrs["origin"] != build.OriginDefaultArea || !byName(en, "設定積木").Provisional {
		t.Fatalf("default area = %+v", area)
	}

	// A new file joins its default block; no new block.
	write(t, dir, "CHANGELOG.md", "v1")
	if n, _ := build.Adopt(ctx, p); n != 0 {
		t.Fatalf("a new document made %d blocks", n)
	}
	if got := owns("文件積木"); len(got) != 3 {
		t.Errorf("docs after a new file = %v", got)
	}
}
