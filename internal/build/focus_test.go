package build_test

import (
	"context"
	"testing"

	"tealprint/capabilities/store/memory"
	"tealprint/internal/build"
	"tealprint/internal/capability"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/policy"
	"tealprint/internal/projection"
	"tealprint/internal/types"
)

// The Focus follows what you do (F1–F5): attention adds to a block's score,
// every later act of attention fades it, and nothing stays unless you keep
// coming back — pinned blocks included.
func TestFocusFollowsAttention(t *testing.T) {
	ctx := context.Background()
	reg := types.NewRegistry()
	en := engine.New(memory.New(), projection.New(reg), reg, capability.NewRegistry())
	en.SetGuard(policy.Guard)
	touch := func(kind string, blocks ...string) {
		t.Helper()
		if err := build.TouchFocus(ctx, en, events.ActorUser, kind, blocks); err != nil {
			t.Fatal(err)
		}
	}
	focus := func() map[string]bool {
		scores, err := build.FocusScores(ctx, en.Log())
		if err != nil {
			t.Fatal(err)
		}
		return build.FocusOf(scores)
	}

	touch(build.TouchOpen, "a")
	if !focus()["a"] {
		t.Fatal("an opened block is in Focus")
	}
	touch(build.TouchOpen, "b")
	if f := focus(); f["a"] || !f["b"] {
		t.Fatalf("opening once fades after the next act: %v", f)
	}
	// Coming back keeps it.
	touch(build.TouchOpen, "a")
	touch(build.TouchOpen, "a")
	touch(build.TouchOpen, "b")
	if f := focus(); !f["a"] || !f["b"] {
		t.Fatalf("returning to a block keeps it: %v", f)
	}
	// Pinned stays a while, then fades too; taking it out is at once.
	touch(build.TouchPin, "c")
	for i := 0; i < 6; i++ {
		touch(build.TouchOpen, "b")
	}
	if !focus()["c"] {
		t.Fatal("a pinned block faded too soon")
	}
	for i := 0; i < 4; i++ {
		touch(build.TouchOpen, "b")
	}
	if focus()["c"] {
		t.Fatal("a pinned block never fades")
	}
	touch(build.TouchRemove, "b")
	if focus()["b"] {
		t.Fatal("taken out of Focus, it is still in")
	}
	if build.Stricter(policy.Notify) != policy.IfMajor || build.Stricter(policy.IfMajor) != policy.Always || build.Stricter(policy.Always) != policy.Always {
		t.Fatal("one level stricter")
	}
}
