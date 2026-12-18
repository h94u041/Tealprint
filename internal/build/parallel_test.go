package build_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/policy"
)

// parallelBuilder builds two constructions that must be running at the same
// time: each waits until the other has started.
type parallelBuilder struct {
	dir     string
	started sync.WaitGroup
	mu      sync.Mutex
	roots   map[string]string // goal -> the folder it built in
	deps    map[string]bool   // goal -> it saw the project's installed dependencies
	writes  map[string][2]string
}

func (b *parallelBuilder) Name() string { return "fake" }
func (b *parallelBuilder) Build(_ context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	goal := "甲"
	if strings.Contains(job.Prompt, "乙") {
		goal = "乙"
	}
	_, err := os.Stat(filepath.Join(job.Root, "node_modules", "pkg", "index.js"))
	b.mu.Lock()
	b.roots[goal] = job.Root
	b.deps[goal] = err == nil
	b.mu.Unlock()
	b.started.Done()
	done := make(chan struct{})
	go func() { b.started.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		return build.Outcome{Failed: true, Summary: "the other one never started"}, nil
	}
	w := b.writes[goal]
	put(job.Root, w[0], w[1])
	return build.Outcome{Summary: goal}, nil
}

func parallelSetup(t *testing.T, writes map[string][2]string) (string, build.Project, *engine.Engine, *parallelBuilder) {
	t.Helper()
	dir := gitRepo(t)
	write(t, dir, ".gitignore", "node_modules/\n")
	write(t, dir, "node_modules/pkg/index.js", "module.exports = 1;\n")
	p, en := setup(t, dir)
	p.Cache = t.TempDir()
	p.Parallel = func() int { return 2 }
	ctx := context.Background()
	for _, c := range []struct{ id, goal, block string }{{"a", "甲功能", "combat"}, {"b", "乙功能", "map"}} {
		if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": c.id, "type": "ChangeSet", "attrs": map[string]any{
			"goal": c.goal, "status": policy.StatusProposed, "items": []map[string]any{{"block": c.block, "degree": "minor", "summary": c.goal}}, "doneWhen": []string{"ok"},
		}})}); err != nil {
			t.Fatal(err)
		}
		if _, err := build.Approve(ctx, p, c.id); err != nil {
			t.Fatal(err)
		}
	}
	b := &parallelBuilder{dir: dir, roots: map[string]string{}, deps: map[string]bool{}, writes: writes}
	b.started.Add(2)
	return dir, p, en, b
}

func buildBoth(t *testing.T, p build.Project, b build.Builder) {
	t.Helper()
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func() { defer wg.Done(); r.Build(context.Background(), p, id) }()
	}
	wg.Wait()
}

func result(t *testing.T, en *engine.Engine, id string) (string, map[string]any) {
	t.Helper()
	d, _ := en.Projection().Detail(id)
	res, _ := d.Node.Attrs["result"].(map[string]any)
	return d.Node.Attrs["status"].(string), res
}

// 並行施工: two constructions of different blocks build at once, each in its
// own workspace; the project has neither until each is accepted.
func TestParallelConstruction(t *testing.T) {
	dir, p, en, b := parallelSetup(t, map[string][2]string{
		"甲": {"src/combat/a.ts", "export const a = 1;\n"},
		"乙": {"src/map/b.ts", "export const b = 2;\n"},
	})
	buildBoth(t, p, b)

	for id, file := range map[string]string{"a": "src/combat/a.ts", "b": "src/map/b.ts"} {
		status, res := result(t, en, id)
		if status != policy.StatusBuilt {
			t.Fatalf("%s: %s %v", id, status, res["error"])
		}
		if changed, _ := res["changedFiles"].([]any); len(changed) != 1 || changed[0] != file {
			t.Fatalf("%s changed %v, want only %s", id, changed, file)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); !os.IsNotExist(err) {
			t.Fatalf("%s in the project before it was accepted: %v", file, err)
		}
		if err := build.Confirm(context.Background(), p, id); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file))); err != nil {
			t.Fatalf("%s not merged into the project: %v", file, err)
		}
	}
	for goal, root := range b.roots {
		if root == dir {
			t.Fatalf("%s built in the project folder itself", goal)
		}
		if !b.deps[goal] {
			t.Fatalf("%s did not see the installed dependencies", goal)
		}
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatalf("workspace %s left behind", root)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "pkg", "index.js")); err != nil {
		t.Fatalf("closing a workspace touched the project's dependencies: %v", err)
	}
}

// Two constructions that change the same file: the first accepted goes in, the
// other says which files are in the way and waits; overwriting is someone's decision.
func TestParallelMergeConflict(t *testing.T) {
	dir, p, en, b := parallelSetup(t, map[string][2]string{
		"甲": {"notes.txt", "甲\n"},
		"乙": {"notes.txt", "乙\n"},
	})
	buildBoth(t, p, b)

	ctx := context.Background()
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "draft\n" {
		t.Fatalf("the project changed: %q", data)
	}
	for _, id := range []string{"a", "b"} {
		if status, res := result(t, en, id); status != policy.StatusBuilt {
			t.Fatalf("%s: %s %v", id, status, res["error"])
		}
	}
	if err := build.Confirm(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	err := build.Confirm(ctx, p, "b")
	if !errors.Is(err, build.ErrMergeConflict) || !slices.Equal(build.MergeConflictFiles(err), []string{"notes.txt"}) {
		t.Fatalf("the second one: %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "甲\n" {
		t.Fatalf("a conflict overwrote it: %q", data)
	}
	if status, _ := result(t, en, "b"); status != policy.StatusBuilt {
		t.Fatalf("it is still a candidate: %s", status)
	}
	if err := build.Merge(ctx, p, "b", true); err != nil {
		t.Fatal(err)
	}
	if err := build.Confirm(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "notes.txt")); string(data) != "乙\n" {
		t.Fatalf("overwriting: %q", data)
	}
}

// One at a time (the default): the second waits for a free place and says so.
func TestOneAtATimeWaitsForPlace(t *testing.T) {
	_, p, en, _ := parallelSetup(t, nil)
	p.Parallel = nil
	block := make(chan struct{})
	r := &build.Runner{Builder: blockingBuilder{block}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	done := make(chan struct{}, 2)
	for _, id := range []string{"a", "b"} {
		go func() { r.Build(context.Background(), p, id); done <- struct{}{} }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		da, _ := en.Projection().Detail("a")
		db, _ := en.Projection().Detail("b")
		if da.Node.Attrs["waitingSlot"] != nil || db.Node.Attrs["waitingSlot"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("neither waits for a place")
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(block)
	<-done
	<-done
	for _, id := range []string{"a", "b"} {
		if status, res := result(t, en, id); status != policy.StatusBuilt {
			t.Fatalf("%s: %s %v", id, status, res["error"])
		}
	}
}

type blockingBuilder struct{ block chan struct{} }

func (blockingBuilder) Name() string { return "fake" }
func (b blockingBuilder) Build(context.Context, build.Job, func(build.Action)) (build.Outcome, error) {
	<-b.block
	return build.Outcome{Summary: "ok"}, nil
}
