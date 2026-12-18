package build_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/h94u041/tig"
	"tealprint/internal/engine"

	"tealprint/internal/build"
	"tealprint/internal/events"
)

// tigMain is the main document of the joined test projects.
const tigMain = ".tealprint/tealprint.md"

// tigInferred is where a guess waits until you agree with it.
const tigInferred = ".tealprint/inferred.md"

func readDoc(t *testing.T, p build.Project, doc string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(doc)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// sentenceOf is a sentence as the relations read it.
func sentenceOf(t *testing.T, p build.Project, text string) tig.Sentence {
	t.Helper()
	rel := build.Relations(context.Background(), p)
	if rel == nil {
		t.Fatal("no relations")
	}
	for _, s := range rel.Sentences {
		if s.Text == text {
			return s
		}
	}
	t.Fatalf("no sentence %q in %+v", text, rel.Sentences)
	return tig.Sentence{}
}

func readMain(t *testing.T, p build.Project) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(tigMain)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A joined project: the builder's report becomes commits, and their hashids
// go into the sentences. Blocks are a line of commits.
func TestConstructionWritesCommitsAndMarks(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".tig", "objects")); err != nil {
		t.Fatal(err)
	}

	r := tigRunner(build.Binding{Commits: []build.BindCommit{
		{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以暴擊", Under: "戰鬥"}}},
		{Intent: "加入閃避", Paths: []string{"src/combat/b.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以被閃避", Under: "戰鬥"}}},
	}})
	cs := proposeAndRun(t, r, p, block)
	res := resultOf(t, p, cs)
	if len(res.Commits) != 2 || !res.Commits[0].Bound || !res.Commits[1].Bound {
		t.Fatalf("commits: %+v (%s)", res.Commits, res.TigError)
	}
	if res.TigError != "" {
		t.Fatal(res.TigError)
	}
	// What the builder says is only a guess: the design does not have it yet,
	// and its commits wait for you.
	guesses := readDoc(t, p, tigInferred)
	for i, want := range []string{"攻擊可以暴擊", "攻擊可以被閃避"} {
		if !strings.Contains(guesses, want+" <tig l=\"") {
			t.Fatalf("no mark for %s:\n%s", want, guesses)
		}
		s := sentenceOf(t, p, want)
		if !s.Inferred || fmt.Sprint(s.IDs) != "["+res.Commits[i].Short+"]" || len(s.Intents) != 1 || s.Intents[0].State != tig.IntentProposed || s.Intents[0].By != tig.ByAI || s.Intents[0].Via != build.ViaBuilder {
			t.Fatalf("the guess: %+v", s)
		}
		if len(s.Intents[0].Commits) != 1 || acceptanceOf(t, p, s.Intents[0].Commits[0]) != tig.WorkCandidate {
			t.Fatalf("its commit: %+v", s.Intents[0].Commits)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(tigMain))); err == nil && strings.Contains(readMain(t, p), "攻擊") {
		t.Fatalf("a guess in the design:\n%s", readMain(t, p))
	}
	// Saying yes moves it into the design; saying no takes it away.
	if _, err := build.DecideIntent(ctx, p, build.IntentDecision{Intent: sentenceOf(t, p, "攻擊可以暴擊").Intents[0].Short, Action: "confirm", Under: "戰鬥"}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := build.DecideIntent(ctx, p, build.IntentDecision{Intent: sentenceOf(t, p, "攻擊可以被閃避").Intents[0].Short, Action: "reject"}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	doc := readMain(t, p)
	if !strings.Contains(doc, "攻擊可以暴擊 <tig l=\"") || strings.Contains(doc, "閃避") {
		t.Fatalf("the design:\n%s", doc)
	}
	if text := readDoc(t, p, tigInferred); strings.Contains(text, "攻擊") {
		t.Fatalf("the guesses:\n%s", text)
	}
	if s := sentenceOf(t, p, "攻擊可以暴擊"); s.Inferred || s.Intents[0].State != tig.IntentConfirmed || s.Intents[0].By != tig.ByHuman {
		t.Fatalf("confirmed: %+v", s)
	}
	// Accepting a commit is one more record; rejecting only says so.
	if _, err := build.DecideWork(ctx, p, build.WorkDecision{Work: res.Commits[0].Short, State: tig.WorkAccepted}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if s := sentenceOf(t, p, "攻擊可以暴擊"); acceptanceOf(t, p, s.Intents[0].Commits[0]) != tig.WorkAccepted {
		t.Fatalf("accepted: %+v", s.Intents[0].Commits)
	}

	// The commit knows its files, its sentence, its steps and its blocks.
	repo := p.Tig()
	a, err := repo.Analyze(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.Commit(res.Commits[0].Short)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Files) != 1 || v.Files[0] != "src/combat/a.ts" || len(v.Marks) != 1 || len(v.Steps) == 0 {
		t.Fatalf("view: %+v", v)
	}

	// Marking the document is not an external change.
	_, changes, err := build.ExternalChanges(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range changes {
		if c.Path == tigMain || c.Path == tigInferred {
			t.Fatalf("the marks show as an external change: %+v", changes)
		}
	}

	// Undoing it takes the commits off the intents; the sentences stay as design.
	if err := build.Undo(ctx, p, cs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readMain(t, p), "攻擊可以暴擊") || len(sentenceOf(t, p, "攻擊可以暴擊").IDs) != 0 {
		t.Fatalf("after undo:\n%s", readMain(t, p))
	}
	if _, err := os.Stat(filepath.Join(p.Root, "src", "combat", "a.ts")); !os.IsNotExist(err) {
		t.Fatalf("a.ts is still there: %v", err)
	}
	works, _ := p.Tig().Works(ctx, 1)
	if works[0].Result != tig.ResultRolledBack {
		t.Fatalf("last commit: %+v", works[0])
	}
}

// No report: the whole construction is one commit no sentence names.
func TestConstructionWithoutReportIsOneUnboundCommit(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	r := tigRunner(build.Binding{})
	res := resultOf(t, p, proposeAndRun(t, r, p, block))
	if len(res.Commits) != 1 || res.Commits[0].Bound {
		t.Fatalf("commits: %+v", res.Commits)
	}
}

// A report that leaves a file out: it goes in a commit of its own.
func TestLeftoverFilesGetACommit(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	r := tigRunner(build.Binding{Commits: []build.BindCommit{
		{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts", "never-changed.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以暴擊"}}},
	}})
	res := resultOf(t, p, proposeAndRun(t, r, p, block))
	if len(res.Commits) != 2 || !res.Commits[0].Bound || res.Commits[1].Bound {
		t.Fatalf("commits: %+v", res.Commits)
	}
}

// Sentences about what was there before joining name the baseline commit.
func TestBaselineCanBeNamed(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	st, err := build.JoinTig(ctx, p, true, events.ActorUser)
	if err != nil {
		t.Fatal(err)
	}
	if st.Baseline == "" || st.Commits != 1 {
		t.Fatalf("status: %+v", st)
	}
	r := tigRunner(build.Binding{
		Commits: []build.BindCommit{{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts", "src/combat/b.ts"}}},
		Marks:   []build.BindMark{{Text: "存檔沿用舊的格式", Commits: []string{st.Baseline}}},
	})
	proposeAndRun(t, r, p, block)
	if s := sentenceOf(t, p, "存檔沿用舊的格式"); !s.Inferred || fmt.Sprint(s.IDs) != "["+st.Baseline+"]" {
		t.Fatalf("the sentence: %+v", s)
	}
}

// 暢通 answers for you: its sentences go straight into the design, on record as
// the AI's, and its commits stand.
func TestSmoothIsAuthorized(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	p.Decide = func(context.Context, build.DecisionAsk) (build.Decision, error) { return build.Decision{}, nil }
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	r := tigRunner(build.Binding{Commits: []build.BindCommit{
		{Intent: "加入暴擊", Paths: []string{"src/combat/a.ts"}, Sentences: []build.BindSentence{{Text: "攻擊可以暴擊", Under: "戰鬥"}}},
	}})
	res := resultOf(t, p, proposeAndRun(t, r, p, block))
	if res.TigError != "" {
		t.Fatal(res.TigError)
	}
	if doc := readMain(t, p); !strings.Contains(doc, "攻擊可以暴擊 <tig l=\"") {
		t.Fatalf("the design:\n%s", doc)
	}
	s := sentenceOf(t, p, "攻擊可以暴擊")
	if s.Inferred || s.Intents[0].State != tig.IntentConfirmed || s.Intents[0].By != tig.ByAI || s.Intents[0].Via != build.ViaSmooth {
		t.Fatalf("the sentence: %+v", s)
	}
	if acceptanceOf(t, p, s.Intents[0].Commits[0]) != tig.WorkAccepted {
		t.Fatalf("the commit: %+v", s.Intents[0].Commits)
	}
}

// A sentence you approved is an intent you confirmed; editing its line makes it
// one to look at again, and only that one.
func TestApprovedSentencesAreConfirmed(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	d, _ := p.Engine.Projection().Detail("cs")
	raw, _ := json.Marshal(map[string]any{"id": "cs", "attrs": map[string]any{"newSentences": []map[string]any{{"text": "攻擊可以暴擊", "under": "戰鬥"}, {"text": "敵人會被打倒", "under": "戰鬥"}}}})
	if _, err := p.Engine.Execute(ctx, events.ActorUser, []engine.Command{{Type: engine.UpdateNode, ExpectedRevision: d.Node.Revision, Payload: raw}}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	s := sentenceOf(t, p, "攻擊可以暴擊")
	if s.Inferred || len(s.Intents) != 1 || s.Intents[0].State != tig.IntentConfirmed || s.Intents[0].By != tig.ByHuman || s.Intents[0].Via != build.ViaPlanner || s.Marked == "" {
		t.Fatalf("approved: %+v", s)
	}
	short := s.Intents[0].Short
	write(t, p.Root, tigMain, strings.Replace(readMain(t, p), "攻擊可以暴擊", "攻擊可以暴擊兩次", 1))
	if _, err := build.SyncLines(ctx, p, events.ActorUser, "測試"); err != nil {
		t.Fatal(err)
	}
	edited := sentenceOf(t, p, "攻擊可以暴擊兩次")
	if len(edited.Intents) != 1 || edited.Intents[0].Short != short || !edited.Intents[0].Review || edited.Intents[0].Revision != 2 {
		t.Fatalf("edited: %+v", edited)
	}
	if other := sentenceOf(t, p, "敵人會被打倒"); other.Intents[0].Review {
		t.Fatalf("the other line: %+v", other)
	}
	v, err := p.Tig().Show(ctx, short+"#1")
	if err != nil || v.Intent == nil || v.Intent.Text != "攻擊可以暴擊" || v.Intent.Current != 2 {
		t.Fatalf("show: %+v %v", v, err)
	}
}

// Folding replaces the children in the marks; they stay findable.
func TestReportedFold(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	r := tigRunner(build.Binding{
		Commits: []build.BindCommit{
			{Intent: "一", Paths: []string{"src/combat/a.ts"}, Sentences: []build.BindSentence{{Text: "同一句話"}}},
			{Intent: "二", Paths: []string{"src/combat/b.ts"}, Sentences: []build.BindSentence{{Text: "同一句話"}}},
		},
		Fold: []build.BindFold{{Intent: "這句話的全部", Commits: []string{"#1", "#2"}}},
	})
	res := resultOf(t, p, proposeAndRun(t, r, p, block))
	if res.TigError != "" {
		t.Fatal(res.TigError)
	}
	commits, err := p.Tig().Commits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	all := commits.All()
	parent := all[len(all)-1]
	if parent.Result != tig.ResultFolded || len(parent.Children) != 2 {
		t.Fatalf("parent: %+v", parent)
	}
	if s := sentenceOf(t, p, "同一句話"); fmt.Sprint(s.IDs) != "["+commits.Short(parent.ID)+"]" {
		t.Fatalf("the sentence: %+v", s)
	}
	for _, c := range res.Commits {
		if _, err := commits.Resolve(c.Short); err != nil {
			t.Fatal(err)
		}
	}
}

// A project that has not joined writes nothing into its folder.
func TestNotJoinedStaysAway(t *testing.T) {
	ctx := context.Background()
	p, block := setupTigProject(t)
	r := tigRunner(build.Binding{})
	res := resultOf(t, p, proposeAndRun(t, r, p, block))
	if len(res.Commits) != 0 {
		t.Fatalf("commits: %+v", res.Commits)
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".tig")); !os.IsNotExist(err) {
		t.Fatalf(".tig: %v", err)
	}
	if _, err := p.Tig().Head(ctx); err != nil {
		t.Fatal(err)
	}
}

// The old chain (its head had another name, its trees another header) still
// reads, also after the project joined.
func TestOldSnapshotsStillRead(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	file, err := p.Objects.PutObject(ctx, []byte("package a\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := p.Objects.PutObject(ctx, []byte("tealprint-tree 1\nf "+file+" 10 old.go\n"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := p.Objects.PutObject(ctx, []byte("tig-snapshot 1\ntree "+tree+"\nat 2026-01-01T00:00:00Z\nreason open\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Cache, "tig-head"), []byte(snap+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head, err := p.Tig().Head(ctx)
	if err != nil || head.ID != snap {
		t.Fatalf("head: %+v %v", head, err)
	}
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	got, ok := p.Tig().Content(ctx, tree, "old.go")
	if !ok || string(got) != "package a\n" {
		t.Fatalf("content after joining: %q %v", got, ok)
	}
}

func TestMainDocCanMove(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(p.Root, filepath.FromSlash(tigMain))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("# 主文檔\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := build.SetMainDoc(ctx, p, "docs/design.md"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(p.Root, "docs", "design.md")); err != nil || string(raw) != "# 主文檔\n" {
		t.Fatalf("moved: %q %v", raw, err)
	}
	st, err := build.StatusOfTig(ctx, p)
	if err != nil || st.Root != "docs/design.md" {
		t.Fatalf("status: %+v %v", st, err)
	}
	for _, bad := range []string{"../out.md", "a.txt", ".tig/x.md"} {
		if err := build.SetMainDoc(ctx, p, bad); err == nil {
			t.Fatalf("%s was accepted", bad)
		}
	}
}

// .tig goes into Git with the project, but it is not the project's code: no
// file of it is scanned, listed or adopted as a block.
func TestTigFolderIsNotCode(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	if _, err := build.JoinTig(ctx, p, true, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	files, err := build.ProjectFiles(ctx, p.Root, p.Skip)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f, ".tig") {
			t.Fatalf("scanned %s", f)
		}
	}
	files, err = build.ProjectFiles(ctx, p.Root, p.Skip)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f, ".tig") {
			t.Fatalf("listed %s", f)
		}
	}
}

func TestBindingCheck(t *testing.T) {
	for _, bad := range []build.Binding{
		{},
		{Commits: []build.BindCommit{{Paths: []string{"a"}}}},
		{Commits: []build.BindCommit{{Intent: "x"}}},
		{Commits: []build.BindCommit{{Intent: "x", Paths: []string{"a"}, Sentences: []build.BindSentence{{Text: "兩\n行"}}}}},
		{Marks: []build.BindMark{{Text: "x"}}},
		{Commits: []build.BindCommit{{Intent: "x", Paths: []string{"a"}}}, Fold: []build.BindFold{{Intent: "y", Commits: []string{"#1"}}}},
	} {
		if bad.Check() == nil {
			raw, _ := json.Marshal(bad)
			t.Fatalf("accepted %s", raw)
		}
	}
}

// Two constructions at once, each in its workspace: both commits are on the
// chain, and the workspaces wrote nothing into the project's heads.
func TestParallelConstructionsKeepTheirCommits(t *testing.T) {
	ctx := context.Background()
	_, p, _, b := parallelSetup(t, map[string][2]string{
		"甲": {"src/combat/a.ts", "export const a = 1;\n"},
		"乙": {"src/map/b.ts", "export const b = 2;\n"},
	})
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	buildBoth(t, p, b)
	for _, id := range []string{"a", "b"} {
		if err := build.Merge(ctx, p, id, false); err != nil {
			t.Fatal(err)
		}
	}
	commits, err := p.Tig().Commits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, w := range commits.All() {
		for _, cs := range w.Extra["x-changeset"] {
			seen[cs] = true
		}
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("commits of: %v", seen)
	}
	report, err := p.Tig().Analyze(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Report.Unbound) != 2 {
		t.Fatalf("unbound: %v", report.Report.Unbound)
	}
}

// reportingBuilder changes two files and reports its binding.
type reportingBuilder struct{ report build.Binding }

func (b reportingBuilder) Name() string { return "fake" }
func (b reportingBuilder) Build(ctx context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	put(job.Root, "src/combat/a.ts", "export const a = 1;\n")
	put(job.Root, "src/combat/b.ts", "export const b = 1;\n")
	if job.Bind != nil && (len(b.report.Commits) > 0 || len(b.report.Marks) > 0) {
		if err := job.Bind(ctx, b.report); err != nil {
			return build.Outcome{}, err
		}
	}
	return build.Outcome{Summary: "完成"}, nil
}

func tigRunner(report build.Binding) *build.Runner {
	return &build.Runner{Builder: reportingBuilder{report: report}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
}

func setupTigProject(t *testing.T) (build.Project, string) {
	t.Helper()
	p, _ := setup(t, gitRepo(t))
	p.Cache = t.TempDir()
	return p, "combat"
}

func proposeAndRun(t *testing.T, r *build.Runner, p build.Project, _ string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if err := build.Merge(ctx, p, "cs", false); err != nil {
		t.Fatal(err)
	}
	return "cs"
}

func resultOf(t *testing.T, p build.Project, cs string) build.Result {
	t.Helper()
	d, ok := p.Engine.Projection().Detail(cs)
	if !ok {
		t.Fatal("no construction")
	}
	raw, _ := json.Marshal(d.Node.Attrs["result"])
	var res build.Result
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func acceptanceOf(t *testing.T, p build.Project, short string) string {
	t.Helper()
	v, err := p.Tig().Show(context.Background(), short)
	if err != nil || v.Work == nil {
		t.Fatalf("show %s: %+v %v", short, v, err)
	}
	return v.Work.Acceptance
}
