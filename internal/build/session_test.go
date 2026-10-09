package build_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/llm"
)

// sessionBuilder asks, waits for the user's words, then reports what it saw.
type sessionBuilder struct {
	answer string
	said   []llm.Message
	effort string
	model  string
}

func (s *sessionBuilder) Name() string { return "session" }
func (s *sessionBuilder) Build(ctx context.Context, job build.Job, on func(build.Action)) (build.Outcome, error) {
	a, err := job.Ask(ctx, build.Ask{Text: "要哪個藍？", Options: []string{"天藍", "深藍"}})
	if err != nil {
		return build.Outcome{}, err
	}
	s.answer = a
	for deadline := time.Now().Add(5 * time.Second); len(s.said) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		s.said = append(s.said, job.Inbox()...)
	}
	s.effort, s.model = job.Tuning()
	on(build.Action{Kind: "usage", Model: "claude-opus-5-5", Usage: &llm.Usage{InputTokens: 1000, OutputTokens: 2000, CacheRead: 100000, CacheWrite: 4000}})
	return build.Outcome{Summary: "ok"}, nil
}

func openQuestion(en *engine.Engine, kind string) *graph.Node {
	var q *graph.Node
	en.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Type == "Question" && n.Attrs["kind"] == kind && n.Attrs["status"] == "open" {
				c := *n
				q = &c
			}
		}
	})
	return q
}

func TestAWorkingSession(t *testing.T) {
	dir := gitRepo(t)
	p, en := setup(t, dir)
	ctx := context.Background()
	if _, err := build.Approve(ctx, en, "cs"); err != nil {
		t.Fatal(err)
	}
	b := &sessionBuilder{}
	r := &build.Runner{Builder: b, Tokens: &tokens{}, MCPURL: func(string) string { return "" }}
	if err := r.Say(ctx, p, "cs", "x", nil); !errors.Is(err, build.ErrNotRunning) {
		t.Errorf("talking to a construction that is not running = %v", err)
	}
	// Before construction: the effort it starts with.
	if err := build.Tune(ctx, r, p, "cs", "xhigh", ""); err != nil {
		t.Fatal(err)
	}
	if err := build.Tune(ctx, r, p, "cs", "huge", ""); err == nil {
		t.Error("an unknown effort was accepted")
	}

	done := make(chan error)
	go func() { done <- r.Build(ctx, p, "cs") }()
	var q *graph.Node
	for deadline := time.Now().Add(5 * time.Second); q == nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		q = openQuestion(en, "ask")
	}
	if q == nil {
		t.Fatal("the builder's question never appeared")
	}
	// While it works: tune, answer, talk (with a picture).
	if err := build.Tune(ctx, r, p, "cs", "", "claude-sonnet-5-5"); err != nil {
		t.Fatal(err)
	}
	if err := build.Answer(ctx, en, q.ID, "深藍"); err != nil {
		t.Fatal(err)
	}
	if err := r.Say(ctx, p, "cs", "也改按鈕", []llm.Image{{MediaType: "image/png", Data: []byte("png")}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if b.answer != "深藍" || len(b.said) != 1 || b.said[0].Text != "也改按鈕" || len(b.said[0].Images) != 1 {
		t.Fatalf("builder got answer %q, said %+v", b.answer, b.said)
	}
	if b.effort != "xhigh" || b.model != "claude-sonnet-5-5" {
		t.Errorf("tuning = %s / %s", b.effort, b.model)
	}

	// Everything is on the record, and usage adds up with a price.
	seen := map[string]bool{}
	en.Log().Read(ctx, 0, func(e events.Event) error {
		seen[e.Type] = true
		return nil
	})
	for _, kind := range []string{"UserSaid", "SessionTuned", "LLMUsage"} {
		if !seen[kind] {
			t.Errorf("no %s on the record", kind)
		}
	}
	u, err := build.SumUsage(ctx, p, "cs")
	if err != nil {
		t.Fatal(err)
	}
	// 1000×4 + 2000×20 + 100000×0.2 + 4000×5 per million = 0.004 + 0.04 + 0.02 + 0.02
	if u.Calls != 1 || u.Tokens.CacheRead != 100000 || u.Cost < 0.0839 || u.Cost > 0.0841 {
		t.Errorf("usage = %+v", u)
	}
}
