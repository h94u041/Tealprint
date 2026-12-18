package build_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/hands"
	"tealprint/internal/llm"
	"tealprint/internal/plan"
	"tealprint/internal/policy"
)

// A builder that describes its work in glowing words, so a test can see those words
// do not reach the reviewer.
type boastingBuilder struct{ files map[string]string }

const boast = "全部完成而且完全符合需求"

func (*boastingBuilder) Name() string { return "fake" }
func (b *boastingBuilder) Build(_ context.Context, job build.Job, _ func(build.Action)) (build.Outcome, error) {
	for f, c := range b.files {
		put(job.Root, f, c)
	}
	return build.Outcome{Summary: boast}, nil
}

// builtForReview is a finished candidate with what planning pinned, and checks.
func builtForReview(t *testing.T, checks []string) (build.Project, string) {
	t.Helper()
	ctx := context.Background()
	p, _ := setup(t, gitRepo(t))
	r := &build.Runner{Builder: &boastingBuilder{files: map[string]string{
		"src/delete.ts":      "export function deleteAccount() { removeUser(); }\n",
		"src/delete.test.ts": "test('deletes', () => {})\n",
		"src/extra.ts":       "export const unrelated = 1;\n",
	}}, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": "reviewreq", "type": "Request", "attrs": map[string]any{"text": "我要能刪除帳號"}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": "reviewcs", "type": "ChangeSet", "attrs": map[string]any{
		"goal": "刪除帳號", "status": policy.StatusProposed, "request": "reviewreq",
		"items":        []map[string]any{{"block": "reviewcs", "degree": "small", "summary": "刪除帳號"}},
		"newSentences": []map[string]any{{"text": "使用者可以永久刪除帳號。"}},
		"pins": []plan.Pin{
			{Ref: "i7f3a#2", Intent: "i7f3a", Revision: 2, Text: "使用者可以永久刪除帳號。"},
			{Ref: "ibbbb#1", Intent: "ibbbb", Revision: 1, Text: "登入需要密碼。"},
		},
		"doneWhen": []string{"按下刪除後帳號消失"},
		"checks":   checks,
	}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, p, "reviewcs"); err != nil {
		t.Fatal(err)
	}
	if err := r.Build(ctx, p, "reviewcs"); err != nil {
		t.Fatal(err)
	}
	return p, "reviewcs"
}

// answering is a reviewer that says the given thing and remembers what it was shown.
func answering(saw *llm.Request, answer build.ReviewAnswer, fail error) func(context.Context, llm.Request) (llm.Response, error) {
	return func(_ context.Context, req llm.Request) (llm.Response, error) {
		*saw = req
		if fail != nil {
			return llm.Response{}, fail
		}
		raw, _ := json.Marshal(answer)
		return llm.Response{Text: string(raw), Model: "fake-review"}, nil
	}
}

