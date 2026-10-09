package build_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// markingBuilder marks some of its changes and leaves one unmarked.
type markingBuilder struct {
	dir  string
	jobs []build.Job
}

func (m *markingBuilder) Name() string  { return "marking" }
func (m *markingBuilder) Actor() string { return events.ActorAgent }
func (m *markingBuilder) Build(_ context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	m.jobs = append(m.jobs, job)
	put(m.dir, "src/combat/damage.ts", "export const crit = 2;\n")
	on(build.Action{Kind: "mark", Blocks: []string{"combat"}, Mark: &build.Mark{Op: build.OpModify, Path: "src/combat/damage.ts", Detail: "-export const crit = 1;\n+export const crit = 2;"}})
	put(m.dir, "src/ui/menu.ts", "export const menu = [];\n")
	on(build.Action{Kind: "mark", Blocks: []string{"map", "combat"}, Mark: &build.Mark{Op: build.OpAdd, Path: "src/ui/menu.ts", Detail: "export const menu = [];"}})
	on(build.Action{Kind: "mark", Blocks: []string{"combat"}, Mark: &build.Mark{Op: build.OpInstall, Command: "npm install left-pad", Detail: "added 1 package"}})
	put(m.dir, "src/map/grid.ts", "export const size = 10;\n") // not marked
	return build.Outcome{Summary: "ok"}, nil
}

func TestMarksTieChangesToBlocks(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	b := &markingBuilder{dir: dir}
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}

	// The builder was told which blocks it can mark, the ones in scope first.
	if bl := b.jobs[0].Blocks; len(bl) < 3 || bl[0].ID != "combat" || !bl[0].InScope {
		t.Fatalf("blocks given to the builder = %+v", bl)
	}

	d, _ := en.Projection().Detail("cs")
	if d.Node.Attrs["status"] != policy.StatusBuilt {
		t.Fatalf("status = %v (%v)", d.Node.Attrs["status"], d.Node.Attrs["result"])
	}
	res := d.Node.Attrs["result"].(map[string]any)
	if res["marks"] != float64(3) || strings.Join(toStrings(res["unmarked"]), ",") != "src/map/grid.ts" {
		t.Errorf("marks %v, unmarked %v", res["marks"], res["unmarked"])
	}

	// The new file now belongs to the block it was marked with.
	// The first block owns it, the other marked block shares it.
	owned, shared := false, false
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, e := range g.Edges() {
			if a, ok := g.Node(e.To); ok && a.Attrs["path"] == "src/ui/menu.ts" {
				owned = owned || (e.Type == "binds" && e.From == "map")
				shared = shared || (e.Type == "shares" && e.From == "combat")
			}
		}
	})
	if !owned || !shared {
		t.Errorf("src/ui/menu.ts owned by map %v, shared by combat %v", owned, shared)
	}

	// Each mark is an event with its block, and the detail is kept as an object.
	var marks []map[string]any
	en.Log().Read(ctx, 0, func(e events.Event) error {
		if e.Type == "ChangeMarked" {
			var m map[string]any
			json.Unmarshal(e.Payload, &m)
			if e.Actor != events.ActorAgent {
				t.Errorf("mark recorded as %s", e.Actor)
			}
			marks = append(marks, m)
		}
		return nil
	})
	if len(marks) != 3 || marks[2]["op"] != "install" || marks[2]["command"] != "npm install left-pad" || fmt.Sprint(marks[1]["blocks"]) != "[map combat]" {
		t.Fatalf("marks = %v", marks)
	}
	data, err := p.Objects.GetObject(ctx, marks[0]["detail"].(string))
	if err != nil || !strings.Contains(string(data), "+export const crit = 2;") {
		t.Errorf("detail object = %q %v", data, err)
	}
}
