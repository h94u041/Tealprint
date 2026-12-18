package build_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/policy"
)

// markingBuilder reports some of its changes and leaves one out.
type markingBuilder struct {
	dir  string
	jobs []build.Job
}

func (m *markingBuilder) Name() string  { return "marking" }
func (m *markingBuilder) Actor() string { return events.ActorAgent }
func (m *markingBuilder) Build(_ context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	m.jobs = append(m.jobs, job)
	put(job.Root, "src/combat/damage.ts", "export const crit = 2;\n")
	on(build.Action{Kind: "mark", Mark: &build.Mark{Op: build.OpModify, Path: "src/combat/damage.ts", Detail: "-export const crit = 1;\n+export const crit = 2;"}})
	put(job.Root, "src/ui/menu.ts", "export const menu = [];\n")
	on(build.Action{Kind: "mark", Mark: &build.Mark{Op: build.OpAdd, Path: "src/ui/menu.ts", Detail: "export const menu = [];"}})
	on(build.Action{Kind: "mark", Mark: &build.Mark{Op: build.OpInstall, Command: "npm install left-pad", Detail: "added 1 package"}})
	put(job.Root, "src/map/grid.ts", "export const size = 10;\n") // not marked
	return build.Outcome{Summary: "ok"}, nil
}

func TestMarksRecordChanges(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	b := &markingBuilder{dir: dir}
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}

	d, _ := en.Projection().Detail("cs")
	if d.Node.Attrs["status"] != policy.StatusBuilt {
		t.Fatalf("status = %v (%v)", d.Node.Attrs["status"], d.Node.Attrs["result"])
	}
	res := d.Node.Attrs["result"].(map[string]any)
	if res["marks"] != float64(3) {
		t.Errorf("marks %v", res["marks"])
	}

	// Each mark is an event, and the detail is kept as an object.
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
	if len(marks) != 3 || marks[2]["op"] != "install" || marks[2]["command"] != "npm install left-pad" {
		t.Fatalf("marks = %v", marks)
	}
	data, err := p.Objects.GetObject(ctx, marks[0]["detail"].(string))
	if err != nil || !strings.Contains(string(data), "+export const crit = 2;") {
		t.Errorf("detail object = %q %v", data, err)
	}
}
