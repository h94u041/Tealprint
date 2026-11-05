package build_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/hands"
	"tealprint/internal/policy"
)

// askingBuilder wants to run commands and reports what TealPrint said.
type askingBuilder struct {
	commands []string
	got      []build.Permission
	env      []string
	started  chan struct{}
}

func (a *askingBuilder) Name() string { return "asking" }
func (a *askingBuilder) Build(ctx context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	a.env = job.Env
	if a.started != nil {
		close(a.started)
		<-ctx.Done() // runs until the user stops it
		return build.Outcome{}, ctx.Err()
	}
	for _, c := range a.commands {
		a.got = append(a.got, job.Permit(ctx, c))
	}
	return build.Outcome{Summary: "ok"}, nil
}

// answerNext answers the next open command question.
func answerNext(t *testing.T, en *engine.Engine, answer string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var q *graph.Node
		en.Projection().Read(func(g *graph.Graph, _ int64) {
			for _, n := range g.Nodes() {
				if n.Type == "Question" && n.Attrs["kind"] == "command" && n.Attrs["status"] == "open" {
					c := *n
					q = &c
				}
			}
		})
		if q != nil {
			if err := build.Answer(context.Background(), en, q.ID, answer); err != nil {
				t.Error(err)
			}
			return q.Attrs["command"].(string)
		}
	}
	t.Error("no command question appeared")
	return ""
}

func TestTheUserControlsCommands(t *testing.T) {
	t.Setenv("TEALPRINT_USER_TOKEN", "secret")
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	var remembered []string
	p.Hands = hands.Settings{Level: hands.Standard, Root: dir}
	p.Remember = func(c string) error { remembered = append(remembered, c); return nil }
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	b := &askingBuilder{commands: []string{"go test ./...", "git push", "npm install left-pad", "mytool --fix", "curl http://x"}}
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}

	done := make(chan error)
	go func() { done <- r.Build(ctx, p, "cs") }()
	// The construction waits for each answer.
	if c := answerNext(t, en, build.CommandAllowAlways); c != "npm install left-pad" {
		t.Errorf("first question was about %q", c)
	}
	answerNext(t, en, "請改用專案裡的腳本")
	answerNext(t, en, build.CommandDeny)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	ok := func(i int) bool { return b.got[i].OK }
	if !ok(0) || ok(1) || !ok(2) || ok(3) || ok(4) {
		t.Fatalf("permissions = %+v", b.got)
	}
	if !strings.Contains(b.got[1].Reason, "Git") || !strings.Contains(b.got[3].Reason, "請改用專案裡的腳本") {
		t.Errorf("reasons = %q / %q", b.got[1].Reason, b.got[3].Reason)
	}
	if strings.Join(remembered, ",") != "npm install left-pad" {
		t.Errorf("remembered = %v", remembered)
	}
	for _, kv := range b.env {
		if strings.HasPrefix(kv, "TEALPRINT_USER_TOKEN=") {
			t.Fatal("the user's token reached the builder")
		}
	}
	// Every decision is on record.
	gates := 0
	en.Log().Read(ctx, 0, func(e events.Event) error {
		if e.Type == "HandGate" {
			gates++
		}
		return nil
	})
	if gates != 8 { // 5 rule decisions + 3 answers
		t.Errorf("hand gate records = %d, want 8", gates)
	}
}

func TestTheUserCanStopTheBuilder(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, p, "cs"); err != nil {
		t.Fatal(err)
	}
	b := &askingBuilder{started: make(chan struct{})}
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	done := make(chan error)
	go func() { done <- r.Build(ctx, p, "cs") }()
	<-b.started
	if !r.Stop("p", "") {
		t.Fatal("nothing to stop")
	}
	if err := <-done; err != nil && !errors.Is(err, build.ErrStopped) {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail("cs")
	res, _ := d.Node.Attrs["result"].(map[string]any)
	if d.Node.Attrs["status"] != policy.StatusFailed || !strings.Contains(res["error"].(string), "使用者停止") {
		t.Fatalf("after stop: %v %v", d.Node.Attrs["status"], res["error"])
	}
	if r.Stop("p", "") {
		t.Error("a finished construction can still be stopped")
	}
}