func parseAnswer(t *testing.T, s string) build.ReviewAnswer {
	t.Helper()
	var a build.ReviewAnswer
	if err := json.Unmarshal([]byte(s), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func itemsByText(r build.Review) map[string]build.ReviewItem {
	out := map[string]build.ReviewItem{}
	for _, it := range r.Items {
		out[it.Text] = it
	}
	return out
}

// The reviewer gets what was pinned, the real change and what the checks said, and
// not what the builder said. Nothing moves in the project, and accepting still works.
func TestTheReviewerDoesNotHearTheBuilder(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, []string{"exit 0"})
	before, _ := build.ProjectFiles(ctx, p.Root, nil)

	checks := build.ReviewChecks(mustNode(t, p, id), p.Hands)
	for i := range checks {
		checks[i].Run = true
	}
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := build.StartReview(ctx, ctx, p, id); !errors.Is(err, build.ErrState) {
		t.Fatalf("two at once: %v", err)
	}
	var saw llm.Request
	got := build.RunReview(run, p, id, checks, answering(&saw, parseAnswer(t, `{"items":[
		{"code":"N1","verdict":"conformant","why":"有刪除函式","evidence":[{"source":"src/delete.ts","quote":"export function deleteAccount() { removeUser(); }"}]},
		{"code":"R1","verdict":"unknown","why":"","evidence":[]},
		{"code":"D1","verdict":"partial","why":"沒有畫面","evidence":[{"source":"src/delete.ts","quote":"removeUser"}]}
	],"unexplained":[{"file":"src/extra.ts","what":"多了一個無關的常數"},{"file":"src/none.ts","what":"不存在"}]}`), nil))

	text := saw.Messages[0].Text
	for _, want := range []string{"我要能刪除帳號", "使用者可以永久刪除帳號。", "登入需要密碼。", "按下刪除後帳號消失", "deleteAccount", "$ exit 0", "exit 0"} {
		if !strings.Contains(text, want) {
			t.Errorf("the reviewer was not shown %q", want)
		}
	}
	if strings.Contains(text, boast) || strings.Contains(saw.System, boast) {
		t.Errorf("the reviewer heard the builder: %s", text)
	}
	if saw.Task != llm.TaskVerify {
		t.Errorf("task: %s", saw.Task)
	}
	if got.Status != build.ReviewDone || got.Model != "fake-review" || len(got.Items) != 3 {
		t.Fatalf("%+v", got)
	}
	items := itemsByText(got)
	if it := items["使用者可以永久刪除帳號。"]; it.Verdict != build.VerdictConformant || it.Kind != build.ItemNew || it.Ref != "i7f3a#2" || len(it.Evidence) != 1 {
		t.Errorf("%+v", it)
	}
	if it := items["登入需要密碼。"]; it.Kind != build.ItemRelated || it.Verdict != build.VerdictUnknown {
		t.Errorf("%+v", it)
	}
	if it := items["按下刪除後帳號消失"]; it.Kind != build.ItemDone || it.Verdict != build.VerdictPartial {
		t.Errorf("%+v", it)
	}
	if len(got.Unexplained) != 1 || got.Unexplained[0].File != "src/extra.ts" {
		t.Errorf("what it could not name: %+v", got.Unexplained)
	}
	if len(got.Checks) != 1 || !got.Checks[0].Ran || !got.Checks[0].OK {
		t.Errorf("checks: %+v", got.Checks)
	}
	if len(got.TestsChanged) != 1 || got.TestsChanged[0] != "src/delete.test.ts" {
		t.Errorf("it should point out the test the builder wrote: %+v", got.TestsChanged)
	}

	// It stayed a candidate, and the project is as it was.
	if after, _ := build.ProjectFiles(ctx, p.Root, nil); strings.Join(before, ",") != strings.Join(after, ",") {
		t.Errorf("the project changed: %v -> %v", before, after)
	}
	cs := mustNode(t, p, id)
	if !build.IsCandidate(cs) || cs.Attrs["status"] != policy.StatusBuilt {
		t.Errorf("%v", cs.Attrs)
	}
	if kept, ok := build.ReviewOf(cs); !ok || kept.Status != build.ReviewDone {
		t.Errorf("not kept: %+v", kept)
	}
	// Advice: you can still take it whatever it said.
	if err := build.Confirm(ctx, p, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "src", "delete.ts")); err != nil {
		t.Fatal(err)
	}
}

