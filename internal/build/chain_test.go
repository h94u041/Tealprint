package build_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// 施工鍊 (item 4): a construction waits for an earlier one whose set shares
// files with it; one that shares nothing does not wait, and a failed one holds
// what needs it.
func TestConstructionChain(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	must := func(cmds ...engine.Command) {
		t.Helper()
		if _, err := en.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
			t.Fatal(err)
		}
	}
	proposal := func(id, goal string, files ...string) engine.Command {
		return cmd(engine.CreateNode, 0, map[string]any{"id": id, "type": "ChangeSet", "attrs": map[string]any{
			"goal": goal, "status": policy.StatusProposed, "set": map[string]any{"files": files}, "doneWhen": []string{"好了"},
		}})
	}
	must(
		proposal("same", "戰鬥音效", "src/combat/damage.ts"),    // shares a file with cs
		proposal("needs", "地圖顯示傷害", "src/combat/damage.ts"), // and with both
		proposal("free", "介面字型", "src/ui/font.ts"),          // nothing in common
	)
	for _, id := range []string{"cs", "same", "needs", "free"} {
		if _, err := build.Approve(ctx, p, id); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond) // approval order
	}
	pre := func(id string) []build.Prereq {
		var out []build.Prereq
		en.Projection().Read(func(g *graph.Graph, _ int64) { out = build.Prerequisites(g, id) })
		return out
	}
	if got := pre("same"); len(got) != 1 || got[0].ID != "cs" || !strings.Contains(got[0].Why, "damage.ts") {
		t.Fatalf("same file: %+v", got)
	}
	if got := pre("needs"); len(got) != 2 || got[0].ID == got[1].ID {
		t.Fatalf("two earlier ones: %+v", got)
	}
	if got := pre("free"); len(got) != 0 {
		t.Fatalf("independent: %+v", got)
	}
	if got := pre("cs"); len(got) != 0 {
		t.Fatalf("the first waits for nothing: %+v", got)
	}

	// The one that needs nothing builds; the one that needs cs waits, saying for what.
	r := &build.Runner{Builder: &fakeBuilder{dir: dir}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "free"); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- r.Build(waitCtx, p, "same") }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		d, _ := en.Projection().Detail("same")
		if w, _ := d.Node.Attrs["waitingFor"].([]any); len(w) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not waiting: %+v", d.Node.Attrs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if d, _ := en.Projection().Detail("same"); d.Node.Attrs["status"] != policy.StatusApproved {
		t.Fatalf("it started before cs finished: %v", d.Node.Attrs["status"])
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("stopping the wait is not an error")
	}

	// cs failed: what needs it still waits, and says so.
	if d, _ := en.Projection().Detail("cs"); true {
		must(cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "cs", "attrs": map[string]any{"status": policy.StatusFailed}}))
	}
	if got := pre("needs"); len(got) != 2 || !slices.ContainsFunc(got, func(x build.Prereq) bool { return x.ID == "cs" && x.Failed }) {
		t.Fatalf("after cs failed: %+v", got)
	}
	// Undone, it is out of the way.
	if d, _ := en.Projection().Detail("cs"); true {
		if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "cs", "attrs": map[string]any{"status": policy.StatusUndone}})}); err != nil {
			t.Fatal(err)
		}
	}
	if got := pre("needs"); len(got) != 1 || got[0].ID != "same" {
		t.Fatalf("after cs was undone: %+v", got)
	}
}
