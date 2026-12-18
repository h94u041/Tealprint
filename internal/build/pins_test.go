package build_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/h94u041/tig"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// pinProject has a line someone agreed with and a line nothing means yet.
func pinProject(t *testing.T) build.Project {
	t.Helper()
	ctx := context.Background()
	p, _ := setupTigProject(t)
	write(t, p.Root, tigMain, "# 專案\n\n## 戰鬥\n\n攻擊會扣血。\n\n敵人會逃跑。\n")
	if _, err := build.JoinTig(ctx, p, false, events.ActorUser); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Tig().Mark(ctx, tig.MarkInput{Sentence: "攻擊會扣血。", State: tig.IntentConfirmed, By: tig.ByHuman, Via: tig.ViaDirect, Actor: events.ActorUser}); err != nil {
		t.Fatal(err)
	}
	build.ForgetPicture(p)
	return p
}

// pinned plans the construction on these seeds.
func pinned(t *testing.T, p build.Project, seeds tig.SetInput) {
	t.Helper()
	ctx := context.Background()
	set := build.Relations(ctx, p).Set(seeds)
	d, _ := p.Engine.Projection().Detail("cs")
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "cs", "attrs": map[string]any{
		"set": set, "seeds": plan.WithIntents(seeds, set), "pins": plan.PinsOf(set),
	}})}); err != nil {
		t.Fatal(err)
	}
}

func rewrite(t *testing.T, p build.Project, from, to string) {
	t.Helper()
	doc := readMain(t, p)
	if !strings.Contains(doc, from) {
		t.Fatalf("no %q in:\n%s", from, doc)
	}
	write(t, p.Root, tigMain, strings.Replace(doc, from, to, 1))
	build.ForgetPicture(p)
}

func attrs(t *testing.T, p build.Project) map[string]any {
	t.Helper()
	d, ok := p.Engine.Projection().Detail("cs")
	if !ok {
		t.Fatal("no construction")
	}
	return d.Node.Attrs
}

// An intent is pinned at the version the plan read; editing the line shows at once,
// and going on with the new words pins the new version.
func TestAnEditedLineIsNoticedAndFollowed(t *testing.T) {
	ctx := context.Background()
	p := pinProject(t)
	pinned(t, p, tig.SetInput{Sentences: []string{"攻擊會扣血。"}})
	short := sentenceOf(t, p, "攻擊會扣血。").Intents[0].Short
	if got := fmt.Sprint(attrs(t, p)["pins"]); !strings.Contains(got, short+"#1") {
		t.Fatalf("pins: %s", got)
	}
	if stale, err := build.StalePins(ctx, p, "cs"); err != nil || len(stale) != 0 {
		t.Fatalf("nothing changed: %+v %v", stale, err)
	}

	rewrite(t, p, "攻擊會扣血。", "攻擊會扣兩倍血。")
	stale, err := build.StalePins(ctx, p, "cs")
	if err != nil || len(stale) != 1 || stale[0].Why != build.PinEdited || stale[0].Was != "攻擊會扣血。" || stale[0].Now != "攻擊會扣兩倍血。" {
		t.Fatalf("%+v %v", stale, err)
	}
	if words := build.StaleWords(stale); !strings.Contains(words, "「攻擊會扣血。」改成了「攻擊會扣兩倍血。」") {
		t.Fatal(words)
	}

	// The words moved on, and it still finds the line through the intent.
	if err := build.Repin(ctx, p, "cs", events.ActorUser, "照現在的文檔施工"); err != nil {
		t.Fatal(err)
	}
	if stale, err := build.StalePins(ctx, p, "cs"); err != nil || len(stale) != 0 {
		t.Fatalf("after going on: %+v %v", stale, err)
	}
	a := attrs(t, p)
	if got := fmt.Sprint(a["pins"]); !strings.Contains(got, short+"#2") {
		t.Fatalf("pins: %s", got)
	}
	if got := fmt.Sprint(a["set"]); !strings.Contains(got, "攻擊會扣兩倍血。") {
		t.Fatalf("set: %s", got)
	}
}

// A line nothing means yet is pinned by its words.
func TestALineWithNoIntentIsPinnedByItsWords(t *testing.T) {
	ctx := context.Background()
	p := pinProject(t)
	pinned(t, p, tig.SetInput{Sentences: []string{"敵人會逃跑。"}})
	if stale, err := build.StalePins(ctx, p, "cs"); err != nil || len(stale) != 0 {
		t.Fatalf("%+v %v", stale, err)
	}
	rewrite(t, p, "敵人會逃跑。\n", "")
	stale, err := build.StalePins(ctx, p, "cs")
	if err != nil || len(stale) != 1 || stale[0].Why != build.PinGone || stale[0].Was != "敵人會逃跑。" {
		t.Fatalf("%+v %v", stale, err)
	}
}