// A quote that is not in what it was given does not count; saying something holds
// with nothing to show for it comes to "cannot tell".
func TestAReviewNeedsEvidence(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, nil)
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	var saw llm.Request
	got := build.RunReview(run, p, id, nil, answering(&saw, parseAnswer(t, `{"items":[
		{"code":"N1","verdict":"conformant","why":"我相信","evidence":[{"source":"src/delete.ts","quote":"這段根本不存在"},{"source":"src/nope.ts","quote":"removeUser"}]},
		{"code":"R1","verdict":"banana","why":"","evidence":[]},
		{"code":"N9","verdict":"conformant","why":"沒有這一項","evidence":[]}
	],"unexplained":[]}`), nil))
	items := itemsByText(got)
	n := items["使用者可以永久刪除帳號。"]
	if n.Verdict != build.VerdictUnknown || len(n.Evidence) != 0 || !strings.Contains(n.Why, "沒有留下找得到的引用") {
		t.Errorf("%+v", n)
	}
	if got.Dropped != 2 {
		t.Errorf("dropped: %d", got.Dropped)
	}
	if r := items["登入需要密碼。"]; r.Verdict != build.VerdictUnknown {
		t.Errorf("%+v", r)
	}
	if d := items["按下刪除後帳號消失"]; d.Verdict != build.VerdictUnknown || !strings.Contains(d.Why, "沒有回答") {
		t.Errorf("an item it did not answer: %+v", d)
	}
	if len(got.Items) != 3 {
		t.Errorf("%+v", got.Items)
	}
}

// The codes are for the reviewer. The real model wrote "R1 要連同上傳檔案一起清掉" and
// "不過 K1 測試並未涵蓋": the person reading has never seen that list.
func TestCodesDoNotReachTheReader(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, []string{"exit 0"})
	checks := build.ReviewChecks(mustNode(t, p, id), p.Hands)
	for i := range checks {
		checks[i].Run = true
	}
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	var saw llm.Request
	got := build.RunReview(run, p, id, checks, answering(&saw, parseAnswer(t, `{"items":[
		{"code":"N1","verdict":"partial","why":"R1 沒有受影響，D1 也還好，不過 K1 沒有涵蓋，N9 是亂寫的","evidence":[{"source":"src/delete.ts","quote":"removeUser"}]}
	],"unexplained":[{"file":"src/extra.ts","what":"N1 不需要這個"}]}`), nil))
	why := itemsByText(got)["使用者可以永久刪除帳號。"].Why
	for _, want := range []string{"「登入需要密碼。」 沒有受影響", "「按下刪除後帳號消失」 也還好", "「exit 0」 沒有涵蓋", "N9 是亂寫的"} {
		if !strings.Contains(why, want) {
			t.Errorf("no %q in %q", want, why)
		}
	}
	if len(got.Unexplained) != 1 || got.Unexplained[0].What != "「使用者可以永久刪除帳號。」 不需要這個" {
		t.Errorf("%+v", got.Unexplained)
	}
}

// A divergence may rest on what is not there, so it stands without a quote.
func TestADivergenceNeedsNoQuote(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, nil)
	run, _ := build.StartReview(ctx, ctx, p, id)
	var saw llm.Request
	got := build.RunReview(run, p, id, nil, answering(&saw, parseAnswer(t, `{"items":[{"code":"N1","verdict":"divergent","why":"改動裡沒有永久刪除","evidence":[]}],"unexplained":[]}`), nil))
	if it := itemsByText(got)["使用者可以永久刪除帳號。"]; it.Verdict != build.VerdictDivergent {
		t.Errorf("%+v", it)
	}
}

// The rules hold for planned checks too: what they refuse does not run.
func TestChecksGoThroughTheRules(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, []string{"git reset --hard HEAD~3", "exit 0"})
	checks := build.ReviewChecks(mustNode(t, p, id), hands.Settings{Root: p.Root})
	if len(checks) != 2 {
		t.Fatalf("%+v", checks)
	}
	if checks[0].Decision != hands.Deny || checks[0].Run {
		t.Fatalf("%+v", checks[0])
	}
	checks[1].Run = false // you skipped it
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	var saw llm.Request
	got := build.RunReview(run, p, id, checks, answering(&saw, build.ReviewAnswer{}, nil))
	if got.Checks[0].Ran || !strings.Contains(got.Checks[0].Reason, "規則不允許") {
		t.Errorf("%+v", got.Checks[0])
	}
	if got.Checks[1].Ran || got.Checks[1].Reason != "你跳過了" {
		t.Errorf("%+v", got.Checks[1])
	}
	if !strings.Contains(saw.Messages[0].Text, "沒有跑：你跳過了") {
		t.Error("the reviewer should know a check did not run")
	}
}

