package build_test

import (
	"context"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/policy"
)

// Statuses are never declared (spec 9): what a proposal claims does not
// count; code makes a block exist, no code leaves it dashed.
func TestStatusesComeFromCode(t *testing.T) {
	dir := gitRepo(t)
	_, en := setup(t, dir)
	ctx := context.Background()
	// A proposal that claims too much: a new block "constructed" with no code,
	// and a block without code expected to end up constructed.
	if _, err := en.Execute(ctx, events.ActorUser, []engine.Command{
		cmd(engine.CreateNode, 0, map[string]any{"id": "sound", "type": "Block", "attrs": map[string]any{"name": "音效", "status": "planned"}}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{
		cmd(engine.CreateNode, 0, map[string]any{"id": "cs2", "type": "ChangeSet", "attrs": map[string]any{
			"goal": "誇大的提案", "status": policy.StatusProposed,
			"items":     []map[string]any{{"block": "sound", "degree": "small", "summary": "做音效", "targetStatus": "constructed"}},
			"newBlocks": []map[string]any{{"ref": "N1", "name": "音量", "description": "", "parent": "", "files": []string{}, "status": "constructed"}},
		}}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := build.Approve(ctx, en, "cs2"); err != nil {
		t.Fatal(err)
	}
	d, _ := en.Projection().Detail("cs2")
	created := d.Node.Attrs["createdBlocks"].([]any)
	nb, _ := en.Projection().Detail(created[0].(string))
	if nb.Node.Attrs["status"] != "planned" {
		t.Errorf("a new block without code was declared %v", nb.Node.Attrs["status"])
	}
	// Pretend it was built (nothing written), then confirm.
	if _, err := en.Execute(ctx, events.ActorTealPrint, []engine.Command{
		cmd(engine.UpdateNode, d.Node.Revision, map[string]any{"id": "cs2", "attrs": map[string]any{"status": policy.StatusBuilt}}),
	}); err != nil {
		t.Fatal(err)
	}
	if err := build.Confirm(ctx, en, "cs2"); err != nil {
		t.Fatal(err)
	}
	s, _ := en.Projection().Detail("sound")
	if s.Node.Attrs["status"] != "planned" {
		t.Errorf("a block with no code became %v because the proposal said so", s.Node.Attrs["status"])
	}
}
