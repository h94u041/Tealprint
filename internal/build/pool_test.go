package build_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/h94u041/tig"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// fileBuilder writes one file named by the goal, and remembers what it saw.
type fileBuilder struct {
	files map[string]string   // goal -> file
	saw   map[string][]string // goal -> the other files it found there
	look  []string
	fail  bool
}

func (*fileBuilder) Name() string { return "fake" }
func (b *fileBuilder) Build(_ context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	for goal, file := range b.files {
		if !strings.Contains(job.Prompt, "目標："+goal) {
			continue
		}
		for _, f := range b.look {
			if _, err := os.Stat(filepath.Join(job.Root, filepath.FromSlash(f))); err == nil {
				b.saw[goal] = append(b.saw[goal], f)
			}
		}
		put(job.Root, file, goal+"\n")
	}
	return build.Outcome{Summary: "完成", Failed: b.fail}, nil
}

// propose adds an approved construction on a base.
func propose(t *testing.T, p build.Project, id, goal string, base plan.Base) {
	t.Helper()
	ctx := context.Background()
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": id, "type": "ChangeSet", "attrs": map[string]any{
		"goal": goal, "status": policy.StatusProposed, "base": base,
		"items": []map[string]any{{"block": id, "degree": "small", "summary": goal}},
	}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, p, id); err != nil {
		t.Fatal(err)
	}
}

func poolProject(t *testing.T) (build.Project, *build.Runner, *fileBuilder) {
	t.Helper()
	p, _ := setup(t, gitRepo(t))
	b := &fileBuilder{
		files: map[string]string{"甲": "src/a.ts", "乙": "src/b.ts", "丙": "src/c.ts"},
		saw:   map[string][]string{},
		look:  []string{"src/a.ts", "src/b.ts", "src/c.ts"},
	}
	return p, &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}, b
}

func statusOf(t *testing.T, p build.Project, id string) any {
	t.Helper()
	d, ok := p.Engine.Projection().Detail(id)
	if !ok {
		t.Fatalf("no %s", id)
	}
	return d.Node.Attrs["status"]
}

func in(t *testing.T, p build.Project, rel string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(rel)))
	return err == nil
}