// A check runs in a copy of what the construction left, whatever it does there.
func TestChecksRunInACopy(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, []string{"echo touched > made-by-check.txt"})
	checks := build.ReviewChecks(mustNode(t, p, id), p.Hands)
	for i := range checks {
		checks[i].Run = true
	}
	run, _ := build.StartReview(ctx, ctx, p, id)
	var saw llm.Request
	got := build.RunReview(run, p, id, checks, answering(&saw, build.ReviewAnswer{}, nil))
	if !got.Checks[0].Ran || !got.Checks[0].OK {
		t.Fatalf("%+v", got.Checks[0])
	}
	if _, err := os.Stat(filepath.Join(p.Root, "made-by-check.txt")); err == nil {
		t.Error("the check ran in the project")
	}
	if err := build.Confirm(ctx, p, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "made-by-check.txt")); err == nil {
		t.Error("what a check made went into the project")
	}
	// Once merged it still runs in a copy.
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	got = build.RunReview(run, p, id, checks, answering(&saw, build.ReviewAnswer{}, nil))
	if !got.Checks[0].OK {
		t.Fatalf("%+v", got.Checks[0])
	}
	if _, err := os.Stat(filepath.Join(p.Root, "made-by-check.txt")); err == nil {
		t.Error("after merging, the check ran in the project")
	}
}

// When the model fails or you stop it, what the checks said stays.
func TestAReviewThatFails(t *testing.T) {
	ctx := context.Background()
	p, id := builtForReview(t, []string{"exit 0"})
	checks := build.ReviewChecks(mustNode(t, p, id), p.Hands)
	for i := range checks {
		checks[i].Run = true
	}
	run, _ := build.StartReview(ctx, ctx, p, id)
	var saw llm.Request
	got := build.RunReview(run, p, id, checks, answering(&saw, build.ReviewAnswer{}, errors.New("額度用完了")))
	if got.Status != build.ReviewFailed || got.Error != "額度用完了" || len(got.Checks) != 1 {
		t.Fatalf("%+v", got)
	}
	// It can run again, and stopping says so.
	run, err := build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	if !build.StopReview(ctx, p, id) {
		t.Fatal("nothing to stop")
	}
	got = build.RunReview(run, p, id, nil, answering(&saw, build.ReviewAnswer{}, nil))
	if got.Status != build.ReviewFailed || got.Error != "你停止了" {
		t.Fatalf("%+v", got)
	}
	if build.StopReview(ctx, p, id) {
		t.Fatal("it already ended")
	}

	// The core restarted while one ran: it says running with nothing behind it.
	cs := mustNode(t, p, id)
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.UpdateNode, cs.Revision, map[string]any{"id": id, "attrs": map[string]any{"review": build.Review{Status: build.ReviewRunning}}})}); err != nil {
		t.Fatal(err)
	}
	build.StopReview(ctx, p, id)
	if r, _ := build.ReviewOf(mustNode(t, p, id)); r.Status != build.ReviewFailed || !strings.Contains(r.Error, "重新啟動") {
		t.Fatalf("%+v", r)
	}
	// And it can run again.
	run, err = build.StartReview(ctx, ctx, p, id)
	if err != nil {
		t.Fatal(err)
	}
	build.RunReview(run, p, id, nil, answering(&saw, build.ReviewAnswer{}, nil))
}

// Without anything finished there is nothing to read.
func TestOnlyWhatIsFinishedCanBeRead(t *testing.T) {
	ctx := context.Background()
	p, _ := setup(t, gitRepo(t))
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, []engine.Command{cmd(engine.CreateNode, 0, map[string]any{"id": "x", "type": "ChangeSet", "attrs": map[string]any{"goal": "還沒做", "status": policy.StatusProposed}})}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.StartReview(ctx, ctx, p, "x"); !errors.Is(err, build.ErrState) {
		t.Fatalf("%v", err)
	}
}
