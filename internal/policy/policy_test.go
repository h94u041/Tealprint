package policy_test

import (
	"errors"
	"testing"

	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

func node(typ string, attrs map[string]any) *graph.Node {
	return &graph.Node{ID: "n", Type: typ, Attrs: attrs}
}

func forbidden(err error) bool { return errors.Is(err, engine.ErrForbidden) }

func TestOnlyUserDecides(t *testing.T) {
	cs := node("ChangeSet", map[string]any{})
	for _, status := range []string{policy.StatusApproved, policy.StatusRejected, policy.StatusConfirmed, policy.StatusUndone} {
		if !forbidden(policy.Guard(events.ActorClaudeCode, engine.UpdateNode, cs, map[string]any{"status": status})) {
			t.Errorf("builder set ChangeSet to %s", status)
		}
		if policy.Guard(events.ActorUser, engine.UpdateNode, cs, map[string]any{"status": status}) != nil {
			t.Errorf("user cannot set ChangeSet to %s", status)
		}
	}
	if policy.Guard(events.ActorTealPrint, engine.UpdateNode, cs, map[string]any{"status": policy.StatusBuilt}) != nil {
		t.Error("TealPrint cannot record a build result")
	}
	if !forbidden(policy.Guard(events.ActorClaudeCode, engine.UpdateNode, node("Question", nil), map[string]any{"answer": "A"})) {
		t.Error("builder answered a question")
	}
	if !forbidden(policy.Guard(events.ActorTealPrint, engine.UpdateNode, node("Block", nil), map[string]any{"position": []float64{1, 2}})) {
		t.Error("AI moved a manually placed block")
	}
	if !forbidden(policy.Guard(events.ActorClaudeCode, engine.RemoveNode, node("Request", nil), nil)) {
		t.Error("builder removed a request")
	}
}

func TestMemoryPromotionNeedsFeedback(t *testing.T) {
	note := node("Note", map[string]any{"feedback": float64(policy.FeedbackThreshold - 1)})
	if !forbidden(policy.Guard(events.ActorTealPrint, engine.ConfirmNode, note, nil)) {
		t.Error("promoted without enough feedback")
	}
	note.Attrs["feedback"] = float64(policy.FeedbackThreshold)
	if policy.Guard(events.ActorTealPrint, engine.ConfirmNode, note, nil) != nil {
		t.Error("not promoted with enough feedback")
	}
	note.Attrs["objected"] = true
	if !forbidden(policy.Guard(events.ActorTealPrint, engine.ConfirmNode, note, nil)) {
		t.Error("promoted although the user objected")
	}
	if !forbidden(policy.Guard(events.ActorClaudeCode, engine.ConfirmNode, node("Note", map[string]any{"feedback": float64(9)}), nil)) {
		t.Error("builder promoted a memory")
	}
	if !forbidden(policy.Guard(events.ActorTealPrint, engine.ConfirmNode, node("Block", map[string]any{"feedback": float64(9)}), nil)) {
		t.Error("feedback promoted a non-memory node")
	}
}

func TestMajorAndSafetyNet(t *testing.T) {
	if policy.Major([]string{"small", "notable"}, false) {
		t.Error("two small changes are not major")
	}
	if !policy.Major([]string{"small", "major"}, false) || !policy.Major(nil, true) || !policy.Major([]string{"small", "small", "small", "small", "small"}, false) {
		t.Error("major rule")
	}
	// Without block rollback, construction always asks.
	if !policy.MustAsk("changeset", policy.SafetyNet{}, false) {
		t.Error("small ChangeSet skipped confirmation without a safety net")
	}
	if policy.MustAsk("changeset", policy.SafetyNet{BlockRollback: true}, false) {
		t.Error("small ChangeSet asked although the safety net exists")
	}
	if !policy.MustAsk("rollback", policy.SafetyNet{BlockRollback: true}, false) {
		t.Error("rollback must always ask")
	}
}
