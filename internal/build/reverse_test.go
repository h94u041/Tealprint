package build_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/h94u041/tig"

	"tealprint/internal/build"
	"tealprint/internal/events"
	"tealprint/internal/llm"
)

// reverseProject has a document that points at one file, says nothing of another,
// and a file nothing mentions.
func reverseProject(t *testing.T) build.Project {
	t.Helper()
	ctx := context.Background()
	p, _ := setupTigProject(t)
	write(t, p.Root, tigMain, "# 專案\n\n## 戰鬥\n\n存檔在 [這裡](src/save.ts)。\n\n敵人會被打倒。\n")
	write(t, p.Root, "src/save.ts", "export function save() {}\n")
	write(t, p.Root, "src/enemy.ts", "export function hit() {}\n")
	write(t, p.Root, "src/boot.ts", "export function boot() {}\n")
	write(t, p.Root, "src/util.ts", "export function util() {}\n")
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	return p
}

// The program's part costs nothing, writes only proposals, and nothing counts as
// matched until you say so.
func TestReverseMarkOnlyProposes(t *testing.T) {
	ctx := context.Background()
	p := reverseProject(t)
	report, err := build.ReverseMark(ctx, p, events.ActorTealPrint)
	if err != nil {
		t.Fatal(err)
	}
	if report.Proposed != 1 || report.OpenLines == 0 || report.OpenFiles == 0 {
		t.Fatalf("%+v", report)
	}
	s := sentenceOf(t, p, "存檔在 [這裡](src/save.ts)。")
	if s.Inferred || len(s.IDs) != 0 || len(s.Intents) != 1 || s.Intents[0].By != tig.ByTool || s.Intents[0].Via != tig.ViaReverse {
		t.Fatalf("%+v", s)
	}
	if l := s.Intents[0].Links; len(l) != 1 || l[0].State != tig.LinkProposed || !slices.Equal(l[0].Files, []string{"src/save.ts"}) || !strings.Contains(l[0].Reason, "link") {
		t.Fatalf("%+v", l)
	}
	if again, err := build.ReverseMark(ctx, p, events.ActorTealPrint); err != nil || again.Proposed != 0 {
		t.Fatalf("running again adds nothing: %+v %v", again, err)
	}

	// You agree: the code goes with the sentence, and the sentence is right.
	if err := build.DecideLink(ctx, p, build.LinkChoice{Intent: s.Intents[0].Short, Work: s.Intents[0].Links[0].Commit, State: tig.LinkConfirmed}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	s = sentenceOf(t, p, "存檔在 [這裡](src/save.ts)。")
	if len(s.IDs) != 1 || s.Intents[0].State != tig.IntentConfirmed || s.Intents[0].By != tig.ByHuman || s.Intents[0].Links[0].State != tig.LinkConfirmed {
		t.Fatalf("%+v", s)
	}
}

// The AI's part reads only what is open, proposes only, and can run again.
func TestAnalyzeReadsOnlyWhatIsOpen(t *testing.T) {
	ctx := context.Background()
	p := reverseProject(t)
	if _, err := build.ReverseMark(ctx, p, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	var asked []string
	answer := build.AnalyzeAnswer{}
	complete := func(_ context.Context, req llm.Request) (llm.Response, error) {
		asked = append(asked, req.Messages[0].Text)
		raw, _ := json.Marshal(answer)
		return llm.Response{Text: string(raw)}, nil
	}
	answer = build.AnalyzeAnswer{
		Matches: []build.ReverseMatch{
			{Line: "L99", Files: []string{"src/enemy.ts"}, Why: "沒有這一句"},
			{Line: "L1", Quote: "打倒", Files: []string{"src/enemy.ts", "src/nothing.ts"}, Why: "hit 會扣血"},
		},
		Sentences: []build.NewSentence{
			{Sentence: "主程式會啟動遊戲。", Under: "啟動", Files: []string{"src/boot.ts"}, Why: "檔案開頭在做初始化"},
			{Sentence: "沒有檔案。", Under: "啟動", Files: []string{"not/there.ts"}, Why: "x"},
		},
	}
	report, err := build.Analyze(ctx, p, complete, events.ActorTealPrint)
	if err != nil {
		t.Fatal(err)
	}
	if report.Matched != 1 || report.Added != 1 {
		t.Fatalf("%+v", report)
	}
	if !slices.Contains(report.Left, "src/util.ts") || slices.Contains(report.Left, "src/enemy.ts") || slices.Contains(report.Left, "src/boot.ts") {
		t.Fatalf("what it said nothing about: %+v", report.Left)
	}
	if !strings.Contains(asked[0], "L1 敵人會被打倒。") || !strings.Contains(asked[0], "src/enemy.ts") || strings.Contains(asked[0], "存檔在") || strings.Contains(asked[0], "src/save.ts") {
		t.Fatalf("what the program placed is not sent:\n%s", asked[0])
	}
	s := sentenceOf(t, p, "敵人會被打倒。")
	it := s.Intents[0]
	if s.Inferred || len(s.IDs) != 0 || it.Text != "打倒" || it.By != tig.ByAI || it.Via != build.ViaAnalysis || it.Links[0].State != tig.LinkProposed || it.Links[0].Reason != "hit 會扣血" || !slices.Equal(it.Links[0].Files, []string{"src/enemy.ts"}) {
		t.Fatalf("%+v", s)
	}
	guess := sentenceOf(t, p, "主程式會啟動遊戲。")
	if !guess.Inferred || guess.Intents[0].State != tig.IntentProposed || len(guess.IDs) != 0 {
		t.Fatalf("%+v", guess)
	}
	if doc := readMain(t, p); strings.Contains(doc, "主程式") {
		t.Fatalf("a guess in the design:\n%s", doc)
	}

	// Run again, and only what is still open goes to it.
	answer = build.AnalyzeAnswer{}
	if _, err := build.Analyze(ctx, p, complete, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || strings.Contains(asked[1], "src/enemy.ts") || strings.Contains(asked[1], "src/boot.ts\n") || !strings.Contains(asked[1], "src/util.ts") {
		t.Fatalf("second time:\n%s", asked[1])
	}

	// Turning down a guess's only code takes the guess away.
	if err := build.DecideLink(ctx, p, build.LinkChoice{Intent: guess.Intents[0].Short, Work: guess.Intents[0].Links[0].Commit, State: tig.LinkRejected}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(p.Root, ".tealprint", "inferred.md"))
	if strings.Contains(string(data), "主程式") {
		t.Fatalf("%s", data)
	}
	// Turning down what a line of the design goes with leaves the line.
	if err := build.DecideLink(ctx, p, build.LinkChoice{Intent: it.Short, Work: it.Links[0].Commit, State: tig.LinkRejected}, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if s := sentenceOf(t, p, "敵人會被打倒。"); len(s.Intents) != 1 || len(s.Intents[0].Links) != 0 || s.Intents[0].State != tig.IntentProposed {
		t.Fatalf("%+v", s)
	}
}

// Nothing left to read costs nothing.
func TestAnalyzeWithNothingOpenAsksNothing(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	write(t, p.Root, "src/a.ts", "a\n")
	files, err := build.ProjectFiles(ctx, p.Root, p.Skip)
	if err != nil {
		t.Fatal(err)
	}
	var doc strings.Builder
	doc.WriteString("# 專案\n")
	for _, f := range files {
		if !strings.HasSuffix(f, ".md") {
			doc.WriteString("\n程式在 `" + f + "`。\n")
		}
	}
	write(t, p.Root, tigMain, doc.String())
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := build.ReverseMark(ctx, p, events.ActorTealPrint); err != nil {
		t.Fatal(err)
	}
	called := false
	report, err := build.Analyze(ctx, p, func(context.Context, llm.Request) (llm.Response, error) {
		called = true
		return llm.Response{}, fmt.Errorf("no")
	}, events.ActorTealPrint)
	if err != nil || called || report.Total() != 0 {
		t.Fatalf("%+v %v %v", report, err, called)
	}
}

// Force says it all at once: one commit, a mark on every line.
func TestForceInit(t *testing.T) {
	ctx := context.Background()
	p, _ := setupTigProject(t)
	write(t, p.Root, tigMain, "# 專案\n\n第一句。\n\n第二句。\n")
	st, err := build.JoinTig(ctx, p, true, events.ActorUser)
	if err != nil {
		t.Fatal(err)
	}
	if st.Baseline == "" || st.Commits != 1 {
		t.Fatalf("%+v", st)
	}
	s := sentenceOf(t, p, "第一句。")
	if fmt.Sprint(s.IDs) != "["+st.Baseline+"]" || s.Intents[0].State != tig.IntentProposed || s.Intents[0].Via != tig.ViaInit || s.Intents[0].Links[0].State != tig.LinkConfirmed {
		t.Fatalf("%+v", s)
	}
	if doc := readMain(t, p); strings.Count(doc, "<tig l=\"") != 2 {
		t.Fatalf("%s", doc)
	}
	if _, err := build.JoinTig(ctx, p, true, events.ActorUser); err != nil {
		t.Fatal("it can run again:", err)
	}
}