// A candidate leaves no trace until it is accepted: no files, no commits, no marks.
// Turned down, it is as if it had never been.
func TestACandidateLeavesNoTraceUntilAccepted(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	write(t, p.Root, tigMain, "# 專案\n\n## 戰鬥\n\n攻擊可以暴擊\n")
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	r := tigRunner(build.Binding{Commits: []build.BindCommit{
		{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts", "src/combat/b.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以暴擊"}}},
	}})
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	commits := func() int {
		c, err := p.Tig().Commits(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(c.All())
	}
	before := commits()
	if in(t, p, "src/combat/a.ts") || strings.Contains(readMain(t, p), "<tig") || before != 0 {
		t.Fatalf("a trace before it was accepted: %d\n%s", before, readMain(t, p))
	}

	if err := build.Confirm(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if !in(t, p, "src/combat/a.ts") || commits() != 1 {
		t.Fatalf("accepted: %d", commits())
	}
	s := sentenceOf(t, p, "攻擊可以暴擊")
	if len(s.IDs) != 1 || s.Intents[0].Links[0].State != tig.LinkConfirmed || s.Intents[0].Links[0].Acceptance != tig.WorkAccepted {
		t.Fatalf("%+v", s)
	}
	if _, changes, err := build.ExternalChanges(ctx, p); err != nil || len(changes) != 0 {
		t.Fatalf("what it brought in is not an external change: %+v %v", changes, err)
	}
}

func TestDiscardingACandidate(t *testing.T) {
	ctx := context.Background()
	p, r, _ := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if in(t, p, "src/a.ts") {
		t.Fatal("in the project")
	}
	if err := build.Undo(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if statusOf(t, p, "a") != policy.StatusUndone || in(t, p, "src/a.ts") {
		t.Fatalf("%v", statusOf(t, p, "a"))
	}
	if read(t, p.Root, "src/map/grid.ts") != "export const size = 9; // local edit before construction\n" {
		t.Fatal("a local edit was touched")
	}
}

// Standing on a candidate: it sees what that one did, goes in only after it, and
// brings only its own files.
func TestStandingOnACandidate(t *testing.T) {
	ctx := context.Background()
	p, r, b := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	propose(t, p, "b", "乙", plan.Base{Kind: plan.BaseCandidate, On: "a", Goal: "甲"})
	if err := r.Build(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.saw["乙"], []string{"src/a.ts"}) {
		t.Fatalf("it does not see the one it stands on: %v", b.saw)
	}
	d, _ := p.Engine.Projection().Detail("b")
	res := d.Node.Attrs["result"].(map[string]any)
	if got := toStrings(res["changedFiles"]); !slices.Equal(got, []string{"src/b.ts"}) {
		t.Fatalf("changed: %v", got)
	}
	if err := build.Confirm(ctx, p, "b"); !errors.Is(err, build.ErrParentFirst) {
		t.Fatalf("before the one it stands on: %v", err)
	}
	if err := build.Confirm(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if in(t, p, "src/b.ts") {
		t.Fatal("it came in with the other")
	}
	if err := build.Confirm(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	if !in(t, p, "src/a.ts") || !in(t, p, "src/b.ts") {
		t.Fatal("both are in")
	}
}

// Taking back what something stands on: a finished one cannot go in; one that has
// not started is stale and can go on from the project.
func TestTakingBackTheGround(t *testing.T) {
	ctx := context.Background()
	p, r, b := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	propose(t, p, "b", "乙", plan.Base{Kind: plan.BaseCandidate, On: "a", Goal: "甲"})
	if err := r.Build(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	propose(t, p, "c", "丙", plan.Base{Kind: plan.BaseCandidate, On: "a", Goal: "甲"})
	if children := build.Children(p, "a"); len(children) != 1 || children[0].ID != "b" {
		t.Fatalf("children: %v", children)
	}
	if err := build.Undo(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if err := build.Confirm(ctx, p, "b"); !errors.Is(err, build.ErrBaseGone) {
		t.Fatalf("on what was taken back: %v", err)
	}
	if err := r.Build(ctx, p, "c"); !errors.Is(err, build.ErrStalePins) {
		t.Fatalf("starting on what was taken back: %v", err)
	}
	stale, err := build.StalePins(ctx, p, "c")
	if err != nil || len(stale) != 1 || stale[0].Why != build.PinBaseGone || !strings.Contains(build.StaleWords(stale), "「甲」") {
		t.Fatalf("%+v %v", stale, err)
	}
	if err := build.Repin(ctx, p, "c", events.ActorUser, "照現在的文檔施工"); err != nil {
		t.Fatal(err)
	}
	if err := r.Build(ctx, p, "c"); err != nil {
		t.Fatal(err)
	}
	if len(b.saw["丙"]) != 0 {
		t.Fatalf("it stands on the project now: %v", b.saw)
	}
}

// Alternatives start from the same ground, and choosing one takes the others away.
func TestAlternatives(t *testing.T) {
	ctx := context.Background()
	p, r, b := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	propose(t, p, "b", "乙", plan.Base{Kind: plan.BaseAlternative, On: "a", Goal: "甲"})
	if err := r.Build(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	propose(t, p, "c", "丙", plan.Base{Kind: plan.BaseAlternative, On: "a", Goal: "甲"})
	if len(b.saw["乙"]) != 0 {
		t.Fatalf("an alternative is not on top of it: %v", b.saw)
	}
	if err := build.Confirm(ctx, p, "b"); err != nil {
		t.Fatal(err)
	}
	if !in(t, p, "src/b.ts") || in(t, p, "src/a.ts") {
		t.Fatal("what is in the project")
	}
	if statusOf(t, p, "a") != policy.StatusUndone || statusOf(t, p, "c") != policy.StatusRejected {
		t.Fatalf("the others: %v %v", statusOf(t, p, "a"), statusOf(t, p, "c"))
	}
	if err := build.Confirm(ctx, p, "a"); err == nil {
		t.Fatal("the one not chosen went in")
	}
}

// What it waits for follows what it stands on.
func TestWaitingFollowsTheBase(t *testing.T) {
	ctx := context.Background()
	p, _, _ := poolProject(t)
	files := map[string]any{"files": []string{"src/same.ts"}}
	node := func(id string, base any) {
		if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": id, "type": "ChangeSet", "attrs": map[string]any{
			"goal": id, "status": policy.StatusApproved, "set": files, "base": base,
		}})}); err != nil {
			t.Fatal(err)
		}
	}
	node("a", nil)
	node("b", nil)
	node("c", plan.Base{Kind: plan.BaseAccepted})
	node("d", plan.Base{Kind: plan.BaseCandidate, On: "a"})
	node("e", plan.Base{Kind: plan.BaseAlternative, On: "a"})
	want := map[string]int{"b": 1, "c": 0, "d": 1, "e": 0}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for id, n := range want {
			if got := build.Prerequisites(g, id); len(got) != n {
				t.Errorf("%s waits for %+v", id, got)
			}
		}
	})
}

// What failed stays out; you can still take what it got done, knowingly.
func TestAFailedCandidateStaysOut(t *testing.T) {
	ctx := context.Background()
	p, r, b := poolProject(t)
	b.fail = true
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	r.Build(ctx, p, "a")
	if statusOf(t, p, "a") != policy.StatusFailed || in(t, p, "src/a.ts") {
		t.Fatalf("%v", statusOf(t, p, "a"))
	}
	if err := build.Confirm(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if !in(t, p, "src/a.ts") || statusOf(t, p, "a") != policy.StatusConfirmed {
		t.Fatal("taken knowingly")
	}
}

// A candidate is tried in a copy of what it left, gone once it goes in.
func TestTryingACandidate(t *testing.T) {
	ctx := context.Background()
	p, r, _ := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	root, err := build.RootOf(ctx, p, "a")
	if err != nil {
		t.Fatal(err)
	}
	if root == p.Root || read(t, root, "src/a.ts") != "甲\n" {
		t.Fatalf("%s", root)
	}
	if again, err := build.RootOf(ctx, p, "a"); err != nil || again != root {
		t.Fatalf("%s %v", again, err)
	}
	if err := build.Merge(ctx, p, "a", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("left behind: %v", err)
	}
	if now, err := build.RootOf(ctx, p, "a"); err != nil || now != p.Root {
		t.Fatalf("%s %v", now, err)
	}
}

// Merged but not accepted: 暫定. You can take it back, and it counts as candidate in
// the ledger until someone accepts it.
func TestProvisionalIsMergedAndNotAccepted(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	cs := proposeAndRun(t, tigRunner(build.Binding{}), p, "")
	res := resultOf(t, p, cs)
	if len(res.Commits) == 0 || acceptanceOf(t, p, res.Commits[0].Short) != tig.WorkCandidate {
		t.Fatalf("%+v", res.Commits)
	}
	if err := build.Merge(ctx, p, cs, false); err != nil {
		t.Fatal("merging twice does nothing:", err)
	}
	if got := resultOf(t, p, cs); len(got.Commits) != len(res.Commits) {
		t.Fatalf("%+v", got.Commits)
	}
	if err := build.ConfirmAs(ctx, p, cs, build.AcceptedByPolicy); err != nil {
		t.Fatal(err)
	}
	v, err := p.Tig().Show(ctx, res.Commits[0].Short)
	if err != nil || v.Work == nil || v.Work.Decision == nil || v.Work.Decision.By != tig.ByTool || v.Work.Decision.Via != build.ViaPolicy {
		t.Fatalf("%+v %v", v.Work, err)
	}
}

// Accepting every commit of a result in the documents is accepting the result.
func TestAcceptingEveryCommitConfirms(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	cs := proposeAndRun(t, tigRunner(build.Binding{}), p, "")
	res := resultOf(t, p, cs)
	if len(res.Commits) == 0 {
		t.Fatal("no commits")
	}
	for i, c := range res.Commits {
		if statusOf(t, p, cs) != policy.StatusBuilt {
			t.Fatalf("confirmed after %d of %d", i, len(res.Commits))
		}
		if _, err := build.DecideWork(ctx, p, build.WorkDecision{Work: c.Short, State: tig.WorkAccepted}, events.ActorUser); err != nil {
			t.Fatal(err)
		}
	}
	if statusOf(t, p, cs) != policy.StatusConfirmed {
		t.Fatalf("%v", statusOf(t, p, cs))
	}
}

// A proposal's base is yours to change, only to what is there.
func TestSetBase(t *testing.T) {
	ctx := context.Background()
	p, r, _ := poolProject(t)
	propose(t, p, "a", "甲", plan.Base{Kind: plan.BaseAccepted})
	if err := build.SetBase(ctx, p, "cs", plan.Base{Kind: plan.BaseCandidate, On: "nothing"}); err == nil {
		t.Fatal("on nothing")
	}
	if err := build.SetBase(ctx, p, "cs", plan.Base{Kind: plan.BaseCandidate, On: "cs"}); err == nil {
		t.Fatal("on itself")
	}
	if err := build.SetBase(ctx, p, "cs", plan.Base{Kind: plan.BaseCandidate, On: "a"}); err != nil {
		t.Fatal(err)
	}
	d, _ := p.Engine.Projection().Detail("cs")
	if b := plan.BaseOf(&d.Node); b.Goal != "甲" || b.On != "a" {
		t.Fatalf("%+v", b)
	}
	if err := r.Build(ctx, p, "a"); err != nil {
		t.Fatal(err)
	}
	if err := build.SetBase(ctx, p, "a", plan.Base{Kind: plan.BaseAccepted}); !errors.Is(err, build.ErrState) {
		t.Fatalf("after it started: %v", err)
	}
}