// An intent someone turned down or retired no longer stands.
func TestDecidedIntentsAreNoticed(t *testing.T) {
	for _, c := range []struct{ action, why string }{{"reject", build.PinRejected}, {"retire", build.PinDeprecated}} {
		t.Run(c.action, func(t *testing.T) {
			ctx := context.Background()
			p := pinProject(t)
			pinned(t, p, tig.SetInput{Sentences: []string{"攻擊會扣血。"}})
			short := sentenceOf(t, p, "攻擊會扣血。").Intents[0].Short
			if _, err := build.DecideIntent(ctx, p, build.IntentDecision{Intent: short, Action: c.action, Reason: "不要了"}, events.ActorUser); err != nil {
				t.Fatal(err)
			}
			stale, err := build.StalePins(ctx, p, "cs")
			if err != nil || len(stale) != 1 || stale[0].Why != c.why {
				t.Fatalf("%+v %v", stale, err)
			}
		})
	}
}

type promptBuilder struct{ prompt *string }

func (promptBuilder) Name() string { return "fake" }
func (b promptBuilder) Build(_ context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	*b.prompt = job.Prompt
	return build.Outcome{Summary: "done"}, nil
}

// A construction that waited its turn does not start on words that have changed,
// and is still approved for someone to say what to do.
func TestBuildStopsOnChangedWords(t *testing.T) {
	ctx := context.Background()
	p := pinProject(t)
	pinned(t, p, tig.SetInput{Sentences: []string{"攻擊會扣血。"}, Files: []string{"src/combat/damage.ts"}})
	short := sentenceOf(t, p, "攻擊會扣血。").Intents[0].Short
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	rewrite(t, p, "攻擊會扣血。", "攻擊會扣兩倍血。")
	var prompt string
	r := &build.Runner{Builder: promptBuilder{&prompt}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); !errors.Is(err, build.ErrStalePins) {
		t.Fatalf("it starts: %v", err)
	}
	if attrs(t, p)["status"] != policy.StatusApproved || prompt != "" {
		t.Fatalf("%v %q", attrs(t, p)["status"], prompt)
	}
	if err := build.Repin(ctx, p, "cs", events.ActorUser, "照現在的文檔施工"); err != nil {
		t.Fatal(err)
	}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "攻擊會扣兩倍血。") || !strings.Contains(prompt, short+"#2") {
		t.Fatalf("the builder gets the version:\n%s", prompt)
	}
}

// 暢通 does not stop: it goes on with the new words and says so.
func TestSmoothGoesOnWithTheNewWords(t *testing.T) {
	ctx := context.Background()
	p := pinProject(t)
	p.Decide = func(context.Context, build.DecisionAsk) (build.Decision, error) {
		t.Fatal("no model is asked")
		return build.Decision{}, nil
	}
	pinned(t, p, tig.SetInput{Sentences: []string{"攻擊會扣血。"}, Files: []string{"src/combat/damage.ts"}})
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	rewrite(t, p, "攻擊會扣血。", "攻擊會扣兩倍血。")
	var prompt string
	r := &build.Runner{Builder: promptBuilder{&prompt}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "攻擊會扣兩倍血。") {
		t.Fatalf("the prompt:\n%s", prompt)
	}
	if got := fmt.Sprint(attrs(t, p)["notice"]); !strings.Contains(got, "「攻擊會扣血。」改成了「攻擊會扣兩倍血。」") {
		t.Fatal(got)
	}
	decisions, err := build.ReadDecisions(ctx, p.Engine.Log())
	if err != nil || len(decisions) != 1 || decisions[0].Answer != build.AnswerPinNow {
		t.Fatalf("%+v %v", decisions, err)
	}
}

// What an approval writes is pinned too.
func TestApprovalPinsWhatItWrites(t *testing.T) {
	ctx := context.Background()
	p := pinProject(t)
	d, _ := p.Engine.Projection().Detail("cs")
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "cs", "attrs": map[string]any{
		"newSentences": []map[string]any{{"text": "攻擊可以暴擊。", "under": "戰鬥"}},
	}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	short := sentenceOf(t, p, "攻擊可以暴擊。").Intents[0].Short
	if got := fmt.Sprint(attrs(t, p)["pins"]); !strings.Contains(got, short+"#1") {
		t.Fatalf("pins: %s", got)
	}
	var prompt string
	r := &build.Runner{Builder: promptBuilder{&prompt}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Build(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "攻擊可以暴擊。（戰鬥）〔"+short+"#1〕") {
		t.Fatalf("the prompt:\n%s", prompt)
	}
}
